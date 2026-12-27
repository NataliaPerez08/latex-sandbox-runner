package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
)

// deadline bounds one execution, past the runtime's own 300s timeout. The
// full TeX Live image can spend ~2 min unpacking layers on the dev VM, so the
// old 120s/135s pair timed out valid compiles. Cleanup has its own 15s budget
// (see PodmanExecutor.Execute), so worst-case wall time exceeds this value.
const deadline = 315 * time.Second

// Executor runs one prepared job and returns the raw artifact archive.
// A non-nil error wrapping ErrCompileFailed may still carry a valid archive.
type Executor interface {
	Execute(ctx context.Context, job *Job, inputDir string) (archive []byte, err error)
}

// ExecutorFunc adapts a function to Executor.
type ExecutorFunc func(ctx context.Context, job *Job, inputDir string) ([]byte, error)

func (f ExecutorFunc) Execute(ctx context.Context, job *Job, inputDir string) ([]byte, error) {
	return f(ctx, job, inputDir)
}

// JobStore records job state transitions.
type JobStore interface {
	Save(ctx context.Context, job *Job) error
	Get(ctx context.Context, id string) (*Job, error)
}

// ArtifactStore validates an archive and persists the allowed artifacts to
// the job output directory. It returns the stored files.
type ArtifactStore interface {
	Store(ctx context.Context, job *Job, archive []byte) (files map[string][]byte, err error)
}

// Runner orchestrates preparation, execution and artifact storage.
type Runner struct {
	Executor  Executor
	Jobs      JobStore
	Artifacts ArtifactStore
	// WorkDir holds staging directories; empty means the system temp dir.
	WorkDir string
}

// Run stages a bounded copy of the input, executes it and stores artifacts.
// On ErrCompileFailed the artifacts are still stored for diagnosis.
func (r *Runner) Run(ctx context.Context, job *Job) error {
	job.State = StatePreparing
	_ = r.Jobs.Save(ctx, job)
	staged, err := os.MkdirTemp(r.WorkDir, "latex-job-")
	if err != nil {
		return failPrepare(ctx, r.Jobs, job, err)
	}
	defer os.RemoveAll(staged)
	if !outside(job.Input, staged) {
		return failPrepare(ctx, r.Jobs, job, errors.New("temporary directory must be outside input"))
	}
	if err := snapshot(job.Input, staged, job.RootFile); err != nil {
		return failPrepare(ctx, r.Jobs, job, err)
	}
	job.State = StateRunning
	job.Started = time.Now()
	defer func() { job.Ended = time.Now() }()
	_ = r.Jobs.Save(ctx, job)
	execCtx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	archive, execErr := r.Executor.Execute(execCtx, job, staged)
	if execErr != nil && !errors.Is(execErr, ErrCompileFailed) {
		if errors.Is(execErr, context.DeadlineExceeded) {
			job.State = StateTimedOut
		} else {
			job.State = StateFailed
		}
		_ = r.Jobs.Save(ctx, job)
		return execErr
	}
	files, storeErr := r.Artifacts.Store(ctx, job, archive)
	if storeErr != nil {
		job.State = StateFailed
		_ = r.Jobs.Save(ctx, job)
		return fmt.Errorf("%w: %w (runtime: %v)", ErrNoValidArchive, storeErr, execErr)
	}
	if execErr == nil {
		if b, ok := files["output.pdf"]; !ok || !bytes.HasPrefix(b, []byte("%PDF-")) {
			job.State = StateFailed
			_ = r.Jobs.Save(ctx, job)
			return ErrMissingPDF
		}
		job.State = StateSucceeded
		_ = r.Jobs.Save(ctx, job)
		return nil
	}
	job.State = StateFailed
	_ = r.Jobs.Save(ctx, job)
	return execErr
}

// failPrepare makes staging failures (ENOSPC on WorkDir, bad input) terminal
// and timestamped. Otherwise a job whose snapshot cannot be written would stay
// in "preparing" forever and never be reclaimed by retention.
func failPrepare(ctx context.Context, store JobStore, job *Job, err error) error {
	job.State = StateFailed
	job.Ended = time.Now()
	_ = store.Save(ctx, job)
	return err
}

// MemoryJobStore is an in-memory JobStore for single-process use.
type MemoryJobStore struct {
	mu   sync.Mutex
	jobs map[string]*Job
}

func (s *MemoryJobStore) Save(ctx context.Context, job *Job) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.jobs == nil {
		s.jobs = map[string]*Job{}
	}
	s.jobs[job.ID] = job
	return nil
}

func (s *MemoryJobStore) Get(ctx context.Context, id string) (*Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.jobs[id]
	if !ok {
		return nil, fmt.Errorf("job not found: %s", id)
	}
	return j, nil
}
