package api

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"latex-sandbox-runner/internal/runner"
)

type mockExec struct {
	mu    sync.Mutex
	calls int
	// block makes Execute wait for ctx cancellation (running job).
	block bool
}

func (m *mockExec) Execute(ctx context.Context, job *runner.Job, inputDir string) ([]byte, error) {
	m.mu.Lock()
	m.calls++
	block := m.block
	m.mu.Unlock()
	if block {
		<-ctx.Done()
		return nil, fmt.Errorf("%w: %w", runner.ErrJobInterrupted, ctx.Err())
	}
	return tarWith(map[string]string{"compile.log": "log", "output.pdf": "%PDF-1.5\n"}), nil
}

func (m *mockExec) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

func tarWith(files map[string]string) []byte {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for n, c := range files {
		if err := w.WriteHeader(&tar.Header{Name: n, Mode: 0600, Size: int64(len(c)), Typeflag: tar.TypeReg}); err != nil {
			panic(err)
		}
		w.Write([]byte(c))
	}
	w.Close()
	return b.Bytes()
}

func newTestServer(t *testing.T, exec runner.Executor, mut func(*Config)) (*httptest.Server, *Server) {
	t.Helper()
	dir := t.TempDir()
	store := &runner.FileJobStore{Root: dir}
	r := &runner.Runner{Executor: exec, Jobs: store, Artifacts: &runner.FSArtifactStore{}}
	cfg := Config{
		Runner: r, Jobs: store, Tokens: map[string]string{"test": "default"}, Image: "img", JobsDir: dir,
		Queue: 8, Concurrency: 2, RatePerMin: 60,
	}
	if mut != nil {
		mut(&cfg)
	}
	s := NewServer(context.Background(), cfg)
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	return ts, s
}

