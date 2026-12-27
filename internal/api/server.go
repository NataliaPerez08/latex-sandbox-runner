// Package api exposes a local, versioned HTTP API for compile jobs.
// Every bearer token maps to one tenant; jobs are authorized per
// operation and stored under the tenant's directory. Artifacts are
// untrusted content and are never rendered inline.
package api

import (
	"context"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"latex-sandbox-runner/internal/runner"
)

const (
	maxUploadTotal = 32 << 20
	maxUploadBody  = 40 << 20
	maxUploadFiles = 512
)

type Config struct {
	Runner      *runner.Runner
	Jobs        *runner.FileJobStore
	Tokens      map[string]string // bearer token -> tenant
	Image       string
	JobsDir     string
	Queue       int           // waiting queue capacity
	Concurrency int           // parallel compiles
	RatePerMin  int           // max POST /v1/jobs per minute; 0 = unlimited
	Quota       int           // max active jobs per tenant; 0 = unlimited
	Retention   time.Duration // delete finished jobs older than this; 0 = disabled
	// CleanupInterval controls periodic retention scans; 0 uses a 5m default.
	CleanupInterval time.Duration
	// StorageBudget caps bytes reserved for job directories; 0 = unlimited.
	StorageBudget int64
	// MetricsAdminTokens grants access to /metrics (operational/admin view).
	// Tokens not present here receive 403 on /metrics.
	MetricsAdminTokens map[string]struct{}
}

type jobControl struct {
	ctx    context.Context
	cancel context.CancelFunc
	mu     sync.Mutex
	// requested is set by DELETE to override the final state with cancelled.
	requested bool
	// tenant owns the quota slot released when the job goes terminal.
	tenant string
}

type Server struct {
	cfg      Config
	queue    chan string
	controls sync.Map // id -> *jobControl
	base     context.Context
	mux      *http.ServeMux
	window   struct {
		mu      sync.Mutex
		minute  int64
		count   int
		tenants map[string]int // tenant -> submissions in the current minute
	}
	metrics struct {
		mu     sync.Mutex
		counts map[string]map[string]int // tenant -> state -> count
	}
	inflightMu sync.Mutex
	inflight   map[string]int // tenant -> accepted-but-not-terminal jobs
	storage    storageAccount
	cleanupMu  sync.Mutex
	cleanupWG  sync.WaitGroup
}

func NewServer(base context.Context, cfg Config) *Server {
	if cfg.Queue < 1 {
		cfg.Queue = 1
	}
	if cfg.Concurrency < 1 {
		cfg.Concurrency = 1
	}
	if cfg.Retention > 0 && cfg.CleanupInterval <= 0 {
		cfg.CleanupInterval = 5 * time.Minute
	}
	s := &Server{cfg: cfg, base: base, queue: make(chan string, cfg.Queue)}
	s.metrics.counts = map[string]map[string]int{}
	s.inflight = map[string]int{}
	s.storage.init(cfg.StorageBudget)
	if cfg.StorageBudget > 0 {
		s.recountStorage()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/jobs", s.handleSubmit)
	mux.HandleFunc("GET /v1/jobs/{id}", s.handleGet)
	mux.HandleFunc("DELETE /v1/jobs/{id}", s.handleDelete)
	mux.HandleFunc("GET /v1/jobs/{id}/artifacts/{name}", s.handleArtifact)
	mux.HandleFunc("GET /metrics", s.handleMetrics)
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /openapi.yaml", s.handleOpenAPI)
	mux.HandleFunc("GET /docs", s.handleDocs)
	s.mux = mux
	for i := 0; i < cfg.Concurrency; i++ {
		go s.worker()
	}
	if cfg.Retention > 0 {
		s.cleanupWG.Add(1)
		go s.retentionLoop()
	}
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/v1/") || r.URL.Path == "/metrics" {
		tenant, admin, ok := s.authorized(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "missing or invalid bearer token")
			return
		}
		if r.URL.Path == "/metrics" && !admin {
			writeError(w, http.StatusForbidden, "metrics access requires admin token")
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), tenantKey{}, tenant))
	}
	s.mux.ServeHTTP(w, r)
}

