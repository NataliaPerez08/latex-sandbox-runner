package api

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"latex-sandbox-runner/internal/runner"
)

func TestStorageBudgetRejectsAndReleasesOnRetention(t *testing.T) {
	m := &mockExec{block: true}
	ts, s := newTestServer(t, m, func(c *Config) {
		c.Quota = 10
		c.Concurrency = 2
		c.Queue = 8
		c.StorageBudget = 2 * jobReserve
		c.Retention = time.Hour
	})
	code1, id1 := submit(t, ts, map[string]string{"main.tex": "x"})
	code2, id2 := submit(t, ts, map[string]string{"main.tex": "x"})
	if code1 != 202 || code2 != 202 {
		t.Fatal("first two jobs must fit the budget:", code1, code2)
	}
	if code3, _ := submit(t, ts, map[string]string{"main.tex": "x"}); code3 != 507 {
		t.Fatal("third job exceeds budget, want 507:", code3)
	}
	for _, id := range []string{id1, id2} {
		doReq(t, "DELETE", ts.URL+"/v1/jobs/"+id, "test", nil, "", "").Body.Close()
		waitState(t, ts, "test", id, "cancelled")
	}
	if code, _ := submit(t, ts, map[string]string{"main.tex": "x"}); code != 507 {
		t.Fatal("reservation released before retention removed the data:", code)
	}
	s.Cleanup(time.Now().Add(3 * time.Hour))
	code4, id4 := submit(t, ts, map[string]string{"main.tex": "x"})
	if code4 != 202 {
		t.Fatal("budget not released after retention:", code4)
	}
	doReq(t, "DELETE", ts.URL+"/v1/jobs/"+id4, "test", nil, "", "").Body.Close()
	waitState(t, ts, "test", id4, "cancelled")
}

func TestStorageRecountOnStart(t *testing.T) {
	dir := t.TempDir()
	store := &runner.FileJobStore{Root: dir}
	j, err := runner.NewJob("in", "out", "img")
	if err != nil {
		t.Fatal(err)
	}
	j.Tenant = "default"
	j.State = runner.StateSucceeded
	j.Ended = time.Now()
	if err := store.Save(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	art := filepath.Join(dir, "default", j.ID, "artifacts")
	if err := os.MkdirAll(art, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(art, "output.pdf"), make([]byte, 10<<20), 0600); err != nil {
		t.Fatal(err)
	}
	s := NewServer(context.Background(), Config{
		Runner: &runner.Runner{Executor: &mockExec{}, Jobs: store, Artifacts: &runner.FSArtifactStore{}},
		Jobs:   store, Tokens: map[string]string{"test": "default"}, JobsDir: dir,
		Queue: 1, Concurrency: 1, StorageBudget: 100 << 20,
	})
	if s.storage.committed < 10<<20 || s.storage.committed > 11<<20 {
		t.Fatal("restart did not charge existing job size:", s.storage.committed)
	}
	if !s.reserveStorage("a") {
		t.Fatal("first new job should fit")
	}
	if s.reserveStorage("b") {
		t.Fatal("second new job should exceed budget after recount")
	}
}