func multipartBody(t *testing.T, files map[string]string) (*bytes.Buffer, string) {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for n, c := range files {
		fw, err := w.CreateFormFile("files", n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write([]byte(c)); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()
	return &b, w.FormDataContentType()
}

func doReq(t *testing.T, method, url, token string, body *bytes.Buffer, ctype, idem string) *http.Response {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		rdr = body
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if idem != "" {
		req.Header.Set("Idempotency-Key", idem)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func submit(t *testing.T, ts *httptest.Server, files map[string]string) (int, string) {
	t.Helper()
	body, ctype := multipartBody(t, files)
	resp := doReq(t, "POST", ts.URL+"/v1/jobs", "test", body, ctype, "")
	defer resp.Body.Close()
	var v struct {
		ID string `json:"id"`
	}
	json.NewDecoder(resp.Body).Decode(&v)
	return resp.StatusCode, v.ID
}

func waitState(t *testing.T, ts *httptest.Server, token, id, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	last := "?"
	for time.Now().Before(deadline) {
		resp := doReq(t, "GET", ts.URL+"/v1/jobs/"+id, token, nil, "", "")
		var v jobView
		json.NewDecoder(resp.Body).Decode(&v)
		resp.Body.Close()
		last = v.State
		if v.State == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("job %s never reached state %s (last: %s)", id, want, last)
}

func getState(t *testing.T, ts *httptest.Server, id string) jobView {
	t.Helper()
	resp := doReq(t, "GET", ts.URL+"/v1/jobs/"+id, "test", nil, "", "")
	defer resp.Body.Close()
	var v jobView
	json.NewDecoder(resp.Body).Decode(&v)
	return v
}

func TestSubmitLifecycle(t *testing.T) {
	ts, _ := newTestServer(t, &mockExec{}, nil)
	code, id := submit(t, ts, map[string]string{"main.tex": "\\documentclass{article}"})
	if code != http.StatusAccepted {
		t.Fatal("want 202, got", code)
	}
	waitState(t, ts, "test", id, "succeeded")
	// Artifact download.
	resp := doReq(t, "GET", ts.URL+"/v1/jobs/"+id+"/artifacts/output.pdf", "test", nil, "", "")
	defer resp.Body.Close()
	var b bytes.Buffer
	io.Copy(&b, resp.Body)
	if resp.StatusCode != 200 || !bytes.HasPrefix(b.Bytes(), []byte("%PDF-")) {
		t.Fatal("artifact not served:", resp.StatusCode)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("nosniff missing")
	}
	// Unknown artifact and job are 404.
	if r := doReq(t, "GET", ts.URL+"/v1/jobs/"+id+"/artifacts/evil.exe", "test", nil, "", ""); r.StatusCode != 404 {
		t.Fatal("invalid artifact name accepted")
	}
	if r := doReq(t, "GET", ts.URL+"/v1/jobs/deadbeef/none", "test", nil, "", ""); r.StatusCode != 404 {
		t.Fatal("invalid job id accepted")
	}
}

func TestAuth(t *testing.T) {
	ts, _ := newTestServer(t, &mockExec{}, nil)
	if r := doReq(t, "GET", ts.URL+"/v1/jobs/abc", "", nil, "", ""); r.StatusCode != 401 {
		t.Fatal("missing token accepted")
	}
	if r := doReq(t, "GET", ts.URL+"/v1/jobs/abc", "wrong", nil, "", ""); r.StatusCode != 401 {
		t.Fatal("wrong token accepted")
	}
	if r := doReq(t, "GET", ts.URL+"/healthz", "", nil, "", ""); r.StatusCode != 200 {
		t.Fatal("healthz requires token")
	}
}

func TestIdempotency(t *testing.T) {
	m := &mockExec{}
	ts, _ := newTestServer(t, m, nil)
	body, ctype := multipartBody(t, map[string]string{"main.tex": "x"})
	r1 := doReq(t, "POST", ts.URL+"/v1/jobs", "test", body, ctype, "key-1")
	var v1 struct {
		ID string `json:"id"`
	}
	json.NewDecoder(r1.Body).Decode(&v1)
	r1.Body.Close()
	body2, ctype2 := multipartBody(t, map[string]string{"main.tex": "x"})
	r2 := doReq(t, "POST", ts.URL+"/v1/jobs", "test", body2, ctype2, "key-1")
	var v2 struct {
		ID string `json:"id"`
	}
	json.NewDecoder(r2.Body).Decode(&v2)
	r2.Body.Close()
	if r2.StatusCode != 200 || v1.ID != v2.ID {
		t.Fatalf("idempotent replay failed: %d %s %s", r2.StatusCode, v1.ID, v2.ID)
	}
	waitState(t, ts, "test", v1.ID, "succeeded")
	if m.count() != 1 {
		t.Fatal("idempotent key re-executed:", m.count())
	}
}

func TestCancelRunning(t *testing.T) {
	m := &mockExec{block: true}
	ts, _ := newTestServer(t, m, nil)
	code, id := submit(t, ts, map[string]string{"main.tex": "x"})
	if code != 202 {
		t.Fatal(code)
	}
	waitState(t, ts, "test", id, "running")
	resp := doReq(t, "DELETE", ts.URL+"/v1/jobs/"+id, "test", nil, "", "")
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal("cancel failed:", resp.StatusCode)
	}
	waitState(t, ts, "test", id, "cancelled")
	if m.count() != 1 {
		t.Fatal("executor calls:", m.count())
	}
	// Cancelling a finished job is a conflict.
	resp = doReq(t, "DELETE", ts.URL+"/v1/jobs/"+id, "test", nil, "", "")
	resp.Body.Close()
	if resp.StatusCode != 409 {
		t.Fatal("want 409 on finished job, got", resp.StatusCode)
	}
}

func TestCancelQueued(t *testing.T) {
	m := &mockExec{block: true}
	ts, _ := newTestServer(t, m, func(c *Config) { c.Concurrency = 1; c.Queue = 8 })
	_, first := submit(t, ts, map[string]string{"main.tex": "x"})
	waitState(t, ts, "test", first, "running")
	_, second := submit(t, ts, map[string]string{"main.tex": "x"})
	if getState(t, ts, second).State != "queued" {
		t.Fatal("second job not queued")
	}
	resp := doReq(t, "DELETE", ts.URL+"/v1/jobs/"+second, "test", nil, "", "")
	resp.Body.Close()
	if getState(t, ts, second).State != "cancelled" {
		t.Fatal("queued job not cancelled")
	}
	// Cleanup: cancel the blocked job so the worker exits.
	doReq(t, "DELETE", ts.URL+"/v1/jobs/"+first, "test", nil, "", "").Body.Close()
	waitState(t, ts, "test", first, "cancelled")
}

func TestQueueFull(t *testing.T) {
	m := &mockExec{block: true}
	ts, _ := newTestServer(t, m, func(c *Config) { c.Concurrency = 1; c.Queue = 1 })
	_, first := submit(t, ts, map[string]string{"main.tex": "x"}) // running
	waitState(t, ts, "test", first, "running")
	_, second := submit(t, ts, map[string]string{"main.tex": "x"}) // queued
	body, ctype := multipartBody(t, map[string]string{"main.tex": "x"})
	if r := doReq(t, "POST", ts.URL+"/v1/jobs", "test", body, ctype, ""); r.StatusCode != 503 {
		t.Fatal("queue overflow accepted:", r.StatusCode)
	}
	// Drain both jobs so TempDir cleanup does not race the workers.
	for _, id := range []string{first, second} {
		doReq(t, "DELETE", ts.URL+"/v1/jobs/"+id, "test", nil, "", "").Body.Close()
	}
	waitState(t, ts, "test", first, "cancelled")
	waitState(t, ts, "test", second, "cancelled")
}

func TestRateLimit(t *testing.T) {
	ts, _ := newTestServer(t, &mockExec{}, func(c *Config) { c.RatePerMin = 1 })
	code, id := submit(t, ts, map[string]string{"main.tex": "x"})
	if code != 202 {
		t.Fatal("first submit rejected:", code)
	}
	if code, _ := submit(t, ts, map[string]string{"main.tex": "x"}); code != 429 {
		t.Fatal("rate limit not enforced:", code)
	}
	waitState(t, ts, "test", id, "succeeded")
}

func TestUploadValidation(t *testing.T) {
	var jobsDir string
	ts, _ := newTestServer(t, &mockExec{}, func(c *Config) { jobsDir = c.JobsDir })
	if code, _ := submit(t, ts, map[string]string{"other.tex": "x"}); code != 400 {
		t.Fatal("missing main.tex accepted:", code)
	}
	// Raw filenames now survive the multipart reader (subdirectory support),
	// so cleanName sees the traversal and must reject it outright.
	if code, _ := submit(t, ts, map[string]string{"../evil.tex": "x", "main.tex": "x"}); code != 400 {
		t.Fatal("traversal submit accepted:", code)
	}
	// Subdirectory structure must be preserved into the job input dir.
	code, id := submit(t, ts, map[string]string{"paper/paper.tex": "x", "main.tex": "x"})
	if code != 202 {
		t.Fatal("subdir submit rejected:", code)
	}
	waitState(t, ts, "test", id, "succeeded")
	if _, err := os.Stat(filepath.Join(jobsDir, "default", id, "input", "paper", "paper.tex")); err != nil {
		t.Fatal("subdirectory not preserved:", err)
	}
	// cleanName is the second layer and must still reject raw traversal.
	if _, err := cleanName("../evil.tex"); err == nil {
		t.Fatal("cleanName accepted traversal")
	}
	// A .git path must still be rejected, flat or nested.
	if code, _ := submit(t, ts, map[string]string{".git": "x", "main.tex": "x"}); code != 400 {
		t.Fatal(".git accepted:", code)
	}
	if code, _ := submit(t, ts, map[string]string{"sub/.git/config": "x", "main.tex": "x"}); code != 400 {
		t.Fatal(".git path accepted:", code)
	}
	if _, err := cleanName(".git/config"); err == nil {
		t.Fatal("cleanName accepted .git path")
	}
}

func TestRecovery(t *testing.T) {
	dir := t.TempDir()
	store := &runner.FileJobStore{Root: dir}
	j, _ := runner.NewJob("in", "out", "img")
	j.Tenant = "default"
	j.State = runner.StateRunning
	if err := store.Save(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	r := &runner.Runner{Executor: &mockExec{}, Jobs: store, Artifacts: &runner.FSArtifactStore{}}
	s := NewServer(context.Background(), Config{
		Runner: r, Jobs: store, Tokens: map[string]string{"test": "default"}, Image: "img", JobsDir: dir,
		Queue: 1, Concurrency: 1,
	})
	if err := s.Recover(); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(context.Background(), j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != runner.StateFailed || !strings.Contains(got.Error, "restart") {
		t.Fatal("job not recovered:", got.State, got.Error)
	}
}

func TestInputDirIsolated(t *testing.T) {
	// The uploaded project must reach the executor as a staged copy,
	// checked while the job is running (the staged dir is removed after).
	exec := runner.ExecutorFunc(func(ctx context.Context, job *runner.Job, inputDir string) ([]byte, error) {
		if _, err := os.Stat(filepath.Join(inputDir, "main.tex")); err != nil {
			t.Error("main.tex not staged:", err)
		}
		if strings.Contains(inputDir, filepath.Join("jobs", job.ID)) {
			t.Error("executor received the original upload dir:", inputDir)
		}
		return tarWith(map[string]string{"compile.log": "log", "output.pdf": "%PDF-1.5\n"}), nil
	})
	ts, _ := newTestServer(t, exec, nil)
	_, id := submit(t, ts, map[string]string{"main.tex": "x"})
	waitState(t, ts, "test", id, "succeeded")
}

func TestTenantIsolation(t *testing.T) {
	m := &mockExec{}
	ts, _ := newTestServer(t, m, func(c *Config) {
		c.Tokens = map[string]string{"tokA": "tenant-a", "tokB": "tenant-b"}
	})
	// tenant-a submits a job.
	body, ctype := multipartBody(t, map[string]string{"main.tex": "x"})
	r := doReq(t, "POST", ts.URL+"/v1/jobs", "tokA", body, ctype, "")
	var v struct {
		ID string `json:"id"`
	}
	json.NewDecoder(r.Body).Decode(&v)
	r.Body.Close()
	waitState(t, ts, "tokA", v.ID, "succeeded")
	// tenant-b must not see, cancel or download tenant-a's job.
	if r := doReq(t, "GET", ts.URL+"/v1/jobs/"+v.ID, "tokB", nil, "", ""); r.StatusCode != 404 {
		t.Fatal("cross-tenant GET accepted:", r.StatusCode)
	}
	if r := doReq(t, "DELETE", ts.URL+"/v1/jobs/"+v.ID, "tokB", nil, "", ""); r.StatusCode != 404 {
		t.Fatal("cross-tenant DELETE accepted:", r.StatusCode)
	}
	if r := doReq(t, "GET", ts.URL+"/v1/jobs/"+v.ID+"/artifacts/output.pdf", "tokB", nil, "", ""); r.StatusCode != 404 {
		t.Fatal("cross-tenant artifact accepted:", r.StatusCode)
	}
	// The owner still can.
	if r := doReq(t, "GET", ts.URL+"/v1/jobs/"+v.ID, "tokA", nil, "", ""); r.StatusCode != 200 {
		t.Fatal("owner GET rejected:", r.StatusCode)
	}
	// tenant-b can submit its own job.
	bodyB, ctypeB := multipartBody(t, map[string]string{"main.tex": "x"})
	rB := doReq(t, "POST", ts.URL+"/v1/jobs", "tokB", bodyB, ctypeB, "")
	var vB struct {
		ID string `json:"id"`
	}
	json.NewDecoder(rB.Body).Decode(&vB)
	rB.Body.Close()
	if rB.StatusCode != 202 {
		t.Fatal("tenant-b submit rejected:", rB.StatusCode)
	}
	waitState(t, ts, "tokB", vB.ID, "succeeded")
}

func TestTenantQuota(t *testing.T) {
	m := &mockExec{block: true}
	ts, _ := newTestServer(t, m, func(c *Config) {
		c.Tokens = map[string]string{"tokA": "tenant-a", "tokB": "tenant-b"}
		c.Quota = 1
		c.Concurrency = 2
	})
	// tenant-a fills its quota with one running job.
	body, ctype := multipartBody(t, map[string]string{"main.tex": "x"})
	r := doReq(t, "POST", ts.URL+"/v1/jobs", "tokA", body, ctype, "")
	var first struct {
		ID string `json:"id"`
	}
	json.NewDecoder(r.Body).Decode(&first)
	r.Body.Close()
	waitState(t, ts, "tokA", first.ID, "running")
	// A second submit by tenant-a exceeds the quota.
	body2, ctype2 := multipartBody(t, map[string]string{"main.tex": "x"})
	if r := doReq(t, "POST", ts.URL+"/v1/jobs", "tokA", body2, ctype2, ""); r.StatusCode != 429 {
		t.Fatal("tenant quota not enforced:", r.StatusCode)
	}
	// The quota is per tenant: tenant-b is unaffected.
	body3, ctype3 := multipartBody(t, map[string]string{"main.tex": "x"})
	r3 := doReq(t, "POST", ts.URL+"/v1/jobs", "tokB", body3, ctype3, "")
	var second struct {
		ID string `json:"id"`
	}
	json.NewDecoder(r3.Body).Decode(&second)
	r3.Body.Close()
	if r3.StatusCode != 202 {
		t.Fatal("other tenant rejected by quota:", r3.StatusCode)
	}
	// Drain both jobs.
	doReq(t, "DELETE", ts.URL+"/v1/jobs/"+first.ID, "tokA", nil, "", "").Body.Close()
	doReq(t, "DELETE", ts.URL+"/v1/jobs/"+second.ID, "tokB", nil, "", "").Body.Close()
	waitState(t, ts, "tokA", first.ID, "cancelled")
	waitState(t, ts, "tokB", second.ID, "cancelled")
}

func TestTenantQuotaBurst(t *testing.T) {
	m := &mockExec{block: true}
	ts, _ := newTestServer(t, m, func(c *Config) {
		c.Tokens = map[string]string{"tokA": "tenant-a"}
		c.Quota = 1
		c.Concurrency = 2
	})
	// A burst of concurrent submissions must not slip past the quota:
	// exactly one 202, the rest 429 (the disk-based count raced before).
	bodies := make([]struct {
		body  *bytes.Buffer
		ctype string
	}, 5)
	for i := range bodies {
		bodies[i].body, bodies[i].ctype = multipartBody(t, map[string]string{"main.tex": "x"})
	}
	var wg sync.WaitGroup
	codes := make([]int, 5)
	ids := make([]string, 5)
	for i := range codes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r := doReq(t, "POST", ts.URL+"/v1/jobs", "tokA", bodies[i].body, bodies[i].ctype, "")
			codes[i] = r.StatusCode
			if r.StatusCode == http.StatusAccepted {
				var v struct {
					ID string `json:"id"`
				}
				json.NewDecoder(r.Body).Decode(&v)
				ids[i] = v.ID
			}
			r.Body.Close()
		}(i)
	}
	wg.Wait()
	accepted, rejected := 0, 0
	for _, c := range codes {
		switch c {
		case http.StatusAccepted:
			accepted++
		case http.StatusTooManyRequests:
			rejected++
		default:
			t.Fatal("unexpected status:", c)
		}
	}
	if accepted != 1 || rejected != 4 {
		t.Fatalf("quota burst: accepted=%d rejected=%d", accepted, rejected)
	}
	// Drain the accepted job so the test server shuts down cleanly.
	for _, id := range ids {
		if id != "" {
			doReq(t, "DELETE", ts.URL+"/v1/jobs/"+id, "tokA", nil, "", "").Body.Close()
			waitState(t, ts, "tokA", id, "cancelled")
		}
	}
}

func TestQuotaAfterRestart(t *testing.T) {
	dir := t.TempDir()
	store := &runner.FileJobStore{Root: dir}
	r := &runner.Runner{Executor: &mockExec{block: true}, Jobs: store, Artifacts: &runner.FSArtifactStore{}}
	cfg := Config{
		Runner: r, Jobs: store, Tokens: map[string]string{"test": "default"}, Image: "img", JobsDir: dir,
		Queue: 2, Concurrency: 1, Quota: 1,
	}
	// First process: one running job fills the quota.
	ts1 := httptest.NewServer(NewServer(context.Background(), cfg))
	code, id := submit(t, ts1, map[string]string{"main.tex": "x"})
	if code != 202 {
		t.Fatal(code)
	}
	waitState(t, ts1, "test", id, "running")
	if code, _ := submit(t, ts1, map[string]string{"main.tex": "x"}); code != 429 {
		t.Fatal("quota not enforced before restart:", code)
	}
	// Restart: a new process over the same jobs dir recovers the job
	// and must not leak quota slots from the previous run.
	ts1.Close()
	s2 := NewServer(context.Background(), cfg)
	ts2 := httptest.NewServer(s2)
	defer ts2.Close()
	if err := s2.Recover(); err != nil {
		t.Fatal(err)
	}
	if got := getState(t, ts2, id); got.State != "failed" {
		t.Fatal("interrupted job not recovered:", got.State)
	}
	code, id2 := submit(t, ts2, map[string]string{"main.tex": "x"})
	if code != 202 {
		t.Fatal("quota leaked across restart:", code)
	}
	waitState(t, ts2, "test", id2, "running")
	if code, _ := submit(t, ts2, map[string]string{"main.tex": "x"}); code != 429 {
		t.Fatal("quota not re-enforced after restart:", code)
	}
}

func TestMetrics(t *testing.T) {
	ts, _ := newTestServer(t, &mockExec{}, func(c *Config) {
		c.MetricsAdminTokens = map[string]struct{}{"test": {}}
	})
	_, id := submit(t, ts, map[string]string{"main.tex": "x"})
	waitState(t, ts, "test", id, "succeeded")
	if r := doReq(t, "GET", ts.URL+"/metrics", "", nil, "", ""); r.StatusCode != 401 {
		t.Fatal("metrics without token accepted:", r.StatusCode)
	}
	r := doReq(t, "GET", ts.URL+"/metrics", "test", nil, "", "")
	defer r.Body.Close()
	var b bytes.Buffer
	io.Copy(&b, r.Body)
	if !strings.Contains(b.String(), `jobs_total{tenant="default",state="succeeded"} 1`) {
		t.Fatal("metrics missing succeeded counter:", b.String())
	}
	if !strings.Contains(b.String(), "queue_depth") {
		t.Fatal("metrics missing queue_depth")
	}
}

func TestRetentionCleanup(t *testing.T) {
	dir := t.TempDir()
	store := &runner.FileJobStore{Root: dir}
	j, _ := runner.NewJob("in", "out", "img")
	j.Tenant = "tenant-a"
	j.State = runner.StateSucceeded
	j.Ended = time.Now().Add(-2 * time.Hour)
	if err := store.Save(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	fresh, _ := runner.NewJob("in", "out", "img")
	fresh.Tenant = "tenant-a"
	fresh.State = runner.StateSucceeded
	fresh.Ended = time.Now()
	if err := store.Save(context.Background(), fresh); err != nil {
		t.Fatal(err)
	}
	r := &runner.Runner{Executor: &mockExec{}, Jobs: store, Artifacts: &runner.FSArtifactStore{}}
	s := NewServer(context.Background(), Config{
		Runner: r, Jobs: store, Tokens: map[string]string{"test": "default"}, Image: "img", JobsDir: dir,
		Queue: 1, Concurrency: 1, Retention: time.Hour,
	})
	s.Cleanup(time.Now())
	if _, err := store.Get(context.Background(), j.ID); err == nil {
		t.Fatal("expired job not removed")
	}
	if _, err := store.Get(context.Background(), fresh.ID); err != nil {
		t.Fatal("fresh job removed by retention")
	}
}

func TestIdempotencyPerTenant(t *testing.T) {
	m := &mockExec{}
	ts, _ := newTestServer(t, m, func(c *Config) {
		c.Tokens = map[string]string{"tokA": "tenant-a", "tokB": "tenant-b"}
	})
	body, ctype := multipartBody(t, map[string]string{"main.tex": "x"})
	r1 := doReq(t, "POST", ts.URL+"/v1/jobs", "tokA", body, ctype, "shared-key")
	var v1 struct {
		ID string `json:"id"`
	}
	json.NewDecoder(r1.Body).Decode(&v1)
	r1.Body.Close()
	body2, ctype2 := multipartBody(t, map[string]string{"main.tex": "x"})
	r2 := doReq(t, "POST", ts.URL+"/v1/jobs", "tokB", body2, ctype2, "shared-key")
	var v2 struct {
		ID string `json:"id"`
	}
	json.NewDecoder(r2.Body).Decode(&v2)
	r2.Body.Close()
	if r2.StatusCode != 202 || v1.ID == v2.ID {
		t.Fatalf("idempotency key leaked across tenants: %d %s %s", r2.StatusCode, v1.ID, v2.ID)
	}
	waitState(t, ts, "tokA", v1.ID, "succeeded")
	waitState(t, ts, "tokB", v2.ID, "succeeded")
	if m.count() != 2 {
		t.Fatal("expected two executions:", m.count())
	}
}

func TestRootFileField(t *testing.T) {
	var jobsDir string
	ts, _ := newTestServer(t, &mockExec{}, func(c *Config) { jobsDir = c.JobsDir })
	// A project whose root lives in a subdirectory, no top-level main.tex.
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	if err := w.WriteField("rootFile", "paper/paper.tex"); err != nil {
		t.Fatal(err)
	}
	for n, c := range map[string]string{"paper/paper.tex": "x", "shared/macros.tex": "y"} {
		fw, err := w.CreateFormFile("files", n)
		if err != nil {
			t.Fatal(err)
		}
		fw.Write([]byte(c))
	}
	w.Close()
	r := doReq(t, "POST", ts.URL+"/v1/jobs", "test", &b, w.FormDataContentType(), "")
	var v struct {
		ID string `json:"id"`
	}
	json.NewDecoder(r.Body).Decode(&v)
	r.Body.Close()
	if r.StatusCode != 202 {
		t.Fatal("rootFile submit rejected:", r.StatusCode)
	}
	waitState(t, ts, "test", v.ID, "succeeded")
	if _, err := os.Stat(filepath.Join(jobsDir, "default", v.ID, "input", "paper", "paper.tex")); err != nil {
		t.Fatal("root file not staged:", err)
	}
	// Invalid root files must be rejected before any compile.
	for _, root := range []string{"../evil.tex", "/abs.tex", "-flag.tex", "missing.tex"} {
		var b bytes.Buffer
		w := multipart.NewWriter(&b)
		w.WriteField("rootFile", root)
		fw, _ := w.CreateFormFile("files", "main.tex")
		fw.Write([]byte("x"))
		w.Close()
		if r := doReq(t, "POST", ts.URL+"/v1/jobs", "test", &b, w.FormDataContentType(), ""); r.StatusCode != 400 {
			t.Fatalf("rootFile %q accepted: %d", root, r.StatusCode)
		} else {
			r.Body.Close()
		}
	}
}
