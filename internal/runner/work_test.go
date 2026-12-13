package runner

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSweepWorkDirMissingIsNoop(t *testing.T) {
	if err := SweepWorkDir(filepath.Join(t.TempDir(), "absent")); err != nil {
		t.Fatal(err)
	}
}

func TestSweepWorkDirRemovesOnlyWorkEntries(t *testing.T) {
	work := filepath.Join(t.TempDir(), ".work")
	if err := os.MkdirAll(filepath.Join(work, "latex-job-1", "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "latex-job-1", "main.tex"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "latex-out-2"), []byte("y"), 0600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(filepath.Dir(work), "keep.txt")
	if err := os.WriteFile(outside, []byte("z"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := SweepWorkDir(work); err != nil {
		t.Fatal(err)
	}
	left, err := os.ReadDir(work)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Fatal("work dir not emptied:", len(left))
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal("sweep touched a path outside the work dir")
	}
}

func TestReadResultRegular(t *testing.T) {
	p := filepath.Join(t.TempDir(), "result.tar")
	want := tarWith(map[string]string{"compile.log": "log"})
	if err := os.WriteFile(p, want, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := readResult(p)
	if err != nil || string(got) != string(want) {
		t.Fatal("regular result not read:", err)
	}
}

func TestReadResultRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, tarWith(map[string]string{"compile.log": "log"}), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "result.tar")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readResult(link); err == nil {
		t.Fatal("symlink result accepted")
	}
}

func TestReadResultRejectsOversizeBeforeRead(t *testing.T) {
	p := filepath.Join(t.TempDir(), "result.tar")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxOutput + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := readResult(p); err != ErrOutputLimit {
		t.Fatal("oversize result not rejected by size:", err)
	}
}
