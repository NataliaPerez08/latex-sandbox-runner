package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"latex-sandbox-runner/internal/runner"
)

func postJob(t *testing.T, ts *httptest.Server, token string) string {
	t.Helper()
	body, ctype := multipartBody(t, map[string]string{"main.tex": "x"})
	r := doReq(t, "POST", ts.URL+"/v1/jobs", token, body, ctype, "")
	defer r.Body.Close()
	if r.StatusCode != http.StatusAccepted {
		b, _ := io.ReadAll(r.Body)
		t.Fatalf("submit status=%d body=%s", r.StatusCode, b)
	}
	var v struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v.ID
}

func waitTerminal(t *testing.T, ts *httptest.Server, token, id string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		r := doReq(t, "GET", ts.URL+"/v1/jobs/"+id, token, nil, "", "")
		var v struct {
			State string `json:"state"`
		}
		json.NewDecoder(r.Body).Decode(&v)
		r.Body.Close()
		switch v.State {
		case "succeeded", "failed", "timed_out", "cancelled":
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("job %s did not reach terminal state", id)
}

func TestMetricsAdminAuthorizedAndTenantForbidden(t *testing.T) {
	m := &mockExec{}
	store := &runner.FileJobStore{Root: t.TempDir()}
	srv := NewServer(context.Background(), Config{
		Runner:             &runner.Runner{Executor: m, Jobs: store, Artifacts: &runner.FSArtifactStore{}},
		Jobs:               store,
		Tokens:             map[string]string{"adminTok": "ops", "tokA": "tenant-a"},
		MetricsAdminTokens: map[string]struct{}{"adminTok": {}},
		Image:              "img",
		JobsDir:            t.TempDir(),
		Queue:              4,
		Concurrency:        1,
	})
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)

	// tenant token forbidden
	r := doReq(t, "GET", ts.URL+"/metrics", "tokA", nil, "", "")
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("tenant metrics status=%d body=%s", r.StatusCode, b)
	}
	if strings.Contains(string(b), "tenant-a") || strings.Contains(string(b), "jobs_total") {
		t.Fatalf("tenant must not receive metrics payload: %s", b)
	}

	// admin token authorized, sees global metric name
	r2 := doReq(t, "GET", ts.URL+"/metrics", "adminTok", nil, "", "")
	b2, _ := io.ReadAll(r2.Body)
	r2.Body.Close()
	if r2.StatusCode != http.StatusOK {
		t.Fatalf("admin metrics status=%d body=%s", r2.StatusCode, b2)
	}
	if !strings.Contains(string(b2), "queue_depth") || !strings.Contains(string(b2), "jobs_total") {
		t.Fatalf("admin metrics missing expected names: %s", b2)
	}
}

func TestMetricsNoTenantLeakAndBoundedCardinality(t *testing.T) {
	m := &mockExec{}
	store := &runner.FileJobStore{Root: t.TempDir()}
	srv := NewServer(context.Background(), Config{
		Runner:             &runner.Runner{Executor: m, Jobs: store, Artifacts: &runner.FSArtifactStore{}},
		Jobs:               store,
		Tokens:             map[string]string{"adminTok": "ops", "tokA": "tenant-a", "tokB": "tenant-b"},
		MetricsAdminTokens: map[string]struct{}{"adminTok": {}},
		Image:              "img",
		JobsDir:            t.TempDir(),
		Queue:              16,
		Concurrency:        2,
		Quota:              20,
	})
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)

	for i := 0; i < 3; i++ {
		id := postJob(t, ts, "tokA")
		waitTerminal(t, ts, "tokA", id)
	}
	idB := postJob(t, ts, "tokB")
	waitTerminal(t, ts, "tokB", idB)

	r := doReq(t, "GET", ts.URL+"/metrics", "tokA", nil, "", "")
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("tenant status=%d", r.StatusCode)
	}
	if strings.Contains(string(b), `tenant="tenant-b"`) || strings.Contains(string(b), `tenant="tenant-a"`) {
		t.Fatalf("tenant token got tenant labels: %s", b)
	}

	ra := doReq(t, "GET", ts.URL+"/metrics", "adminTok", nil, "", "")
	ba, _ := io.ReadAll(ra.Body)
	ra.Body.Close()
	if ra.StatusCode != 200 {
		t.Fatalf("admin status=%d body=%s", ra.StatusCode, ba)
	}
	if !strings.Contains(string(ba), `tenant="tenant-a"`) {
		t.Fatalf("admin should see tenant-a metrics: %s", ba)
	}
	if strings.Contains(string(ba), "/v1/jobs/") || strings.Contains(string(ba), "job_id") {
		t.Fatalf("metrics contain unbounded identifiers: %s", ba)
	}
	lines := 0
	for _, ln := range strings.Split(string(ba), "\n") {
		if strings.HasPrefix(ln, "jobs_total{") {
			lines++
		}
	}
	if lines > 20 {
		t.Fatalf("unexpected cardinality: %d lines", lines)
	}
}