type tenantKey struct{}

func tenantFrom(r *http.Request) string {
	t, _ := r.Context().Value(tenantKey{}).(string)
	return t
}

// authorized resolves the bearer token to a tenant and admin role. All tokens
// are compared so timing does not reveal which one matched.
func (s *Server) authorized(r *http.Request) (tenant string, admin bool, ok bool) {
	got, pref := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !pref || got == "" {
		return "", false, false
	}
	for tok, t := range s.cfg.Tokens {
		if subtle.ConstantTimeCompare([]byte(got), []byte(tok)) == 1 {
			tenant = t
			_, admin = s.cfg.MetricsAdminTokens[tok]
			ok = true
		}
	}
	return tenant, admin, ok
}

// allowSubmit is a fixed-window rate limit: RatePerMin per tenant, with a
// global ceiling of RatePerMin times the number of tokens so one tenant
// cannot exhaust the shared submission budget for everyone.
func (s *Server) allowSubmit(tenant string) bool {
	if s.cfg.RatePerMin <= 0 {
		return true
	}
	s.window.mu.Lock()
	defer s.window.mu.Unlock()
	now := time.Now().Unix() / 60
	if now != s.window.minute {
		s.window.minute, s.window.count = now, 0
		s.window.tenants = map[string]int{}
	}
	if s.window.tenants[tenant] >= s.cfg.RatePerMin {
		return false
	}
	globalCap := s.cfg.RatePerMin * len(s.cfg.Tokens)
	if globalCap < s.cfg.RatePerMin {
		globalCap = s.cfg.RatePerMin
	}
	if s.window.count >= globalCap {
		return false
	}
	s.window.tenants[tenant]++
	s.window.count++
	return true
}

func terminal(state runner.State) bool {
	switch state {
	case runner.StateSucceeded, runner.StateFailed, runner.StateTimedOut, runner.StateCancelled:
		return true
	}
	return false
}

func (s *Server) recordFinal(j *runner.Job) {
	s.metrics.mu.Lock()
	if s.metrics.counts[j.Tenant] == nil {
		s.metrics.counts[j.Tenant] = map[string]int{}
	}
	s.metrics.counts[j.Tenant][string(j.State)]++
	s.metrics.mu.Unlock()
}

type jobView struct {
	ID      string     `json:"id"`
	Tenant  string     `json:"tenant,omitempty"`
	State   string     `json:"state"`
	Created time.Time  `json:"created_at"`
	Started *time.Time `json:"started_at,omitempty"`
	Ended   *time.Time `json:"ended_at,omitempty"`
	Error   string     `json:"error,omitempty"`
}

