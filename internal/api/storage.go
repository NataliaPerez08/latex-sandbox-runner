package api

import (
	"context"
	"io/fs"
	"log"
	"path/filepath"
	"sync"
)

// jobReserve is what one accepted job may occupy: its input and output limits.
const jobReserve = maxUploadTotal + 32<<20

// storageAccount tracks bytes committed to job directories. Each job holds
// a reservation until its directory is removed by retention.
type storageAccount struct {
	mu        sync.Mutex
	budget    int64
	committed int64
	reserved  map[string]int64
}

func (a *storageAccount) init(budget int64) {
	a.budget = budget
	a.reserved = map[string]int64{}
}

func (s *Server) reserveStorage(id string) bool {
	a := &s.storage
	if a.budget <= 0 {
		return true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.committed+jobReserve > a.budget {
		return false
	}
	a.committed += jobReserve
	a.reserved[id] = jobReserve
	return true
}

func (s *Server) releaseStorage(id string) {
	a := &s.storage
	a.mu.Lock()
	defer a.mu.Unlock()
	a.committed -= a.reserved[id]
	delete(a.reserved, id)
}

// recountStorage charges jobs already on disk at their real size, so a
// restart neither forgets usage nor double-counts it.
func (s *Server) recountStorage() {
	jobs, err := s.cfg.Jobs.List(context.Background())
	if err != nil {
		log.Printf("storage recount failed: %v", err)
		return
	}
	a := &s.storage
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, j := range jobs {
		size := dirSize(filepath.Join(s.cfg.JobsDir, j.Tenant, j.ID))
		a.reserved[j.ID] = size
		a.committed += size
	}
}

func dirSize(dir string) int64 {
	var total int64
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type().IsRegular() {
			if info, e := d.Info(); e == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}
