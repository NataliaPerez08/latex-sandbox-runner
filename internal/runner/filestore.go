package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// FileJobStore persists each job as <Root>/<tenant>/<id>/job.json.
type FileJobStore struct {
	Root string

	mu sync.Mutex
}

func (s *FileJobStore) Save(ctx context.Context, job *Job) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.save(job)
}

func (s *FileJobStore) save(job *Job) error {
	dir := filepath.Join(s.Root, job.Tenant, job.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	b, err := json.Marshal(job)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "job.json"), b, 0600)
}

// Get locates a job by ID across tenants; IDs are unguessable random hex.
func (s *FileJobStore) Get(ctx context.Context, id string) (*Job, error) {
	if !ValidID(id) {
		return nil, fmt.Errorf("job not found: %s", id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	matches, _ := filepath.Glob(filepath.Join(s.Root, "*", id))
	for _, dir := range matches {
		if j, err := s.read(dir); err == nil {
			return j, nil
		}
	}
	return nil, fmt.Errorf("job not found: %s", id)
}

func (s *FileJobStore) read(dir string) (*Job, error) {
	b, err := os.ReadFile(filepath.Join(dir, "job.json"))
	if err != nil {
		return nil, err
	}
	var j Job
	if err := json.Unmarshal(b, &j); err != nil {
		return nil, err
	}
	return &j, nil
}

// List returns all persisted jobs; unreadable entries are skipped.
func (s *FileJobStore) List(ctx context.Context) ([]*Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tenants, err := os.ReadDir(s.Root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var jobs []*Job
	for _, t := range tenants {
		if !t.IsDir() {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(s.Root, t.Name()))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || !ValidID(e.Name()) {
				continue
			}
			if j, err := s.read(filepath.Join(s.Root, t.Name(), e.Name())); err == nil {
				jobs = append(jobs, j)
			}
		}
	}
	return jobs, nil
}

// ValidID reports whether id is a job ID assigned by NewJob (32 hex chars).
func ValidID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}
