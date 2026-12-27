package runner

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func archive(t *testing.T, names ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, n := range names {
		if e := w.WriteHeader(&tar.Header{Name: n, Mode: 0600, Size: 1, Typeflag: tar.TypeReg}); e != nil {
			t.Fatal(e)
		}
		w.Write([]byte("x"))
	}
	w.Close()
	return b.Bytes()
}

func TestArtifacts(t *testing.T) {
	if _, e := artifacts(archive(t, "compile.log", "output.pdf")); e != nil {
		t.Fatal(e)
	}
	for _, a := range [][]byte{archive(t, "../escape"), archive(t, "compile.log", "compile.log"), archive(t, "output.pdf"), archive(t, "compile.log", "/etc/passwd")} {
		if _, e := artifacts(a); e == nil {
			t.Fatal("invalid archive accepted")
		}
	}
}

func TestAuxArtifacts(t *testing.T) {
	if _, e := artifacts(archive(t, append([]string{"compile.log"}, Aux...)...)); e != nil {
		t.Fatal(e)
	}
	for _, a := range [][]byte{archive(t, "compile.log", "main.aux"), archive(t, "compile.log", "output.aux", "output.aux"), archive(t, "compile.log", "output.exe")} {
		if _, e := artifacts(a); e == nil {
			t.Fatal("invalid aux archive accepted")
		}
	}
}

func TestLinkArtifact(t *testing.T) {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	w.WriteHeader(&tar.Header{Name: "compile.log", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"})
	w.Close()
	if _, e := artifacts(b.Bytes()); e == nil {
		t.Fatal("symlink accepted")
	}
}

func TestSnapshot(t *testing.T) {
	s, d := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(s, "main.tex"), []byte("hello"), 0600)
	os.Mkdir(filepath.Join(s, ".git"), 0700)
	os.WriteFile(filepath.Join(s, ".git", "secret"), []byte("secret"), 0600)
	if e := snapshot(s, d, ""); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(filepath.Join(d, ".git")); !os.IsNotExist(e) {
		t.Fatal("git copied")
	}
	os.Symlink("main.tex", filepath.Join(s, "link"))
	if e := snapshot(s, t.TempDir(), ""); e == nil {
		t.Fatal("symlink accepted")
	}
}

func TestBounded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := bounded{max: 2, cancel: cancel}
	if _, e := w.Write([]byte("abc")); e == nil || ctx.Err() == nil {
		t.Fatal("limit not enforced")
	}
}

type mockExecutor struct {
	archive []byte
	err     error
	calls   int
}

func (m *mockExecutor) Execute(ctx context.Context, job *Job, inputDir string) ([]byte, error) {
	m.calls++
	return m.archive, m.err
}

func tarWith(files map[string]string) []byte {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for n, c := range files {
		if e := w.WriteHeader(&tar.Header{Name: n, Mode: 0600, Size: int64(len(c)), Typeflag: tar.TypeReg}); e != nil {
			panic(e)
		}
		w.Write([]byte(c))
	}
	w.Close()
	return b.Bytes()
}