func view(j *runner.Job) jobView {
	v := jobView{ID: j.ID, Tenant: j.Tenant, State: string(j.State), Created: j.Created, Error: j.Error}
	if !j.Started.IsZero() {
		v.Started = &j.Started
	}
	if !j.Ended.IsZero() {
		v.Ended = &j.Ended
	}
	return v
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// ownJob loads a job and enforces tenant ownership; foreign jobs are 404.
func (s *Server) ownJob(w http.ResponseWriter, r *http.Request) *runner.Job {
	j, err := s.cfg.Jobs.Get(r.Context(), r.PathValue("id"))
	if err != nil || j.Tenant != tenantFrom(r) {
		writeError(w, http.StatusNotFound, "job not found")
		return nil
	}
	return j
}

// drainBody reads what the client is still sending (bounded) so an early
// rejection is delivered as a clean response instead of a reset mid-upload.
func drainBody(r *http.Request) {
	io.Copy(io.Discard, io.LimitReader(r.Body, 64<<20))
}

func (s *Server) handleSubmit(w http.ResponseWriter, r *http.Request) {
	tenant := tenantFrom(r)
	if !s.allowSubmit(tenant) {
		drainBody(r)
		writeError(w, http.StatusTooManyRequests, "submission rate limit exceeded")
		return
	}
	// Idempotent replay: a known key returns the existing job without re-running.
	if key := r.Header.Get("Idempotency-Key"); key != "" {
		if j := s.findByKey(key, tenant); j != nil {
			writeJSON(w, http.StatusOK, view(j))
			return
		}
	}
	// Quota counts accepted-but-not-terminal jobs in memory: a disk-based
	// count loses races against concurrent submissions (all pass the check
	// before any state is persisted).
	accepted := false
	if s.cfg.Quota > 0 {
		s.inflightMu.Lock()
		if s.inflight[tenant] >= s.cfg.Quota {
			s.inflightMu.Unlock()
			drainBody(r)
			writeError(w, http.StatusTooManyRequests, "tenant quota exceeded")
			return
		}
		s.inflight[tenant]++
		s.inflightMu.Unlock()
		// Any rejection below must give the slot back.
		defer func() {
			if !accepted {
				s.inflightDone(tenant)
			}
		}()
	}
	if len(s.queue) >= cap(s.queue) {
		drainBody(r)
		writeError(w, http.StatusServiceUnavailable, "queue full")
		return
	}
	job, err := runner.NewJob("", "", s.cfg.Image)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !s.reserveStorage(job.ID) {
		drainBody(r)
		writeError(w, http.StatusInsufficientStorage, "storage budget exceeded")
		return
	}
	defer func() {
		if !accepted {
			s.releaseStorage(job.ID)
		}
	}()
	job.Tenant = tenant
	job.IdempotencyKey = r.Header.Get("Idempotency-Key")
	dir := filepath.Join(s.cfg.JobsDir, tenant, job.ID)
	input := filepath.Join(dir, "input")
	if err := os.MkdirAll(input, 0700); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBody)
	rootFile, err := s.receive(r, input)
	if err != nil {
		os.RemoveAll(dir)
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if rootFile != "" {
		if !runner.ValidRootFile(filepath.ToSlash(rootFile)) {
			os.RemoveAll(dir)
			writeError(w, http.StatusBadRequest, "invalid rootFile")
			return
		}
		rootFile = filepath.ToSlash(filepath.Clean(rootFile))
	} else {
		rootFile = "main.tex"
	}
	if st, err := os.Lstat(filepath.Join(input, filepath.FromSlash(rootFile))); err != nil || !st.Mode().IsRegular() {
		os.RemoveAll(dir)
		writeError(w, http.StatusBadRequest, "root file missing from upload")
		return
	}
	job.RootFile = rootFile
	job.Input = input
	job.Output = filepath.Join(dir, "artifacts")
	if err := s.cfg.Jobs.Save(r.Context(), job); err != nil {
		os.RemoveAll(dir)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	ctl := &jobControl{tenant: tenant}
	ctl.ctx, ctl.cancel = context.WithCancel(s.base)
	s.controls.Store(job.ID, ctl)
	// Non-blocking enqueue: if a concurrent submit filled the queue after the
	// check above, fail cleanly instead of blocking while holding the quota
	// and storage reservations (NEW-05).
	select {
	case s.queue <- job.ID:
	default:
		s.controls.Delete(job.ID)
		ctl.cancel()
		os.RemoveAll(dir)
		writeError(w, http.StatusServiceUnavailable, "queue full")
		return
	}
	accepted = true
	w.Header().Set("Location", "/v1/jobs/"+job.ID)
	writeJSON(w, http.StatusAccepted, map[string]string{"id": job.ID})
}

// inflightDone releases a quota slot when a job reaches a terminal state.
func (s *Server) inflightDone(tenant string) {
	s.inflightMu.Lock()
	s.inflight[tenant]--
	if s.inflight[tenant] <= 0 {
		delete(s.inflight, tenant)
	}
	s.inflightMu.Unlock()
}

// receive writes multipart files into dst under the input limits and returns
// the optional rootFile form value: regular files only, relative paths
// (subdirectories preserved), no .git. Streams via MultipartReader because
// ParseMultipartForm flattens filenames through filepath.Base.
func (s *Server) receive(r *http.Request, dst string) (string, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return "", err
	}
	var total int64
	count := 0
	rootFile := ""
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		if part.FileName() == "" {
			if part.FormName() == "rootFile" {
				b, err := io.ReadAll(io.LimitReader(part, 256))
				part.Close()
				if err != nil {
					return "", err
				}
				rootFile = strings.TrimSpace(string(b))
			}
			continue // non-file form field
		}
		name, err := cleanName(rawFilename(part))
		if err != nil {
			return "", err
		}
		count++
		if count > maxUploadFiles {
			return "", errors.New("too many files")
		}
		if err := os.MkdirAll(filepath.Join(dst, filepath.Dir(name)), 0700); err != nil {
			return "", err
		}
		out, err := os.OpenFile(filepath.Join(dst, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			part.Close()
			return "", err
		}
		n, err := io.Copy(out, io.LimitReader(part, maxUploadTotal-total+1))
		ce := out.Close()
		part.Close()
		total += n
		if err != nil {
			return "", err
		}
		if ce != nil {
			return "", ce
		}
		if total > maxUploadTotal {
			return "", errors.New("upload size limit exceeded")
		}
	}
	return rootFile, nil
}

// rawFilename extracts the filename as the client sent it. Go's multipart
// reader reduces part.FileName() to its base name; subdirectory structure
// only survives by parsing the raw Content-Disposition header. cleanName
// remains the sanitizing layer.
func rawFilename(part *multipart.Part) string {
	if v := part.Header.Get("Content-Disposition"); v != "" {
		if _, params, err := mime.ParseMediaType(v); err == nil {
			if f, ok := params["filename"]; ok && f != "" {
				return f
			}
		}
	}
	return part.FileName()
}

// cleanName sanitizes a client-supplied filename to a relative path.
func cleanName(name string) (string, error) {
	name = filepath.ToSlash(name)
	if name == "" || strings.Contains(name, "..") || strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("invalid filename: %q", name)
	}
	p := filepath.Clean(name)
	for _, part := range strings.Split(p, "/") {
		if part == ".git" {
			return "", fmt.Errorf(".git not allowed: %q", name)
		}
	}
	if p == "." || p == "" {
		return "", fmt.Errorf("invalid filename: %q", name)
	}
	return p, nil
}

