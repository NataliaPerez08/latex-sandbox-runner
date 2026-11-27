// Package api exposes a local, versioned HTTP API for compile jobs.
// Every bearer token maps to one tenant; jobs are authorized per
// operation and stored under the tenant's directory. Artifacts are
// untrusted content and are never rendered inline.
package api

import (
	"context"
	"crypto/subtle"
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
		mu     sync.Mutex
		minute int64
		count  int
	}
	metrics struct {
		mu     sync.Mutex
		counts map[string]map[string]int // tenant -> state -> count
	}
	inflightMu sync.Mutex
	inflight   map[string]int // tenant -> accepted-but-not-terminal jobs
}

func NewServer(base context.Context, cfg Config) *Server {
	if cfg.Queue < 1 {
		cfg.Queue = 1
	}
	if cfg.Concurrency < 1 {
		cfg.Concurrency = 1
	}
	s := &Server{cfg: cfg, base: base, queue: make(chan string, cfg.Queue)}
	s.metrics.counts = map[string]map[string]int{}
	s.inflight = map[string]int{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/jobs", s.handleSubmit)
	mux.HandleFunc("GET /v1/jobs/{id}", s.handleGet)
	mux.HandleFunc("DELETE /v1/jobs/{id}", s.handleDelete)
	mux.HandleFunc("GET /v1/jobs/{id}/artifacts/{name}", s.handleArtifact)
	mux.HandleFunc("GET /metrics", s.handleMetrics)
	mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux = mux
	for i := 0; i < cfg.Concurrency; i++ {
		go s.worker()
	}
	if cfg.Retention > 0 {
		go s.retentionLoop()
	}
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/v1/") || r.URL.Path == "/metrics" {
		tenant, ok := s.authorized(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "missing or invalid bearer token")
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

// authorized resolves the bearer token to a tenant. All tokens are compared
// so timing does not reveal which one matched.
func (s *Server) authorized(r *http.Request) (string, bool) {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || got == "" {
		return "", false
	}
	var tenant string
	found := false
	for tok, t := range s.cfg.Tokens {
		if subtle.ConstantTimeCompare([]byte(got), []byte(tok)) == 1 {
			tenant, found = t, true
		}
	}
	return tenant, found
}

// allowSubmit is a fixed-window global rate limit on submissions.
func (s *Server) allowSubmit() bool {
	if s.cfg.RatePerMin <= 0 {
		return true
	}
	s.window.mu.Lock()
	defer s.window.mu.Unlock()
	now := time.Now().Unix() / 60
	if now != s.window.minute {
		s.window.minute, s.window.count = now, 0
	}
	if s.window.count >= s.cfg.RatePerMin {
		return false
	}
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
	if !s.allowSubmit() {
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
	accepted = true
	s.queue <- job.ID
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
func (s *Server) Recover() error {
	jobs, err := s.cfg.Jobs.List(context.Background())
	if err != nil {
		return err
	}
	for _, j := range jobs {
		if !terminal(j.State) {
			j.State = runner.StateFailed
			j.Error = "interrupted by server restart"
			if err := s.cfg.Jobs.Save(context.Background(), j); err != nil {
				return err
			}
			log.Printf("recovered job %s: failed (interrupted by restart)", j.ID)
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

// retentionLoop periodically deletes finished jobs older than Retention.
func (s *Server) retentionLoop() {
	t := time.NewTicker(5 * time.Minute)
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
// together with their inputs, artifacts and state.
func (s *Server) Cleanup(now time.Time) {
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
			log.Printf("retention removal failed for %s: %v", j.ID, err)
			continue
		}
		log.Printf("retention: removed job %s (tenant %s)", j.ID, j.Tenant)
	}
}