func newTestJob(t *testing.T, input string) *Job {
	t.Helper()
	j, err := NewJob(input, filepath.Join(t.TempDir(), "out"), "img")
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func inputWithMain(t *testing.T) string {
	t.Helper()
	in := t.TempDir()
	if err := os.WriteFile(filepath.Join(in, "main.tex"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	return in
}

func TestRunnerSuccess(t *testing.T) {
	j := newTestJob(t, inputWithMain(t))
	m := &mockExecutor{archive: tarWith(map[string]string{"compile.log": "log", "output.pdf": "%PDF-1.5\n"})}
	r := &Runner{Executor: m, Jobs: &MemoryJobStore{}, Artifacts: &FSArtifactStore{}}
	if err := r.Run(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	if m.calls != 1 {
		t.Fatal("executor not called once")
	}
	if j.State != StateSucceeded {
		t.Fatal("state:", j.State)
	}
	b, err := os.ReadFile(filepath.Join(j.Output, "output.pdf"))
	if err != nil || !bytes.HasPrefix(b, []byte("%PDF-")) {
		t.Fatal("pdf not stored")
	}
}

// Storage exhaustion during staging (e.g. XFS prjquota on WorkDir) must end
// the job as failed with a terminal timestamp so retention can reclaim it.
func TestRunnerPrepareFailureIsTerminal(t *testing.T) {
	j := newTestJob(t, inputWithMain(t))
	m := &mockExecutor{archive: tarWith(map[string]string{"compile.log": "log", "output.pdf": "%PDF-1.5\n"})}
	r := &Runner{
		Executor:  m,
		Jobs:      &MemoryJobStore{},
		Artifacts: &FSArtifactStore{},
		WorkDir:   filepath.Join(t.TempDir(), "missing"),
	}
	if err := r.Run(context.Background(), j); err == nil {
		t.Fatal("expected staging error")
	}
	if j.State != StateFailed {
		t.Fatal("state:", j.State)
	}
	if j.Ended.IsZero() {
		t.Fatal("job has no terminal timestamp")
	}
	if m.calls != 0 {
		t.Fatal("executor must not run after a staging failure")
	}
}

func TestRunnerCompileFailed(t *testing.T) {
	j := newTestJob(t, inputWithMain(t))
	m := &mockExecutor{archive: tarWith(map[string]string{"compile.log": "error"}), err: fmt.Errorf("%w: exit status 1", ErrCompileFailed)}
	r := &Runner{Executor: m, Jobs: &MemoryJobStore{}, Artifacts: &FSArtifactStore{}}
	err := r.Run(context.Background(), j)
	if !errors.Is(err, ErrCompileFailed) {
		t.Fatal("want ErrCompileFailed:", err)
	}
	if j.State != StateFailed {
		t.Fatal("state:", j.State)
	}
	if _, e := os.Stat(filepath.Join(j.Output, "compile.log")); e != nil {
		t.Fatal("compile.log not stored")
	}
}

func TestRunnerRuntimeFailed(t *testing.T) {
	j := newTestJob(t, inputWithMain(t))
	m := &mockExecutor{err: fmt.Errorf("%w: exit status 255", ErrRuntimeFailed)}
	r := &Runner{Executor: m, Jobs: &MemoryJobStore{}, Artifacts: &FSArtifactStore{}}
	err := r.Run(context.Background(), j)
	if !errors.Is(err, ErrRuntimeFailed) {
		t.Fatal("want ErrRuntimeFailed:", err)
	}
	if _, e := os.Stat(j.Output); !os.IsNotExist(e) {
		t.Fatal("output created on runtime failure")
	}
	if j.State != StateFailed {
		t.Fatal("state:", j.State)
	}
}

func TestRunnerTimedOut(t *testing.T) {
	j := newTestJob(t, inputWithMain(t))
	m := &mockExecutor{err: fmt.Errorf("%w: %w", ErrJobInterrupted, context.DeadlineExceeded)}
	r := &Runner{Executor: m, Jobs: &MemoryJobStore{}, Artifacts: &FSArtifactStore{}}
	if err := r.Run(context.Background(), j); !errors.Is(err, ErrJobInterrupted) {
		t.Fatal(err)
	}
	if j.State != StateTimedOut {
		t.Fatal("state:", j.State)
	}
}

func TestRunnerInterrupted(t *testing.T) {
	j := newTestJob(t, inputWithMain(t))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m := &mockExecutor{err: fmt.Errorf("%w: %w", ErrJobInterrupted, context.Canceled)}
	r := &Runner{Executor: m, Jobs: &MemoryJobStore{}, Artifacts: &FSArtifactStore{}}
	if err := r.Run(ctx, j); !errors.Is(err, ErrJobInterrupted) {
		t.Fatal(err)
	}
	if j.State != StateFailed {
		t.Fatal("state:", j.State)
	}
}

func TestRunnerMissingPDF(t *testing.T) {
	j := newTestJob(t, inputWithMain(t))
	m := &mockExecutor{archive: tarWith(map[string]string{"compile.log": "log"})}
	r := &Runner{Executor: m, Jobs: &MemoryJobStore{}, Artifacts: &FSArtifactStore{}}
	if err := r.Run(context.Background(), j); !errors.Is(err, ErrMissingPDF) {
		t.Fatal(err)
	}
}

func TestMemoryJobStore(t *testing.T) {
	s := &MemoryJobStore{}
	j, err := NewJob("a", "b", "c")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := s.Save(ctx, j); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, j.ID)
	if err != nil || got != j {
		t.Fatal("roundtrip failed")
	}
	if _, err := s.Get(ctx, "nope"); err == nil {
		t.Fatal("missing job returned")
	}
}

func TestConfigValidate(t *testing.T) {
	in := t.TempDir()
	out := filepath.Join(t.TempDir(), "out")
	c := Config{Input: in, Output: out, Image: "i"}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(c.Input) || !filepath.IsAbs(c.Output) {
		t.Fatal("paths not normalized")
	}
	if err := (&Config{Input: in, Output: in}).Validate(); !errors.Is(err, ErrOutputInsideInput) {
		t.Fatal("inside input accepted")
	}
	if err := os.Mkdir(out, 0700); err != nil {
		t.Fatal(err)
	}
	if err := (&Config{Input: in, Output: out}).Validate(); !errors.Is(err, ErrOutputExists) {
		t.Fatal("existing output accepted")
	}
}
