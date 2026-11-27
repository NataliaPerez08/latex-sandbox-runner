// Overleaf CLSI sandbox adapter: fills the DockerRunner.js slot (a Server Pro
// component) with an open adapter that delegates compiles, SyncTeX lookups and
// word counts to the latex-sandbox-runner compile API. The CLSI container
// talks to this service through the mounted DockerRunner.js shim; the
// sandbox never mounts Overleaf's data volume.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"os/signal"

	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"latex-sandbox-runner/internal/runner"
)

const (
	// Where compile.sh stages the project inside the sandbox container.
	containerProject = "/work/project"
	// Path prefix the sandboxed CLSI uses in command arguments (Pro's
	// sibling containers mount the compile dir at /compile; synctexBaseDir
	// is /compile in sandboxed mode).
	clsiArgPrefix = "/compile"
	// $COMPILE_DIR placeholder the CLSI puts in latexmk/texcount commands.
	compileDirPlaceholder = "$COMPILE_DIR"

	maxEntries  = 512
	maxInput    = 32 << 20
	logMax      = 200_000
	logHead     = 20_000
	pollEvery   = 300 * time.Millisecond
	synctexWait = 30 * time.Second
)

type result struct {
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	ExitCode   int    `json:"exitCode"`
	TimedOut   bool   `json:"timedOut"`
	Terminated bool   `json:"terminated"`
}

type job struct {
	res    result
	done   chan struct{}
	cancel context.CancelFunc
}

type adapter struct {
	apiURL string
	token  string // compile API bearer
	auth   string // token the shim presents
	image  string
	data   string // host path of the CLSI data volume
	prefix string // in-container path of the same volume
	maxTO  time.Duration

	mu   sync.Mutex
	jobs map[string]*job

	pdfMu    sync.Mutex
	pdfCache map[string][]byte // compile dir -> last successful output.pdf
}

