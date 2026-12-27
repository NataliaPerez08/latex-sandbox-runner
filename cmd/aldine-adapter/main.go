// Aldine compiler adapter: speaks Aldine's compiler-service contract
// (POST /compile, /stop, /synctex, GET /health, /catalog) but delegates the
// typeset to the latex-sandbox-runner compile API. The sandbox never mounts
// Aldine's projects volume; this adapter is the bridge.
package main

import (
	"bytes"
	"context"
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
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"latex-sandbox-runner/internal/runner"
)

const (
	outSubdir = ".aldine-out"
	// Where compile.sh stages the project inside the sandbox container.
	containerProject = "/work/project/"
	maxEntries       = 512
	maxInput         = 32 << 20
	logMax           = 200_000
	logHead          = 20_000
	pollEvery        = 300 * time.Millisecond
	synctexWait      = 10 * time.Second
)

type adapter struct {
	apiURL string
	token  string
	image  string
	data   string

	mu    sync.Mutex
	jobs  map[string]string        // projectDir -> running job ID
	slots map[string]chan struct{} // tenant -> compile semaphore
}

func main() {
	addr := flag.String("addr", ":4020", "listen address (Aldine COMPILER_URL)")
	data := flag.String("data-dir", "", "Aldine DATA_DIR (projects volume, required)")
	apiURL := flag.String("api", "http://127.0.0.1:8080", "latex-sandbox-runner compile API")
	tokenFile := flag.String("api-token-file", "", "token file for the API (fallback $CREDENTIALS_DIRECTORY/worker-token)")
	image := flag.String("image", "localhost/latex-sandbox-runner:dev", "sandbox image (has synctex) for lookups")
	authFile := flag.String("auth-file", "", "inbound bearer token registry (JSON; fallback $CREDENTIALS_DIRECTORY/adapter-auth.json)")
	flag.Parse()
	if *data == "" {
		log.Fatal("-data-dir is required")
	}
	*tokenFile = credentialPath(*tokenFile, "worker-token")
	*authFile = credentialPath(*authFile, "adapter-auth.json")
	if *tokenFile == "" || *authFile == "" {
		log.Fatal("-api-token-file and -auth-file (or CREDENTIALS_DIRECTORY credentials) are required")
	}
	token, err := os.ReadFile(*tokenFile)
	if err != nil {
		log.Fatal(err)
	}
	root, err := filepath.Abs(*data)
	if err != nil {
		log.Fatal(err)
	}
	workerToken := strings.TrimSpace(string(token))
	auth, err := newAuthHolder(*authFile, root, workerToken)
	if err != nil {
		log.Fatalf("inbound authentication configuration: %v", err)
	}
	a := &adapter{
		apiURL: strings.TrimRight(*apiURL, "/"),
		token:  workerToken,
		image:  *image,
		data:   root,
		jobs:   map[string]string{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /compile", a.handleCompile)
	mux.HandleFunc("POST /stop", a.handleStop)
	mux.HandleFunc("POST /synctex", a.handleSynctex)
	mux.HandleFunc("GET /health", a.handleHealth)
	mux.HandleFunc("GET /catalog", a.handleCatalog)
	mux.HandleFunc("POST /format", a.handleFormat)
	mux.HandleFunc("GET /healthz", a.handleHealth)
	mux.HandleFunc("GET /readyz", a.handleReady)
	// Fail closed: no route is reachable without a valid bearer token.
	srv := &http.Server{Addr: *addr, Handler: a.withAuthHolder(auth, mux), ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	log.Printf("aldine adapter on %s (data: %s, api: %s)", *addr, *data, a.apiURL)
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
	writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
}

// projectRoot resolves a compiler-supplied projectDir under DATA_DIR.
func (a *adapter) projectRoot(projectDir string) (string, error) {
	if projectDir == "" || strings.Contains(projectDir, "..") || strings.Contains(projectDir, "\x00") {
		return "", errors.New("invalid projectDir")
	}
	root, err := filepath.Abs(a.data)
	if err != nil {
		return "", err
	}
	abs := filepath.Join(root, filepath.FromSlash(projectDir))
	if abs != root && !strings.HasPrefix(abs, root+string(os.PathSeparator)) {
		return "", errors.New("projectDir escapes DATA_DIR")
	}
	return abs, nil
}

type compileBody struct {
	ProjectDir  string `json:"projectDir"`
	RootFile    string `json:"rootFile"`
	Engine      string `json:"engine"`
	HaltOnError bool   `json:"haltOnError"`
	Draft       bool   `json:"draft"`
	Clean       bool   `json:"clean"`
}

func (a *adapter) handleCompile(w http.ResponseWriter, r *http.Request) {
	var body compileBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		badRequest(w, errors.New("invalid JSON body"))
		return
	}
	if body.Engine != "" && body.Engine != "pdf" {
		badRequest(w, fmt.Errorf("engine %q not supported by the sandbox (pdfLaTeX only)", body.Engine))
		return
	}
	if body.RootFile == "" {
		body.RootFile = "main.tex" // Aldine's default
	}
	absDir, err := a.authorizedProject(r, body.ProjectDir)
	if err != nil {
		if errors.Is(err, errProjectForbidden) {
			forbidden(w)
		} else {
			badRequest(w, err)
		}
		return
	}
	if !runner.ValidRootFile(filepath.ToSlash(body.RootFile)) {
		badRequest(w, errors.New("invalid rootFile"))
		return
	}
	rootFile := filepath.ToSlash(body.RootFile)
	if st, err := os.Lstat(filepath.Join(absDir, filepath.FromSlash(rootFile))); err != nil || !st.Mode().IsRegular() {
		badRequest(w, fmt.Errorf("root file not found: %s", rootFile))
		return
	}
	rootDir := path.Dir(rootFile) // "." when the root is top-level
	base := strings.TrimSuffix(path.Base(rootFile), ".tex")
	if strings.ContainsAny(rootFile, " \t") {
		badRequest(w, errors.New("rootFile with spaces is not supported"))
		return
	}
	if body.Clean {
		if err := os.RemoveAll(filepath.Join(absDir, filepath.FromSlash(rootDir), outSubdir)); err != nil {
			badRequest(w, fmt.Errorf("cannot clean output: %v", err))
			return
		}
	}

	release, ok := a.acquireCompileSlot(identityFrom(r))
	if !ok {
		quotaExceeded(w)
		return
	}
	defer release()
	runnerTok := runnerToken(identityFrom(r), a.token)

	start := time.Now()
	tmp, err := os.MkdirTemp("", "aldine-compile-")
	if err != nil {
		badRequest(w, err)
		return
	}
	defer os.RemoveAll(tmp)
	if err := snapshotProject(absDir, tmp); err != nil {
		badRequest(w, err)
		return
	}

	jobID, err := a.submit(r.Context(), runnerTok, tmp, rootFile)
	if err != nil {
		badRequest(w, fmt.Errorf("sandbox submit failed: %v", err))
		return
	}
	a.setJob(absDir, jobID)
	defer a.delJob(absDir, jobID)
	state, err := a.wait(r.Context(), runnerTok, jobID)
	if err != nil {
		badRequest(w, fmt.Errorf("sandbox job failed: %v", err))
		return
	}

	// Publish artifacts into the project tree where the app server reads them.
	outAbs := filepath.Join(absDir, filepath.FromSlash(rootDir), outSubdir)
	// 0770 + setgid inheritance (UMask=0002) lets both the Aldine app (aldine)
	// and this adapter (latex, group aldine) publish artifacts.
	if err := os.MkdirAll(outAbs, 0o770); err != nil {
		badRequest(w, err)
		return
	}
	rel := func(name string) string { return path.Join(rootDir, outSubdir, name) }
	pdf, _ := a.fetchArtifact(runnerTok, jobID, "output.pdf")
	logB, _ := a.fetchArtifact(runnerTok, jobID, "output.log")
	syn, _ := a.fetchArtifact(runnerTok, jobID, "output.synctex.gz")
	var logText string
	if logB != nil {
		if err := os.WriteFile(filepath.Join(outAbs, base+".log"), logB, 0o660); err != nil {
			badRequest(w, err)
			return
		}
		logText = string(logB)
	}
	if syn != nil {
		if err := os.WriteFile(filepath.Join(outAbs, base+".synctex.gz"), syn, 0o660); err != nil {
			badRequest(w, err)
			return
		}
	}
	var pdfRel any
	if pdf != nil {
		if err := os.WriteFile(filepath.Join(outAbs, base+".pdf"), pdf, 0o660); err != nil {
			badRequest(w, err)
			return
		}
		pdfRel = rel(base + ".pdf")
	}

	resp := map[string]any{
		"ok":           state == "succeeded",
		"timedOut":     state == "timed_out",
		"exitCode":     map[bool]int{true: 0, false: 1}[state == "succeeded"],
		"pdf":          pdfRel,
		"pdfFresh":     pdfRel != nil,
		"synctex":      nil,
		"synctexFresh": false,
		"log":          clipLog(logText),
		"errors":       parseErrors(logText, absDir, rootDir),
		"durationMs":   time.Since(start).Milliseconds(),
	}
	if syn != nil {
		resp["synctex"] = rel(base + ".synctex.gz")
		resp["synctexFresh"] = true
	}
	if body.Draft {
		// The sandbox always runs a full compile; a draft owes no rerun.
		resp["draft"] = true
		resp["needsFullRun"] = false
	}
	switch state {
	case "cancelled":
		resp["stopped"] = true
		resp["log"] = ""
		resp["errors"] = []any{}
		resp["pdf"] = nil
		resp["pdfFresh"] = false
		resp["synctex"] = nil
		resp["synctexFresh"] = false
	case "timed_out":
		if logText == "" {
			resp["log"] = "Compile exceeded the sandbox timeout."
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// snapshotProject copies regular files (no .git, no .aldine-out) into dst with
// their relative paths.
func snapshotProject(absDir, dst string) error {
	var total int64
	count := 0
	err := filepath.WalkDir(absDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == absDir {
			return nil
		}
		if d.Name() == ".git" || d.Name() == outSubdir {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		count++
		if count > maxEntries {
			return errors.New("too many files in project")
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
			return fmt.Errorf("non-regular file in project: %s", rel)
		}
		if info.Size() > maxInput-total {
			return errors.New("project exceeds upload size limit")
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
			return errors.New("project exceeds upload size limit")
		}
		return nil
	})
	return err
}

// submit uploads the snapshot dir to the compile API and returns the job ID.
func (a *adapter) submit(ctx context.Context, tok, dir, rootFile string) (string, error) {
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
	req.Header.Set("Authorization", "Bearer "+tok)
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

// wait polls the job until it reaches a terminal state.
func (a *adapter) wait(ctx context.Context, tok, jobID string) (string, error) {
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
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return "", err
		}
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			return "", fmt.Errorf("worker poll answered %d: %s", resp.StatusCode, b)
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

func (a *adapter) fetchArtifact(tok, jobID, name string) ([]byte, error) {
	req, err := http.NewRequest("GET", a.apiURL+"/v1/jobs/"+jobID+"/artifacts/"+name, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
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

func (a *adapter) handleStop(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ProjectDir string `json:"projectDir"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		badRequest(w, errors.New("invalid JSON body"))
		return
	}
	absDir, err := a.authorizedProject(r, body.ProjectDir)
	if err != nil {
		if errors.Is(err, errProjectForbidden) {
			forbidden(w)
		} else {
			badRequest(w, err)
		}
		return
	}
	jobID := a.getJob(absDir)
	stopped := 0
	if jobID != "" {
		req, err := http.NewRequestWithContext(r.Context(), "DELETE", a.apiURL+"/v1/jobs/"+jobID, nil)
		if err == nil {
			req.Header.Set("Authorization", "Bearer "+runnerToken(identityFrom(r), a.token))
			if resp, err := http.DefaultClient.Do(req); err == nil {
				resp.Body.Close()
				stopped = 1
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "stopped": stopped})
}

func (a *adapter) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"texlive":     map[string]string{"release": "unknown", "scheme": "unknown"},
		"thumbnails":  "none",
		"latexindent": map[string]any{"available": false, "error": "not delegated to the sandbox"},
	})
}

// handleReady reports dependency health. It is authenticated like every
// other route; monitoring must present a read-only bearer token.
func (a *adapter) handleReady(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", a.apiURL+"/healthz", nil)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "worker unavailable"})
		return
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "worker unavailable"})
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "worker unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "worker": "ok"})
}

func (a *adapter) handleCatalog(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "generatedAt": time.Now().UTC().Format(time.RFC3339), "classes": []any{}})
}

func (a *adapter) handleFormat(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "reason": "unavailable"})
}

// synctexBody mirrors the inverse/forward lookup payload sent by Aldine. X and
// Y are float64: inverse SyncTeX coordinates are real numbers in PDF points
// (e.g. 393.7185), not integers.
type synctexBody struct {
	ProjectDir string  `json:"projectDir"`
	RootFile   string  `json:"rootFile"`
	Direction  string  `json:"direction"`
	File       string  `json:"file"`
	Line       int     `json:"line"`
	Column     int     `json:"column"`
	Page       int     `json:"page"`
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
}

func synctexInverseArg(page int, x, y float64, pdf string) string {
	return fmt.Sprintf("%d:%.3f:%.3f:%s", page, x, y, pdf)
}

// stageSynctex copies only the PDF and SyncTeX data to a private temp dir
// readable by the container's mapped uid. Aldine's .aldine-out files are
// 0640 aldine:aldine, which an unprivileged rootless container running as the
// adapter user cannot read directly.
func stageSynctex(outDir, base string) (string, error) {
	tmp, err := os.MkdirTemp("", "aldine-synctex-")
	if err != nil {
		return "", err
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(tmp)
		}
	}()
	if err := os.Chmod(tmp, 0o755); err != nil {
		return "", err
	}
	for _, name := range []string{base + ".pdf", base + ".synctex.gz", base + ".synctex"} {
		in, err := os.Open(filepath.Join(outDir, name))
		if err != nil {
			continue // .synctex.gz and .synctex are alternatives
		}
		out, err := os.OpenFile(filepath.Join(tmp, name), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			in.Close()
			return "", err
		}
		_, err = io.Copy(out, in)
		in.Close()
		cerr := out.Close()
		if err != nil {
			return "", err
		}
		if cerr != nil {
			return "", cerr
		}
	}
	if _, err := os.Stat(filepath.Join(tmp, base+".pdf")); err != nil {
		return "", fmt.Errorf("missing PDF for synctex: %w", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, base+".synctex.gz")); err != nil {
		if _, e2 := os.Stat(filepath.Join(tmp, base+".synctex")); e2 != nil {
			return "", fmt.Errorf("missing SyncTeX data for %s", base)
		}
	}
	ok = true
	return tmp, nil
}

// handleSynctex runs the synctex CLI inside a throwaway sandbox container over
// the project's .aldine-out (read-only): untrusted synctex.gz is never parsed
// outside isolation. Paths inside the archive are project-relative (the
// sandbox compiles from the project root), so no path rewriting is needed.
func (a *adapter) handleSynctex(w http.ResponseWriter, r *http.Request) {
	var body synctexBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		badRequest(w, errors.New("invalid JSON body"))
		return
	}
	if body.RootFile == "" {
		body.RootFile = "main.tex" // Aldine's default
	}
	absDir, err := a.authorizedProject(r, body.ProjectDir)
	if err != nil {
		if errors.Is(err, errProjectForbidden) {
			forbidden(w)
		} else {
			badRequest(w, err)
		}
		return
	}
	if !runner.ValidRootFile(filepath.ToSlash(body.RootFile)) {
		badRequest(w, errors.New("invalid rootFile"))
		return
	}
	rootFile := filepath.ToSlash(body.RootFile)
	rootDir := path.Dir(rootFile)
	base := strings.TrimSuffix(path.Base(rootFile), ".tex")
	outAbs := filepath.Join(absDir, filepath.FromSlash(rootDir), outSubdir)
	stage, err := stageSynctex(outAbs, base)
	if err != nil {
		badRequest(w, err)
		return
	}
	defer os.RemoveAll(stage)
	pdf := "/out/" + base + ".pdf"
	var args []string
	if body.Direction == "forward" {
		input := body.File
		if input == "" {
			input = rootFile
		}
		// The client names files project-relative; synctex records are
		// relative to the root file's dir (latexmk -cd), like Aldine's compiler.
		if rel, err := filepath.Rel(filepath.FromSlash(rootDir), filepath.FromSlash(input)); err == nil && rel != "." {
			input = rel
		} else {
			input = path.Base(rootFile)
		}
		args = []string{"view", "-i", fmt.Sprintf("%d:%d:%s", body.Line, body.Column, input), "-o", pdf}
	} else {
		args = []string{"edit", "-o", synctexInverseArg(body.Page, body.X, body.Y, pdf)}
	}
	ctx, cancel := context.WithTimeout(r.Context(), synctexWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, "podman", append([]string{"run", "--rm", "--network=none",
		"--entrypoint", "synctex", // the image's entrypoint is the compile script
		"-v", stage + ":/out:ro", a.image}, args...)...)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		badRequest(w, fmt.Errorf("synctex lookup failed: %v", err))
		return
	}
	records := parseRecords(stdout.String())
	// Inverse records name inputs as TeX opened them inside the sandbox:
	// relative to the compile dir, or absolute under the container's project
	// root (/work/project). Map both back to project-relative paths like
	// Aldine's compiler; installed files (other absolute paths) stay as
	// reported.
	compileDir := filepath.Join(absDir, filepath.FromSlash(rootDir))
	for _, rec := range records {
		input, _ := rec["input"].(string)
		if input == "" {
			continue
		}
		if strings.HasPrefix(input, containerProject) {
			// Container-absolute: already project-relative, just clean it.
			abs, err := filepath.Abs(filepath.Join(absDir, filepath.FromSlash(strings.TrimPrefix(input, containerProject))))
			if err == nil && (abs == absDir || strings.HasPrefix(abs, absDir+string(os.PathSeparator))) {
				if rel, err := filepath.Rel(absDir, abs); err == nil {
					rec["input"] = filepath.ToSlash(rel)
				}
			}
			continue
		}
		if filepath.IsAbs(input) {
			continue
		}
		abs, err := filepath.Abs(filepath.Join(compileDir, filepath.FromSlash(input)))
		if err != nil {
			continue
		}
		if abs == absDir || strings.HasPrefix(abs, absDir+string(os.PathSeparator)) {
			if rel, err := filepath.Rel(absDir, abs); err == nil {
				rec["input"] = filepath.ToSlash(rel)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "records": records})
}

var recordRe = regexp.MustCompile(`(?m)^(Page|x|y|h|v|W|H|Input|Line|Column):(.*)$`)

// parseRecords turns the synctex CLI output into record maps, mirroring
// Aldine's compiler.
func parseRecords(out string) []map[string]any {
	var records []map[string]any
	var cur map[string]any
	for _, m := range recordRe.FindAllStringSubmatch(out, -1) {
		key, val := m[1], strings.TrimSpace(m[2])
		if key == "Page" || key == "Input" {
			if cur != nil {
				records = append(records, cur)
			}
			cur = map[string]any{}
		}
		if cur == nil {
			continue
		}
		if n, err := strconv.Atoi(val); err == nil {
			cur[strings.ToLower(key)] = n
		} else if f, err := strconv.ParseFloat(val, 64); err == nil {
			cur[strings.ToLower(key)] = f
		} else {
			cur[strings.ToLower(key)] = val
		}
	}
	if cur != nil {
		records = append(records, cur)
	}
	return records
}

var errorRe = regexp.MustCompile(`(?m)^([^\s:][^:\n]*\.tex):(\d+): (.*)$`)

// parseErrors extracts -file-line-error lines from the TeX log. Paths are
// relative to the compile dir (the root file's dir); in-project ones are
// reduced to project-relative paths like Aldine's compiler.
func parseErrors(log string, absDir, rootDir string) []map[string]any {
	var errs []map[string]any
	seen := map[string]bool{}
	compileDir := filepath.Join(absDir, filepath.FromSlash(rootDir))
	for _, m := range errorRe.FindAllStringSubmatch(log, -1) {
		key := m[1] + "\x00" + m[2] + "\x00" + m[3]
		if seen[key] {
			continue
		}
		seen[key] = true
		line, _ := strconv.Atoi(m[2])
		file := filepath.ToSlash(filepath.Clean(m[1]))
		if !filepath.IsAbs(file) {
			if abs, err := filepath.Abs(filepath.Join(compileDir, filepath.FromSlash(file))); err == nil {
				if abs == absDir || strings.HasPrefix(abs, absDir+string(os.PathSeparator)) {
					if rel, err := filepath.Rel(absDir, abs); err == nil {
						file = filepath.ToSlash(rel)
					}
				}
			}
		}
		errs = append(errs, map[string]any{
			"type":    "error",
			"file":    file,
			"line":    line,
			"message": m[3],
		})
	}
	if errs == nil {
		errs = []map[string]any{}
	}
	return errs
}

// clipLog keeps the head and tail of oversized logs, like Aldine's compiler.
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
