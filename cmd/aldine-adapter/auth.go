// Inbound authentication for the Aldine adapter (SBXR-07 / F-03).
//
// Only two credential classes are accepted:
//   - short-lived signed capabilities (X-Texentia-Capability), bound to a
//     session-derived tenant, project_id and action;
//   - a narrow service token (Bearer) for read-only probes and template
//     preview compiles only.
//
// No global legacy compile token exists. Fail closed on missing/invalid
// registries, and compare credentials as fixed-size SHA-256 digests in
// constant time. Secrets are never logged or accepted from argv/query strings.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type requestIdentity struct {
	Tenant        string
	Projects      map[string]struct{}
	MaxActiveJobs int
	// CompileToken is the Runner credential of the tenant (F-01). Empty means
	// the service identity, which falls back to the Worker token.
	CompileToken string
}

// runnerToken selects the Runner credential for a request: the tenant token
// when the request carries a tenant identity, the Worker token otherwise.
func runnerToken(id *requestIdentity, fallback string) string {
	if id != nil && id.CompileToken != "" {
		return id.CompileToken
	}
	return fallback
}

type tenantIdentity struct {
	CompileToken  string   `json:"compileToken"`
	Projects      []string `json:"projects"`
	ProjectDirs   []string `json:"projectDirs"`
	MaxActiveJobs int      `json:"maxActiveJobs"`
}

type authConfig struct {
	Tenants        map[string]tenantIdentity `json:"tenants"`
	CapabilityKeys map[string]string         `json:"capability_keys"`
	ServiceToken   string                    `json:"service_token"`
	serviceDigest  [sha256.Size]byte
	dataRoot       string
	tenants        map[string]*requestIdentity
	projectByID    map[string]string // project_id -> canonical path under DATA_DIR
	capabilities   *capabilityVerifier
}

// sha256Sum returns a fixed-size digest for constant-time comparison.
func sha256Sum(s string) [sha256.Size]byte { return sha256.Sum256([]byte(s)) }

func equalDigest(a, b string) bool {
	da, db := sha256Sum(a), sha256Sum(b)
	return subtle.ConstantTimeCompare(da[:], db[:]) == 1
}

// isServiceToken compares digests in constant time for the narrow service
// credential (never authorized for user projects).
func (c *authConfig) isServiceToken(token string) bool {
	if len(c.ServiceToken) < 32 {
		return false
	}
	got := sha256Sum(token)
	return subtle.ConstantTimeCompare(c.serviceDigest[:], got[:]) == 1
}

// usesWorkerToken reports whether any published credential reuses the Worker
// Runner token (startup and reload must reject that).
func (c *authConfig) usesWorkerToken(worker string) bool {
	if worker == "" || c.isServiceToken(worker) {
		return true
	}
	for _, id := range c.Tenants {
		if equalDigest(id.CompileToken, worker) {
			return true
		}
	}
	return false
}

// withCapabilities validates the tenant registry and builds the capability verifier.
func (c *authConfig) withCapabilities(replay *nonceCache) error {
	if c.ServiceToken != "" && (len(c.ServiceToken) < 32 || c.usesWorkerToken(c.ServiceToken)) {
		return errors.New("invalid or reused service_token")
	}
	c.serviceDigest = sha256Sum(c.ServiceToken)
	c.tenants = map[string]*requestIdentity{}
	c.projectByID = map[string]string{}
	if len(c.CapabilityKeys) == 0 {
		return errors.New("capability_keys required (fail-closed)")
	}
	v, err := newCapabilityVerifier(c.CapabilityKeys, replay)
	if err != nil {
		return err
	}
	c.capabilities = v
	for tenantID, id := range c.Tenants {
		if !capabilityIDPattern.MatchString(tenantID) || len(id.CompileToken) < 32 {
			return fmt.Errorf("invalid tenant entry %q", tenantID)
		}
		allowed := map[string]struct{}{}
		for _, dir := range id.ProjectDirs {
			canon, err := canonicalUnder(c.dataRoot, dir)
			if err != nil {
				return fmt.Errorf("tenant %q projectDir %q: %w", tenantID, dir, err)
			}
			allowed[canon] = struct{}{}
		}
		for _, pid := range id.Projects {
			if !capabilityIDPattern.MatchString(pid) {
				return fmt.Errorf("tenant %q invalid project id %q", tenantID, pid)
			}
			dir, ok := c.projectByID[pid]
			if ok && dir != filepath.Join(c.dataRoot, filepath.FromSlash("projects"), pid) {
				return fmt.Errorf("project %q mapped to multiple tenants", pid)
			}
			canon, err := canonicalUnder(c.dataRoot, filepath.ToSlash(filepath.Join("projects", pid)))
			if err != nil {
				return fmt.Errorf("tenant %q project %q: %w", tenantID, pid, err)
			}
			if _, ok := allowed[canon]; !ok {
				return fmt.Errorf("tenant %q project %q absent from projectDirs", tenantID, pid)
			}
			c.projectByID[pid] = canon
		}
		c.tenants[tenantID] = &requestIdentity{
			Tenant:        tenantID,
			Projects:      allowed,
			MaxActiveJobs: id.MaxActiveJobs,
			CompileToken:  id.CompileToken,
		}
	}
	return nil
}

