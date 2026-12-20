// Inbound authentication for the Aldine adapter.
//
// Design rules (Security Hotfix v0.1 preparation):
//   - fail closed: no token file / no tokens => the process does not start;
//   - every route is authenticated (including health/readiness);
//   - credentials are compared as fixed-size SHA-256 digests in constant time,
//     following the pattern already used by internal/api.Server;
//   - secrets are never logged and never accepted from argv or query strings.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type tokenIdentity struct {
	Tenant        string   `json:"tenant"`
	Projects      []string `json:"projects"`
	MaxActiveJobs int      `json:"maxActiveJobs,omitempty"`
}

type requestIdentity struct {
	Tenant        string
	Projects      map[string]struct{}
	MaxActiveJobs int
}

type authConfig struct {
	Tokens  map[string]tokenIdentity `json:"tokens"`
	digests map[[sha256.Size]byte]*requestIdentity
}

// loadAuthConfig reads and validates the inbound token registry. An empty or
// unreadable registry is an error: startup must fail closed.
func loadAuthConfig(path, dataRoot string) (*authConfig, error) {
	if path == "" {
		return nil, errors.New("inbound auth file is required (fail-closed)")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read auth file: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var cfg authConfig
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parse auth file: %w", err)
	}
	if len(cfg.Tokens) == 0 {
		return nil, errors.New("auth file contains no tokens (fail-closed)")
	}
	root, err := filepath.Abs(dataRoot)
	if err != nil {
		return nil, err
	}
	for token, id := range cfg.Tokens {
		if len(token) < 32 {
			return nil, fmt.Errorf("token for tenant %q is shorter than 32 bytes", id.Tenant)
		}
		if id.Tenant == "" {
			return nil, errors.New("token without tenant")
		}
		allowed := make([]string, 0, len(id.Projects))
		for _, p := range id.Projects {
			canon, err := canonicalUnder(root, p)
			if err != nil {
				return nil, fmt.Errorf("tenant %q project %q: %w", id.Tenant, p, err)
			}
			allowed = append(allowed, canon)
		}
		id.Projects = allowed
		cfg.Tokens[token] = id
	}
	return newAuthConfig(cfg.Tokens)
}

// newAuthConfig builds the fixed-size digest table used by the middleware.
func newAuthConfig(tokens map[string]tokenIdentity) (*authConfig, error) {
	cfg := &authConfig{Tokens: tokens, digests: map[[sha256.Size]byte]*requestIdentity{}}
	if len(tokens) == 0 {
		return nil, errors.New("no tokens configured")
	}
	for token, id := range tokens {
		ps := make(map[string]struct{}, len(id.Projects))
		for _, p := range id.Projects {
			ps[p] = struct{}{}
		}
		cfg.digests[sha256.Sum256([]byte(token))] = &requestIdentity{Tenant: id.Tenant, Projects: ps, MaxActiveJobs: id.MaxActiveJobs}
	}
	return cfg, nil
}

// resolve compares digests for every configured token so that a mismatch does
// not short-circuit on the first entry.
func (c *authConfig) resolve(token string) *requestIdentity {
	sum := sha256.Sum256([]byte(token))
	var found *requestIdentity
	for digest, id := range c.digests {
		if subtle.ConstantTimeCompare(digest[:], sum[:]) == 1 {
			found = id
		}
	}
	return found
}

// contains reports whether a raw token is present in the registry. It is used
// at startup to reject reuse of the Worker credential as an inbound token.
func (c *authConfig) contains(token string) bool {
	return c.resolve(token) != nil
}

type identityKey struct{}

func identityFrom(r *http.Request) *requestIdentity {
	id, _ := r.Context().Value(identityKey{}).(*requestIdentity)
	return id
}

// authHolder serves the inbound registry and reloads it whenever the file's
// size or modification time changes, so allowlist updates apply without a
// restart. A registry that fails validation is refused (fail closed) until the
// file is corrected; the previous allowlist is never kept in its place.
type authHolder struct {
	path        string
	dataRoot    string
	workerToken string

	mu     sync.Mutex
	loaded bool
	stamp  fileStamp
	cfg    *authConfig
	err    error
}

type fileStamp struct {
	size int64
	mod  time.Time
}

func newAuthHolder(path, dataRoot, workerToken string) (*authHolder, error) {
	h := &authHolder{path: path, dataRoot: dataRoot, workerToken: workerToken}
	if _, err := h.current(); err != nil {
		return nil, err
	}
	return h, nil
}

func (h *authHolder) current() (*authConfig, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	st, err := os.Stat(h.path)
	if err != nil {
		return nil, fmt.Errorf("stat auth file: %w", err)
	}
	stamp := fileStamp{size: st.Size(), mod: st.ModTime()}
	if !h.loaded || stamp != h.stamp {
		h.loaded = true
		h.stamp = stamp
		h.cfg, h.err = h.load()
		if h.err != nil {
			log.Printf("inbound auth registry rejected: %v", h.err)
		} else {
			log.Printf("inbound auth registry loaded")
		}
	}
	return h.cfg, h.err
}

func (h *authHolder) load() (*authConfig, error) {
	cfg, err := loadAuthConfig(h.path, h.dataRoot)
	if err != nil {
		return nil, err
	}
	if cfg.contains(h.workerToken) {
		return nil, errors.New("inbound and worker tokens must differ")
	}
	return cfg, nil
}

func (a *adapter) withAuth(cfg *authConfig, next http.Handler) http.Handler {
	return a.withAuthSource(func() (*authConfig, error) { return cfg, nil }, next)
}

func (a *adapter) withAuthHolder(h *authHolder, next http.Handler) http.Handler {
	return a.withAuthSource(h.current, next)
}

func (a *adapter) withAuthSource(source func() (*authConfig, error), next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg, err := source()
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "inbound auth registry unavailable"})
			return
		}
		// Exactly one Authorization value is accepted. Duplicate headers are
		// rejected instead of letting intermediaries pick one.
		values := r.Header.Values("Authorization")
		if len(values) != 1 {
			unauthorized(w)
			return
		}
		got, ok := strings.CutPrefix(values[0], "Bearer ")
		if !ok || got == "" {
			unauthorized(w)
			return
		}
		id := cfg.resolve(got)
		if id == nil {
			unauthorized(w)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), identityKey{}, id)))
	})
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
}

// credentialPath resolves a flag value from systemd LoadCredential as a
// fallback. Explicit flags still take precedence for non-systemd deployments.
func credentialPath(flagValue, name string) string {
	if flagValue != "" {
		return flagValue
	}
	if dir := os.Getenv("CREDENTIALS_DIRECTORY"); dir != "" {
		return filepath.Join(dir, name)
	}
	return ""
}
