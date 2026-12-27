package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func testCapabilityConfig(t *testing.T, root string) (*authConfig, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &authConfig{
		Tenants: map[string]tenantIdentity{
			"t1": {CompileToken: "tenant-token-0123456789abcdef0123456789", Projects: []string{"p1"}, ProjectDirs: []string{"projects/p1"}, MaxActiveJobs: 1},
		},
		CapabilityKeys: map[string]string{"key-1": base64.StdEncoding.EncodeToString(pub)},
		ServiceToken:   "service-token-0123456789abcdef0123456789",
		dataRoot:       root,
	}
	if err := cfg.withCapabilities(nil); err != nil {
		t.Fatal(err)
	}
	return cfg, priv
}

func TestWithAuthFailClosed(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "projects", "p1"), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg, _ := testCapabilityConfig(t, root)
	a := &adapter{}
	handler := a.withAuth(cfg, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}))
	for _, tc := range []struct {
		name   string
		header string
		want   int
	}{
		{"missing", "", http.StatusUnauthorized},
		{"empty bearer", "Bearer ", http.StatusUnauthorized},
		{"wrong token", "Bearer ffffffffffffffffffffffffffffffff", http.StatusUnauthorized},
		{"legacy global token rejected", "Bearer " + cfg.Tenants["t1"].CompileToken, http.StatusUnauthorized},
		{"basic scheme", "Basic service-token-0123456789abcdef0123456789", http.StatusUnauthorized},
		{"valid service token", "Bearer " + cfg.ServiceToken, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/health", nil)
			if tc.header != "" {
				r.Header.Set("Authorization", tc.header)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("got %d, want %d: %s", w.Code, tc.want, w.Body.String())
			}
		})
	}
}