func (s *Server) findByKey(key, tenant string) *runner.Job {
	jobs, err := s.cfg.Jobs.List(context.Background())
	if err != nil {
		return nil
	}
	for _, j := range jobs {
		if j.IdempotencyKey == key && j.Tenant == tenant {
			return j
		}
	}
	return nil
}

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request) {
	if j := s.ownJob(w, r); j != nil {
		writeJSON(w, http.StatusOK, view(j))
	}
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	j := s.ownJob(w, r)
	if j == nil {
		return
	}
	switch j.State {
	case runner.StateSucceeded, runner.StateFailed, runner.StateTimedOut, runner.StateCancelled:
		writeError(w, http.StatusConflict, "job already finished: "+string(j.State))
	case runner.StateQueued:
		j.State = runner.StateCancelled
		j.Error = "cancelled before start"
		j.Ended = time.Now()
		if err := s.cfg.Jobs.Save(r.Context(), j); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.recordFinal(j)
		// The worker may have dequeued this job before the save landed and
		// be mid-flight on the stale queued state; cancel its context so it
		// cannot resurrect the job as preparing/running.
		if c, ok := s.controls.Load(j.ID); ok {
			ctl := c.(*jobControl)
			ctl.mu.Lock()
			ctl.requested = true
			ctl.cancel()
			ctl.mu.Unlock()
		}
		writeJSON(w, http.StatusOK, view(j))
	default: // preparing or running: cancel the real container
		if c, ok := s.controls.Load(j.ID); ok {
			ctl := c.(*jobControl)
			ctl.mu.Lock()
			ctl.requested = true
			ctl.cancel()
			ctl.mu.Unlock()
		}
		writeJSON(w, http.StatusOK, map[string]string{"id": j.ID, "state": "cancelling"})
	}
}