// loadAuthConfig reads and validates the inbound capability registry.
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
	if len(cfg.Tenants) == 0 || len(cfg.CapabilityKeys) == 0 {
		return nil, errors.New("auth file requires tenants and capability_keys (fail-closed)")
	}
	root, err := filepath.Abs(dataRoot)
	if err != nil {
		return nil, err
	}
	cfg.dataRoot = root
	return &cfg, nil
}

type identityKey struct{}

func identityFrom(r *http.Request) *requestIdentity {
	id, _ := r.Context().Value(identityKey{}).(*requestIdentity)
	return id
}

// authHolder serves the inbound registry and reloads it whenever the file's
// size or modification time changes, so allowlist updates apply without a
// restart. A registry that fails validation is refused (fail closed).
type authHolder struct {
	path        string
	dataRoot    string
	workerToken string
	replay      *nonceCache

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
	h := &authHolder{
		path: path, dataRoot: dataRoot, workerToken: workerToken,
		replay: &nonceCache{entries: map[string]int64{}},
	}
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
	if cfg.usesWorkerToken(h.workerToken) {
		return nil, errors.New("inbound credentials must differ from the Worker token")
	}
	if err := cfg.withCapabilities(h.replay); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (a *adapter) withAuth(cfg *authConfig, next http.Handler) http.Handler {
	return a.withAuthSource(func() (*authConfig, error) { return cfg, nil }, next)
}

func (a *adapter) withAuthHolder(h *authHolder, next http.Handler) http.Handler {
	return a.withAuthSource(h.current, next)
}

// serviceIdentity restricts the service credential to read-only probes and
// template preview compiles (DATA_DIR/template-previews/*), never user projects.
func serviceIdentity(w http.ResponseWriter, r *http.Request, dataRoot string) *requestIdentity {
	if r.Method == http.MethodGet {
		switch r.URL.Path {
		case "/health", "/healthz", "/readyz", "/catalog":
			return &requestIdentity{Tenant: "service"}
		}
		unauthorized(w)
		return nil
	}
	if r.Method == http.MethodPost && r.URL.Path == "/compile" {
		var body struct {
			ProjectDir string `json:"projectDir"`
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<16))
		if err != nil || json.Unmarshal(raw, &body) != nil {
			unauthorized(w)
			return nil
		}
		// Restore the body for the downstream handler.
		r.Body = io.NopCloser(bytes.NewReader(raw))
		canon, err := canonicalUnder(dataRoot, body.ProjectDir)
		previewRoot := filepath.Join(dataRoot, "template-previews") + string(os.PathSeparator)
		if err != nil || !strings.HasPrefix(canon, previewRoot) {
			unauthorized(w)
			return nil
		}
		return &requestIdentity{Tenant: "service", Projects: map[string]struct{}{canon: {}}}
	}
	unauthorized(w)
	return nil
}

func (a *adapter) withAuthSource(source func() (*authConfig, error), next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg, err := source()
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "inbound auth registry unavailable"})
			return
		}
		// Narrow service credential: read-only probes + template previews only.
		authValues := r.Header.Values("Authorization")
		if len(authValues) > 1 {
			unauthorized(w)
			return
		}
		if len(authValues) == 1 {
			got, ok := strings.CutPrefix(authValues[0], "Bearer ")
			if !ok || got == "" {
				unauthorized(w)
				return
			}
			if cfg.isServiceToken(got) {
				if id := serviceIdentity(w, r, cfg.dataRoot); id != nil {
					next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), identityKey{}, id)))
				}
				return
			}
			unauthorized(w)
			return
		}
		// Signed capability binds the request to a single tenant and project_id.
		caps := r.Header.Values("X-Texentia-Capability")
		if len(caps) != 1 || cfg.capabilities == nil {
			unauthorized(w)
			return
		}
		claims, err := cfg.capabilities.verify(caps[0], expectedAction(r))
		if err != nil {
			unauthorized(w)
			return
		}
		tenant, okTenant := cfg.tenants[claims.TenantID]
		canon, okProject := cfg.projectByID[claims.ProjectID]
		if !okTenant || !okProject {
			unauthorized(w)
			return
		}
		narrowed := &requestIdentity{
			Tenant:        tenant.Tenant,
			Projects:      map[string]struct{}{canon: {}},
			MaxActiveJobs: tenant.MaxActiveJobs,
			CompileToken:  tenant.CompileToken,
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), identityKey{}, narrowed)))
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