func main() {
	addr := flag.String("addr", ":4030", "listen address for the CLSI shim")
	data := flag.String("data-dir", "", "host path of the CLSI /var/lib/overleaf/data volume (required)")
	prefix := flag.String("clsi-prefix", "/var/lib/overleaf/data", "in-container path of the data volume")
	apiURL := flag.String("api", "http://127.0.0.1:8080", "latex-sandbox-runner compile API")
	tokenFile := flag.String("api-token-file", "", "token file for the API (required)")
	authFile := flag.String("token-file", "", "token file the shim must present (required)")
	image := flag.String("image", "localhost/latex-sandbox-runner:dev", "sandbox image (synctex/texcount) for lookups")
	maxTO := flag.Duration("max-timeout", 600*time.Second, "cap for compile timeouts")
	flag.Parse()
	if *data == "" || *tokenFile == "" || *authFile == "" {
		log.Fatal("-data-dir, -api-token-file and -token-file are required")
	}
	apiToken, err := os.ReadFile(*tokenFile)
	if err != nil {
		log.Fatal(err)
	}
	auth, err := os.ReadFile(*authFile)
	if err != nil {
		log.Fatal(err)
	}
	a := &adapter{
		apiURL: strings.TrimRight(*apiURL, "/"),
		token:  strings.TrimSpace(string(apiToken)),
		auth:   strings.TrimSpace(string(auth)),
		image:  *image,
		data:   strings.TrimRight(*data, "/"),
		prefix: strings.TrimRight(*prefix, "/"),
		maxTO:  *maxTO,
		jobs:   map[string]*job{},

		pdfCache: map[string][]byte{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /run", a.authn(a.handleRun))
	mux.HandleFunc("POST /result", a.authn(a.handleResult))
	mux.HandleFunc("POST /stop", a.authn(a.handleStop))
	mux.HandleFunc("GET /healthz", a.handleHealth)
	srv := &http.Server{Addr: *addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	log.Printf("overleaf adapter on %s (data: %s, api: %s)", *addr, *data, a.apiURL)
	select {
	case err := <-errCh:
		log.Fatal(err)
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	b, _ := json.Marshal(v)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	w.Write(b)
}

func badRequest(w http.ResponseWriter, err error) {
	writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
}

func (a *adapter) authn(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// RFC 7235: the auth scheme is case-insensitive.
		auth := r.Header.Get("Authorization")
		scheme := ""
		if i := strings.IndexByte(auth, ' '); i > 0 {
			scheme = auth[:i]
			auth = auth[i+1:]
		}
		if !strings.EqualFold(scheme, "Bearer") || auth != a.auth {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
			return
		}
		next(w, r)
	}
}

func (a *adapter) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// mapDir resolves a CLSI container path (under -clsi-prefix) to the host.
func (a *adapter) mapDir(directory string) (string, error) {
	if directory == "" || strings.Contains(directory, "..") || strings.Contains(directory, "\x00") {
		return "", errors.New("invalid directory")
	}
	if directory == a.prefix || !strings.HasPrefix(directory, a.prefix+"/") {
		return "", errors.New("directory escapes the data volume")
	}
	rel := strings.TrimPrefix(directory, a.prefix)
	abs := filepath.Join(a.data, filepath.FromSlash(rel))
	root, err := filepath.Abs(a.data)
	if err != nil {
		return "", err
	}
	if abs != root && !strings.HasPrefix(abs, root+string(os.PathSeparator)) {
		return "", errors.New("directory escapes the data volume")
	}
	return abs, nil
}

type runBody struct {
	ProjectID string   `json:"projectId"`
	Command   []string `json:"command"`
	Directory string   `json:"directory"`
	TimeoutMs int64    `json:"timeoutMs"`
}

func (a *adapter) handleRun(w http.ResponseWriter, r *http.Request) {
	var body runBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		badRequest(w, errors.New("invalid JSON body"))
		return
	}
	if len(body.Command) == 0 || body.Command[0] == "" {
		badRequest(w, errors.New("empty command"))
		return
	}
	hostDir, err := a.mapDir(body.Directory)
	if err != nil {
		badRequest(w, err)
		return
	}
	token := newToken()
	ctx, cancel := context.WithCancel(context.Background())
	j := &job{done: make(chan struct{}), cancel: cancel}
	a.mu.Lock()
	a.jobs[token] = j
	a.mu.Unlock()
	switch body.Command[0] {
	case "latexmk":
		go a.runLatexmk(ctx, j, hostDir, body)
	case "synctex":
		go a.runSandboxCommand(ctx, j, hostDir, body.Command, "synctex", synctexWait, true)
	default:
		a.mu.Lock()
		delete(a.jobs, token)
		a.mu.Unlock()
		cancel()
		badRequest(w, fmt.Errorf("command %q is not routed to the sandbox", body.Command[0]))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": token})
}

func (a *adapter) handleResult(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		badRequest(w, errors.New("invalid JSON body"))
		return
	}
	a.mu.Lock()
	j := a.jobs[body.Token]
	a.mu.Unlock()
	if j == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown token"})
		return
	}
	// Ignore the client context: the result is bounded by the job's own
	// timeout/cancel, and a dropped response would lose the compile.
	<-j.done
	// Delete only after delivery: a stop that races the pending result
	// must still find the job to cancel it.
	a.mu.Lock()
	delete(a.jobs, body.Token)
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, j.res)
}

func (a *adapter) handleStop(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		badRequest(w, errors.New("invalid JSON body"))
		return
	}
	a.mu.Lock()
	j := a.jobs[body.Token]
	delete(a.jobs, body.Token) // stopped jobs are never delivered again
	a.mu.Unlock()
	stopped := 0
	if j != nil {
		j.cancel()
		stopped = 1
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "stopped": stopped})
}

func newToken() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (j *job) finish(res result) {
	j.res = res
	close(j.done)
}

// latexmkCommand is the part of the CLSI's latexmk argv the sandbox needs.
type latexmkCommand struct {
	MainFile string // project-relative root file
	Compiler string // pdflatex | latex | xelatex | lualatex
}

