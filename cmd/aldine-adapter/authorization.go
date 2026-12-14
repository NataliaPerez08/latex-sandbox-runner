// Per-project authorization for the Aldine adapter.
//
// projectDir remains part of Aldine's compiler contract, but it is no longer
// trusted on its own: it is confined to DATA_DIR, resolved through symlinks,
// and must belong to the authenticated caller's allowlist. Job bookkeeping is
// keyed by the canonical path so that equivalent spellings cannot address
// another project's running job.
package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

var errProjectForbidden = errors.New("project not allowed for caller")

// canonicalUnder resolves p inside root and rejects any path (including a
// symlink target) that escapes root. Missing leaf paths are kept lexical so
// that an allowlist can be loaded before a project is first created.
func canonicalUnder(root, p string) (string, error) {
	if p == "" || strings.Contains(p, "\x00") {
		return "", errors.New("invalid project path")
	}
	abs := p
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(root, filepath.FromSlash(p))
	}
	abs = filepath.Clean(abs)
	if abs != root && !strings.HasPrefix(abs, root+string(os.PathSeparator)) {
		return "", errors.New("project path escapes DATA_DIR")
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = filepath.Clean(resolved)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("resolve project path: %w", err)
	}
	if abs != root && !strings.HasPrefix(abs, root+string(os.PathSeparator)) {
		return "", errors.New("project path escapes DATA_DIR")
	}
	return abs, nil
}

// authorizedProject combines path confinement with caller authorization.
// Symlinks are resolved before the allowlist check, so a caller cannot reach a
// non-authorized directory through an alias inside its own project.
func (a *adapter) authorizedProject(r *http.Request, projectDir string) (string, error) {
	abs, err := a.projectRoot(projectDir)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("project directory not available: %w", err)
	}
	resolved = filepath.Clean(resolved)
	root, err := filepath.Abs(a.data)
	if err != nil {
		return "", err
	}
	if resolved != root && !strings.HasPrefix(resolved, root+string(os.PathSeparator)) {
		return "", errProjectForbidden
	}
	id := identityFrom(r)
	if id == nil {
		return "", errProjectForbidden
	}
	if _, ok := id.Projects[resolved]; !ok {
		return "", errProjectForbidden
	}
	return resolved, nil
}

// forbidden deliberately uses 404 so that an authorized caller cannot
// enumerate project names belonging to other tenants.
func forbidden(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "project not found"})
}

func (a *adapter) setJob(project, jobID string) {
	a.mu.Lock()
	a.jobs[project] = jobID
	a.mu.Unlock()
}

func (a *adapter) delJob(project, jobID string) {
	a.mu.Lock()
	if a.jobs[project] == jobID {
		delete(a.jobs, project)
	}
	a.mu.Unlock()
}

func (a *adapter) getJob(project string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.jobs[project]
}