func TestAuthHolderReloadsWhenFileChanges(t *testing.T) {
	dir := t.TempDir()
	dataRoot := filepath.Join(dir, "data")
	if err := os.MkdirAll(filepath.Join(dataRoot, "projects", "p1"), 0o700); err != nil {
		t.Fatal(err)
	}
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "auth.json")
	service := "service-token-0123456789abcdef0123456789"
	write := func(projects, dirs []string) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{
			"capability_keys": map[string]string{"key-1": base64.StdEncoding.EncodeToString(pub)},
			"service_token":   service,
			"tenants": map[string]any{"t1": map[string]any{
				"compileToken": "tenant-token-0123456789abcdef0123456789",
				"projects":     projects,
				"projectDirs":  dirs,
			}},
		})
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write([]string{}, []string{})
	h, err := newAuthHolder(path, dataRoot, "worker-token-different-from-inbound")
	if err != nil {
		t.Fatal(err)
	}
	a := &adapter{}
	handler := a.withAuthHolder(h, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": identityFrom(r) != nil, "tenant": identityFrom(r).Tenant})
	}))
	call := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/health", nil)
		r.Header.Set("Authorization", "Bearer "+service)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	hasProject := func() bool {
		cfg, err := h.current()
		if err != nil {
			return false
		}
		_, ok := cfg.projectByID["p1"]
		return ok
	}
	if w := call(); w.Code != http.StatusOK || hasProject() {
		t.Fatalf("before update: code %d hasProject=%v", w.Code, hasProject())
	}
	write([]string{"p1"}, []string{"projects/p1"})
	if w := call(); w.Code != http.StatusOK || !hasProject() {
		t.Fatalf("after allowlist update: code %d hasProject=%v", w.Code, hasProject())
	}
	if err := os.WriteFile(path, []byte(`{not json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if w := call(); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("invalid registry must fail closed: got %d", w.Code)
	}
	write([]string{"p1"}, []string{"projects/p1"})
	if w := call(); w.Code != http.StatusOK || !hasProject() {
		t.Fatalf("after restoring a valid registry: code %d hasProject=%v", w.Code, hasProject())
	}
}

func TestCompileSlotEnforcesTenantQuota(t *testing.T) {
	a := &adapter{}
	id := &requestIdentity{Tenant: "t1", MaxActiveJobs: 1}
	release, ok := a.acquireCompileSlot(id)
	if !ok {
		t.Fatal("first slot must be granted")
	}
	if _, ok := a.acquireCompileSlot(id); ok {
		t.Fatal("second slot must be refused")
	}
	if _, ok := a.acquireCompileSlot(&requestIdentity{Tenant: "t2", MaxActiveJobs: 1}); !ok {
		t.Fatal("a different tenant must have its own slot")
	}
	release()
	if _, ok := a.acquireCompileSlot(id); !ok {
		t.Fatal("slot must be reusable after release")
	}
	if _, ok := a.acquireCompileSlot(&requestIdentity{Tenant: "unlimited"}); !ok {
		t.Fatal("zero limit means unlimited")
	}
}

func TestWithAuthRejectsDuplicateAuthorization(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "projects", "p1"), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg, _ := testCapabilityConfig(t, root)
	handler := (&adapter{}).withAuth(cfg, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}))
	r := httptest.NewRequest("GET", "/health", nil)
	r.Header.Add("Authorization", "Bearer "+cfg.ServiceToken)
	r.Header.Add("Authorization", "Bearer "+cfg.ServiceToken)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("duplicate Authorization must be rejected, got %d", w.Code)
	}
}

func TestLoadAuthConfigFailClosed(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "proj"), 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(v any) string {
		t.Helper()
		p := filepath.Join(t.TempDir(), "auth.json")
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if _, err := loadAuthConfig(write(map[string]any{"tenants": map[string]any{}}), root); err == nil {
		t.Fatal("empty tenant registry must fail closed")
	}
	if _, err := loadAuthConfig(write(map[string]any{"tokens": map[string]any{"0123456789abcdef0123456789abcdef": map[string]any{"tenant": "t"}}}), root); err == nil {
		t.Fatal("legacy global token registry must be rejected")
	}
	cfg, err := loadAuthConfig(write(map[string]any{
		"capability_keys": map[string]string{"key-1": "AAAA"},
		"tenants": map[string]any{"t": map[string]any{
			"compileToken": "0123456789abcdef0123456789abcdef", "projects": []string{"proj"}, "projectDirs": []string{"proj"},
		}},
	}), root)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.withCapabilities(nil); err == nil {
		t.Fatal("invalid capability_keys / compileToken / projectDirs must be rejected")
	}
}

func TestAuthorizedProjectRejectsAliasesAndOtherProjects(t *testing.T) {
	root := t.TempDir()
	projA := filepath.Join(root, "projA")
	projB := filepath.Join(root, "projB")
	for _, d := range []string{projA, projB} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(projB, filepath.Join(projA, "alias-to-B")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	a := &adapter{data: root, jobs: map[string]string{}}
	id := &requestIdentity{Tenant: "t", Projects: map[string]struct{}{projA: {}}}
	withID := func(projectDir string) *http.Request {
		r := httptest.NewRequest("POST", "/compile", nil)
		return r.WithContext(context.WithValue(r.Context(), identityKey{}, id))
	}

	got, err := a.authorizedProject(withID("projA"), "projA")
	if err != nil || got != projA {
		t.Fatalf("allowed project: got %q, err %v", got, err)
	}
	for _, p := range []string{"projB", "projA/alias-to-B", "projA/../projB"} {
		if _, err := a.authorizedProject(withID(p), p); err == nil {
			t.Fatalf("project %q must be rejected", p)
		}
	}
	if _, err := a.authorizedProject(httptest.NewRequest("POST", "/compile", nil), "projA"); !errors.Is(err, errProjectForbidden) {
		t.Fatalf("missing identity must be forbidden, got %v", err)
	}
	w := httptest.NewRecorder()
	forbidden(w)
	if w.Code != http.StatusNotFound {
		t.Fatalf("forbidden helper must return 404, got %d", w.Code)
	}
}

func TestJobBookkeepingUsesCanonicalPath(t *testing.T) {
	root := t.TempDir()
	proj := filepath.Join(root, "proj")
	if err := os.Mkdir(proj, 0o700); err != nil {
		t.Fatal(err)
	}
	a := &adapter{data: root, jobs: map[string]string{}}
	a.setJob(proj, "job-1")
	if got := a.getJob(proj); got != "job-1" {
		t.Fatalf("got %q", got)
	}
	a.delJob(proj, "job-2")
	if got := a.getJob(proj); got != "job-1" {
		t.Fatalf("mismatched job ID must not delete another job, got %q", got)
	}
	a.delJob(proj, "job-1")
	if got := a.getJob(proj); got != "" {
		t.Fatalf("job not removed: %q", got)
	}
}

func TestWaitFailsClosedOnWorkerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
	}))
	defer srv.Close()
	a := &adapter{apiURL: srv.URL, token: "token"}
	if _, err := a.wait(context.Background(), "worker-token", "job-1"); err == nil {
		t.Fatal("non-200 worker poll must fail instead of looping")
	}
}

func TestCredentialPathFallback(t *testing.T) {
	t.Setenv("CREDENTIALS_DIRECTORY", t.TempDir())
	if got := credentialPath("", "adapter-auth.json"); got == "" {
		t.Fatal("expected credentials directory fallback")
	}
	if got := credentialPath("/explicit/path", "adapter-auth.json"); got != "/explicit/path" {
		t.Fatalf("explicit path must win: %q", got)
	}
}