func (s *Server) handleArtifact(w http.ResponseWriter, r *http.Request) {
	j := s.ownJob(w, r)
	if j == nil {
		return
	}
	name := r.PathValue("name")
	if !runner.Allowed[name] {
		writeError(w, http.StatusNotFound, "artifact not found")
		return
	}
	f, err := os.Open(filepath.Join(s.cfg.JobsDir, j.Tenant, j.ID, "artifacts", name))
	if err != nil {
		writeError(w, http.StatusNotFound, "artifact not found")
		return
	}
	defer f.Close()
	// Artifacts are untrusted content: never rendered inline.
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.WriteHeader(http.StatusOK)
	io.Copy(w, f)
}

// handleMetrics exposes operational counters; no document data is included.
// Per-tenant counters are admin-only (SBXR-05/R5): tenant tokens get 403 at
// the auth gate. Global queue depth is operational and contains no tenant data.
func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	var b strings.Builder
	b.WriteString("# TYPE jobs_total counter\n")
	s.metrics.mu.Lock()
	for tenant, states := range s.metrics.counts {
		for state, n := range states {
			fmt.Fprintf(&b, "jobs_total{tenant=%q,state=%q} %d\n", tenant, state, n)
		}
	}
	s.metrics.mu.Unlock()
	fmt.Fprintf(&b, "# TYPE queue_depth gauge\nqueue_depth %d\n", len(s.queue))
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	w.Write([]byte(b.String()))
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// openapiSpec is the API contract embedded in the binary: the served document
// and the source of truth reviewed with the handlers.
//
//go:embed openapi.yaml
var openapiSpec []byte

// handleOpenAPI serves the embedded OpenAPI description. It is public, like
// /healthz: it exposes only the API contract, never tenant data.
func (s *Server) handleOpenAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/yaml")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(openapiSpec)
}

// swaggerUIHTML renders the contract with Swagger UI. Assets come from a
// version-pinned CDN build, so the page needs Internet in the browser;
// /openapi.yaml stays available offline for tooling (codegen, linters).
const swaggerUIHTML = `<!DOCTYPE html>
<html lang="es">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Compile API — Swagger UI</title>
  <link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5.36.0/swagger-ui.css">
</head>
<body>
  <div id="swagger-ui"></div>
  <script src="https://unpkg.com/swagger-ui-dist@5.36.0/swagger-ui-bundle.js" crossorigin></script>
  <script>
    window.ui = SwaggerUIBundle({
      url: "/openapi.yaml",
      dom_id: "#swagger-ui",
      deepLinking: true,
      tryItOutEnabled: true
    });
  </script>
</body>
</html>
`

func (s *Server) handleDocs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write([]byte(swaggerUIHTML))
}

func (s *Server) worker() {
	for id := range s.queue {
		s.runJob(id)
	}
}

