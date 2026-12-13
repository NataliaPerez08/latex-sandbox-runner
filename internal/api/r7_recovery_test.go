package api

import (
	"context"
	"testing"
	"time"

	"latex-sandbox-runner/internal/runner"
)

func TestRecoverMarksInterruptedJobsFailedAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	store := &runner.FileJobStore{Root: dir}
	j, err := runner.NewJob("in", "out", "img")
	if err != nil {
		t.Fatal(err)
	}
	j.Tenant = "default"
	j.State = runner.StateRunning
	j.Started = time.Now().Add(-time.Minute)
	if err := store.Save(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	s := NewServer(context.Background(), Config{
		Runner:        &runner.Runner{Executor: &mockExec{}, Jobs: store, Artifacts: &runner.FSArtifactStore{}},
		Jobs:          store,
		JobsDir:       dir,
		Queue:         1,
		Concurrency:   1,
		StorageBudget: 100 << 20,
	})
	if err := s.Recover(); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(context.Background(), j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != runner.StateFailed || got.Error == "" || got.Ended.IsZero() {
		t.Fatalf("job not reconciled: state=%s err=%q ended=%v", got.State, got.Error, got.Ended)
	}
	firstEnded := got.Ended
	// idempotent
	if err := s.Recover(); err != nil {
		t.Fatal(err)
	}
	got2, _ := store.Get(context.Background(), j.ID)
	if got2.State != runner.StateFailed || !got2.Ended.Equal(firstEnded) {
		t.Fatalf("recover not idempotent: state=%s ended=%v first=%v", got2.State, got2.Ended, firstEnded)
	}
}
