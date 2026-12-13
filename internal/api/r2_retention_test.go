package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"latex-sandbox-runner/internal/runner"
)

func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("condition not met within timeout")
}

func submitRaw(t *testing.T, ts *httptest.Server, token string) (int, string) {
	t.Helper()
	body, ctype := multipartBody(t, map[string]string{"main.tex": "x"})
	r := doReq(t, "POST", ts.URL+"/v1/jobs", token, body, ctype, "")
	defer r.Body.Close()
	var v struct {
		ID    string `json:"id"`
		Error string `json:"error"`
	}
	b, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(b, &v)
	return r.StatusCode, v.ID
}

func TestRetentionAutomaticCleanupFreesBudget(t *testing.T) {
	m := &mockExec{}
	root := t.TempDir()
	store := &runner.FileJobStore{Root: root}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := NewServer(ctx, Config{
		Runner:          &runner.Runner{Executor: m, Jobs: store, Artifacts: &runner.FSArtifactStore{}},
		Jobs:            store,
		Tokens:          map[string]string{"tok": "tenant-a"},
		Image:           "img",
		JobsDir:         root,
		Queue:           8,
		Concurrency:     1,
		Quota:           10,
		Retention:       50 * time.Millisecond,
		CleanupInterval: 20 * time.Millisecond,
		StorageBudget:   2 * jobReserve,
	})
	ts := httptest.NewServer(srv)
	defer ts.Close()

	code1, id1 := submitRaw(t, ts, "tok")
	code2, id2 := submitRaw(t, ts, "tok")
	if code1 != 202 || code2 != 202 {
		t.Fatalf("expected 2 accepted: %d %d", code1, code2)
	}
	waitTerminal(t, ts, "tok", id1)
	waitTerminal(t, ts, "tok", id2)
	code3, _ := submitRaw(t, ts, "tok")
	if code3 != 507 {
		t.Fatalf("expected budget rejection before retention: %d", code3)
	}

	// No manual Cleanup() call: automatic loop must expire and free budget.
	waitFor(t, 5*time.Second, func() bool {
		_, err1 := os.Stat(filepath.Join(root, "tenant-a", id1))
		_, err2 := os.Stat(filepath.Join(root, "tenant-a", id2))
		return os.IsNotExist(err1) && os.IsNotExist(err2)
	})

	code4, id4 := submitRaw(t, ts, "tok")
	if code4 != 202 {
		t.Fatalf("expected budget freed after automatic retention: %d", code4)
	}
	waitTerminal(t, ts, "tok", id4)
	cancel()
	srv.WaitCleanup()
}

func TestRetentionDoesNotDeleteActiveJobs(t *testing.T) {
	m := &mockExec{block: true}
	root := t.TempDir()
	store := &runner.FileJobStore{Root: root}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := NewServer(ctx, Config{
		Runner:          &runner.Runner{Executor: m, Jobs: store, Artifacts: &runner.FSArtifactStore{}},
		Jobs:            store,
		Tokens:          map[string]string{"tok": "tenant-a"},
		Image:           "img",
		JobsDir:         root,
		Queue:           8,
		Concurrency:     1,
		Quota:           10,
		Retention:       10 * time.Millisecond,
		CleanupInterval: 10 * time.Millisecond,
		StorageBudget:   100 << 20,
	})
	ts := httptest.NewServer(srv)
	defer ts.Close()

	code, id := submitRaw(t, ts, "tok")
	if code != 202 {
		t.Fatalf("submit status=%d", code)
	}
	// wait until running
	waitFor(t, 3*time.Second, func() bool {
		r := doReq(t, "GET", ts.URL+"/v1/jobs/"+id, "tok", nil, "", "")
		var v struct {
			State string `json:"state"`
		}
		json.NewDecoder(r.Body).Decode(&v)
		r.Body.Close()
		return v.State == "running"
	})
	// give cleanup several chances
	time.Sleep(100 * time.Millisecond)
	r := doReq(t, "GET", ts.URL+"/v1/jobs/"+id, "tok", nil, "", "")
	var v struct {
		State string `json:"state"`
	}
	json.NewDecoder(r.Body).Decode(&v)
	r.Body.Close()
	if v.State != "running" {
		t.Fatalf("active job removed/changed: %s", v.State)
	}
	if _, err := os.Stat(filepath.Join(root, "tenant-a", id)); err != nil {
		t.Fatalf("active job dir removed: %v", err)
	}
	// unblock
	doReq(t, "DELETE", ts.URL+"/v1/jobs/"+id, "tok", nil, "", "").Body.Close()
	waitTerminal(t, ts, "tok", id)
	cancel()
	srv.WaitCleanup()
}