// parseLatexmkCommand extracts the root file (last argv) and the TeX engine
// flag. Everything else (user flags, -time, -halt-on-error) is not delegated:
// compile.sh runs with its own safe flags.
func parseLatexmkCommand(argv []string) (latexmkCommand, error) {
	var cmd latexmkCommand
	if len(argv) < 2 {
		return cmd, errors.New("latexmk command too short")
	}
	for _, arg := range argv {
		switch arg {
		case "-pdf":
			cmd.Compiler = "pdflatex"
		case "-pdfdvi":
			cmd.Compiler = "latex"
		case "-xelatex":
			cmd.Compiler = "xelatex"
		case "-lualatex":
			cmd.Compiler = "lualatex"
		}
	}
	main := argv[len(argv)-1]
	main = strings.TrimPrefix(main, compileDirPlaceholder+"/")
	main = strings.TrimPrefix(main, clsiArgPrefix+"/")
	if !runner.ValidRootFile(filepath.ToSlash(main)) {
		return cmd, fmt.Errorf("invalid root file: %q", main)
	}
	cmd.MainFile = filepath.ToSlash(main)
	return cmd, nil
}

func (a *adapter) runLatexmk(ctx context.Context, j *job, hostDir string, body runBody) {
	cmd, err := parseLatexmkCommand(body.Command)
	if err != nil {
		j.finish(result{ExitCode: 1, Stderr: err.Error()})
		return
	}
	if cmd.Compiler != "pdflatex" {
		// Surface the limitation in the log the user reads.
		msg := fmt.Sprintf("Sandbox error: compiler %q is not supported by this sandbox (pdfLaTeX only).\n", cmd.Compiler)
		os.WriteFile(filepath.Join(hostDir, "output.log"), []byte(msg), 0o644)
		j.finish(result{ExitCode: 1, Stderr: strings.TrimSpace(msg)})
		return
	}
	if st, err := os.Lstat(filepath.Join(hostDir, filepath.FromSlash(cmd.MainFile))); err != nil || !st.Mode().IsRegular() {
		j.finish(result{ExitCode: 1, Stderr: fmt.Sprintf("root file not found: %s", cmd.MainFile)})
		return
	}
	timeout := a.maxTO
	if body.TimeoutMs > 0 && time.Duration(body.TimeoutMs)*time.Millisecond < timeout {
		timeout = time.Duration(body.TimeoutMs) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	tmp, err := os.MkdirTemp("", "overleaf-compile-")
	if err != nil {
		j.finish(result{ExitCode: 1, Stderr: err.Error()})
		return
	}
	defer os.RemoveAll(tmp)
	if err := snapshotDir(hostDir, tmp); err != nil {
		j.finish(result{ExitCode: 1, Stderr: err.Error()})
		return
	}
	// The CLSI removes the previous build's output files from the compile
	// dir before we snapshot, which would cost latexmk one extra pass
	// (no_dest) on every warm recompile. Inject the last successful PDF of
	// this compile dir: fdb_latexmk checksums still invalidate it whenever
	// sources changed, so a hit means the PDF is provably current.
	a.pdfMu.Lock()
	pdf := a.pdfCache[hostDir]
	a.pdfMu.Unlock()
	if pdf != nil {
		if err := os.WriteFile(filepath.Join(tmp, "output.pdf"), pdf, 0o600); err != nil {
			j.finish(result{ExitCode: 1, Stderr: err.Error()})
			return
		}
	}
	jobID, err := a.submit(ctx, tmp, cmd.MainFile)
	if err != nil {
		j.finish(result{ExitCode: 1, Stderr: fmt.Sprintf("sandbox submit failed: %v", err)})
		return
	}
	// A stop request cancels ctx: also cancel the API job, then report
	// terminated (CE kills the latexmk process group; we kill the container).
	go func() {
		<-ctx.Done()
		req, err := http.NewRequest("DELETE", a.apiURL+"/v1/jobs/"+jobID, nil)
		if err == nil {
			req.Header.Set("Authorization", "Bearer "+a.token)
			if resp, err := http.DefaultClient.Do(req); err == nil {
				resp.Body.Close()
			}
		}
	}()
	state, err := a.wait(ctx, jobID)
	if err != nil {
		if ctx.Err() != nil {
			j.finish(result{Terminated: true})
		} else {
			j.finish(result{ExitCode: 1, Stderr: err.Error()})
		}
		return
	}
	switch state {
	case "cancelled":
		j.finish(result{Terminated: true})
		return
	case "timed_out":
		j.finish(result{TimedOut: true})
		return
	}
	// succeeded or failed: publish artifacts where the CLSI reads them
	// (-outdir=$COMPILE_DIR: the compile dir root). A failed compile still
	// yields output.log (and maybe a PDF from -f), like CE's local latexmk.
	if logB, _ := a.fetchArtifact(jobID, "output.log"); logB != nil {
		os.WriteFile(filepath.Join(hostDir, "output.log"), logB, 0o644)
	}
	if syn, _ := a.fetchArtifact(jobID, "output.synctex.gz"); syn != nil {
		os.WriteFile(filepath.Join(hostDir, "output.synctex.gz"), syn, 0o644)
	}
	if pdf, _ := a.fetchArtifact(jobID, "output.pdf"); pdf != nil {
		os.WriteFile(filepath.Join(hostDir, "output.pdf"), pdf, 0o644)
		if state == "succeeded" {
			// ponytail: full clear at 100 dirs; LRU if it ever matters.
			a.pdfMu.Lock()
			if len(a.pdfCache) > 100 {
				a.pdfCache = map[string][]byte{}
			}
			a.pdfCache[hostDir] = pdf
			a.pdfMu.Unlock()
		}
	}
	// Aux files land next to the sources so the next compile of this
	// project skips work (compile.sh moves them into its outdir). Untrusted
	// bytes: they are only ever read by latexmk inside the sandbox.
	// Only successful runs: a failed run's fdb_latexmk records the error
	// state and makes latexmk skip the next run entirely (no fresh log).
	if state == "succeeded" {
		for _, name := range runner.Aux {
			if b, _ := a.fetchArtifact(jobID, name); b != nil {
				os.WriteFile(filepath.Join(hostDir, name), b, 0o644)
			}
		}
	}
	stdout, _ := a.fetchArtifact(jobID, "compile.log")
	exit := 0
	if state != "succeeded" {
		exit = 1 // CE semantics: nonzero latexmk exit reaches the CLSI as 1
	}
	j.finish(result{Stdout: clipLog(string(stdout)), ExitCode: exit})
}

// runSandboxCommand executes synctex/texcount in a throwaway sandbox
// container over a read-only snapshot: untrusted artifacts (synctex.gz,
// project files) are never parsed outside isolation.
func (a *adapter) runSandboxCommand(ctx context.Context, j *job, hostDir string, argv []string, entrypoint string, wait time.Duration, rewriteStdout bool) {
	timeout := a.maxTO
	if wait < timeout {
		timeout = wait
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tmp, err := os.MkdirTemp("", "overleaf-"+entrypoint+"-")
	if err != nil {
		j.finish(result{ExitCode: 1, Stderr: err.Error()})
		return
	}
	defer os.RemoveAll(tmp)
	if err := snapshotDir(hostDir, tmp); err != nil {
		j.finish(result{ExitCode: 1, Stderr: err.Error()})
		return
	}
	args := make([]string, len(argv)-1)
	for i, arg := range argv[1:] {
		args[i] = rewriteArg(arg)
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "podman", append([]string{"run", "--rm", "--network=none",
		"--entrypoint", entrypoint, // the image entrypoint is the compile script
		"-v", tmp + ":" + containerProject + ":ro", a.image}, args...)...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	res := result{Stdout: stdout.String(), Stderr: stderr.String()}
	if ctx.Err() != nil && errors.Is(ctx.Err(), context.Canceled) {
		j.finish(result{Terminated: true})
		return
	}
	if ee, ok := err.(*exec.ExitError); ok {
		res.ExitCode = ee.ExitCode()
	} else if err != nil {
		res.ExitCode = 1
		res.Stderr = err.Error()
	}
	if rewriteStdout {
		// The .synctex.gz records sandbox paths; map them back to the
		// prefix the CLSI parses against (synctexBaseDir = /compile).
		res.Stdout = strings.ReplaceAll(res.Stdout, containerProject+"/", clsiArgPrefix+"/")
	}
	j.finish(res)
}

// rewriteArg maps CLSI command arguments ($COMPILE_DIR/..., /compile/...,
// and synctex's "line:col:/compile/file" value forms) to the sandbox's
// project mount.
func rewriteArg(arg string) string {
	switch {
	case arg == compileDirPlaceholder || arg == clsiArgPrefix:
		return containerProject
	case strings.HasPrefix(arg, compileDirPlaceholder+"/"):
		return containerProject + "/" + strings.TrimPrefix(arg, compileDirPlaceholder+"/")
	case strings.HasPrefix(arg, clsiArgPrefix+"/"):
		return containerProject + "/" + strings.TrimPrefix(arg, clsiArgPrefix+"/")
	}
	// synctex -i/-o values: "line:col:/compile/file" / "page:h:v:/compile/file"
	if i := strings.Index(arg, ":"+clsiArgPrefix+"/"); i >= 0 {
		return arg[:i] + ":" + containerProject + "/" + arg[i+len(":"+clsiArgPrefix+"/"):]
	}
	return arg
}

// snapshotDir copies regular files into dst with their relative paths.
func snapshotDir(absDir, dst string) error {
	var total int64
	count := 0
	err := filepath.WalkDir(absDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == absDir {
			return nil
		}
		count++
		if count > maxEntries {
			return errors.New("too many files in directory")
		}
		rel, err := filepath.Rel(absDir, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.Mkdir(filepath.Join(dst, rel), 0o700)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil // symlinks and specials are skipped, not copied
		}
		if info.Size() > maxInput-total {
			return errors.New("directory exceeds upload size limit")
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		out, err := os.OpenFile(filepath.Join(dst, rel), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
		if err != nil {
			in.Close()
			return err
		}
		n, err := io.Copy(out, io.LimitReader(in, maxInput-total+1))
		ce := out.Close()
		total += n
		in.Close()
		if err != nil {
			return err
		}
		if ce != nil {
			return ce
		}
		if total > maxInput {
			return errors.New("directory exceeds upload size limit")
		}
		return nil
	})
	return err
}

// submit uploads the snapshot dir to the compile API and returns the job ID.
func (a *adapter) submit(ctx context.Context, dir, rootFile string) (string, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if rootFile != "main.tex" {
		if err := mw.WriteField("rootFile", rootFile); err != nil {
			return "", err
		}
	}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		part, err := mw.CreateFormFile("files", filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		_, err = io.Copy(part, f)
		return err
	})
	if err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", a.apiURL+"/v1/jobs", &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("API answered %d: %s", resp.StatusCode, b)
	}
	var v struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return "", err
	}
	if v.ID == "" {
		return "", errors.New("API returned no job id")
	}
	return v.ID, nil
}

// wait polls the job until it reaches a terminal state or ctx is done.
func (a *adapter) wait(ctx context.Context, jobID string) (string, error) {
	t := time.NewTicker(pollEvery)
	defer t.Stop()
	for {
		var v struct {
			State string `json:"state"`
		}
		req, err := http.NewRequestWithContext(ctx, "GET", a.apiURL+"/v1/jobs/"+jobID, nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("Authorization", "Bearer "+a.token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return "", err
		}
		err = json.NewDecoder(resp.Body).Decode(&v)
		resp.Body.Close()
		if err != nil {
			return "", err
		}
		switch v.State {
		case "succeeded", "failed", "timed_out", "cancelled":
			return v.State, nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-t.C:
		}
	}
}

func (a *adapter) fetchArtifact(jobID, name string) ([]byte, error) {
	req, err := http.NewRequest("GET", a.apiURL+"/v1/jobs/"+jobID+"/artifacts/"+name, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("artifact %s: %d", name, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxInput))
}

// clipLog keeps the head and tail of oversized logs.
func clipLog(log string) string {
	if len(log) <= logMax {
		return log
	}
	headEnd := strings.LastIndexByte(log[:logHead], '\n')
	if headEnd <= 0 {
		headEnd = logHead
	}
	head := log[:headEnd]
	tailStart := strings.IndexByte(log[len(log)-(logMax-logHead):], '\n')
	var tail string
	if tailStart < 0 {
		tail = log[len(log)-(logMax-logHead):]
	} else {
		tail = log[len(log)-(logMax-logHead)+tailStart+1:]
	}
	cut := len(log) - len(head) - len(tail)
	return head + "\n[… " + strconv.Itoa((cut+999)/1000) + " KB of the log left out …]\n" + tail
}