func (s *Server) runJob(id string) {
	c, ok := s.controls.Load(id)
	if !ok {
		return
	}
	ctl := c.(*jobControl)
	if s.cfg.Quota > 0 {
		defer s.inflightDone(ctl.tenant)
	}
	defer func() {
		ctl.cancel()
		s.controls.Delete(id)
	}()
	j, err := s.cfg.Jobs.Get(context.Background(), id)
	if err != nil {
		return
	}
	if j.State == runner.StateCancelled {
		return // cancelled while queued
	}
	err = s.cfg.Runner.Run(ctl.ctx, j)
	ctl.mu.Lock()
	requested := ctl.requested
	ctl.mu.Unlock()
	if err != nil {
		j.Error = err.Error()
	}
	if requested && j.State != runner.StateSucceeded {
		j.State = runner.StateCancelled
	}
	if serr := s.cfg.Jobs.Save(context.Background(), j); serr != nil {
		log.Printf("job %s: state save failed: %v", id, serr)
	}
	s.recordFinal(j)
	log.Printf("job %s: %s (err=%v)", id, j.State, err)
}

// Recover marks jobs left non-terminal by a previous process as failed.
// These jobs are orphans: this process owns execution and it restarted, so no
// runtime is still attached. The transition is terminal and idempotent.
func (s *Server) Recover() error {
	jobs, err := s.cfg.Jobs.List(context.Background())
	if err != nil {
		return err
	}
	now := time.Now()
	for _, j := range jobs {
		if !terminal(j.State) {
			j.State = runner.StateFailed
			j.Error = "interrupted by server restart"
			if j.Ended.IsZero() {
				j.Ended = now
			}
			if err := s.cfg.Jobs.Save(context.Background(), j); err != nil {
				return err
			}
			log.Printf("recovered orphan job %s: marked failed (interrupted by restart)", j.ID)
		}
	}
	return nil
}

// CollectOrphans removes leftover latex-job-* containers from crashed runs.
func (s *Server) CollectOrphans() {
	out, err := exec.Command("podman", "ps", "-a", "--filter", "name=latex-job-", "--format", "{{.Names}}").Output()
	if err != nil {
		log.Printf("orphan scan failed: %v", err)
		return
	}
	for _, name := range strings.Fields(string(out)) {
		if err := exec.Command("podman", "rm", "-f", "--ignore", name).Run(); err != nil {
			log.Printf("orphan removal failed for %s: %v", name, err)
		} else {
			log.Printf("removed orphan container %s", name)
		}
	}
}

// WaitCleanup blocks until the retention loop has stopped. It returns
// immediately when retention is disabled.
func (s *Server) WaitCleanup() {
	s.cleanupWG.Wait()
}

// retentionLoop periodically deletes finished jobs older than Retention.
// It runs one scan at startup, then on the configured interval. Cleanup is
// serialized so a slow scan does not overlap with the next tick or a manual call.
func (s *Server) retentionLoop() {
	defer s.cleanupWG.Done()
	s.Cleanup(time.Now())
	t := time.NewTicker(s.cfg.CleanupInterval)
	defer t.Stop()
	for {
		select {
		case <-s.base.Done():
			return
		case now := <-t.C:
			s.Cleanup(now)
		}
	}
}

// Cleanup removes terminal jobs whose retention window has expired,
// together with their inputs, artifacts and state. It is safe to call
// concurrently and is idempotent; a failed removal is retried on the next scan.
func (s *Server) Cleanup(now time.Time) {
	if s.cfg.Retention <= 0 {
		return
	}
	s.cleanupMu.Lock()
	defer s.cleanupMu.Unlock()
	jobs, err := s.cfg.Jobs.List(context.Background())
	if err != nil {
		log.Printf("retention scan failed: %v", err)
		return
	}
	for _, j := range jobs {
		if !terminal(j.State) || j.Ended.IsZero() || now.Sub(j.Ended) < s.cfg.Retention {
			continue
		}
		dir := filepath.Join(s.cfg.JobsDir, j.Tenant, j.ID)
		if err := os.RemoveAll(dir); err != nil {
			log.Printf("retention removal failed for job %s: %v", j.ID, err)
			continue
		}
		s.releaseStorage(j.ID)
		log.Printf("retention: removed expired job %s", j.ID)
	}
}
