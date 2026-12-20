package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func testConfig(t *testing.T, tenant, project string) *authConfig {
	t.Helper()
	cfg, err := newAuthConfig(map[string]tokenIdentity{
		"0123456789abcdef0123456789abcdef": {Tenant: tenant, Projects: []string{project}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestWithAuthFailClosed(t *testing.T) {
	a := &adapter{}
	cfg := testConfig(t, "aldine", "")
	handler := a.withAuth(cfg, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		{"basic scheme", "Basic 0123456789abcdef0123456789abcdef", http.StatusUnauthorized},
		{"valid", "Bearer 0123456789abcdef0123456789abcdef", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/health", nil)
			if tc.header != "" {
				r.Header.Set("Authorization", tc.header)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("got %d, want %d", w.Code, tc.want)
			}
		})
	}
}

func TestAuthHolderReloadsWhenFileChanges(t *testing.T) {
	dir := t.TempDir()
	dataRoot := filepath.Join(dir, "data")
	if err := os.MkdirAll(dataRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "auth.json")
	tok := "0123456789abcdef0123456789abcdef"
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"tokens":{"` + tok + `":{"tenant":"aldine","projects":[]}}}`)

	h, err := newAuthHolder(path, dataRoot, "worker-token-different-from-inbound")
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.Abs(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	projectKey := filepath.Join(root, "projects", "p1")

	seen := func(r *http.Request) bool {
		id := identityFrom(r)
		if id == nil {
			return false
		}
		_, ok := id.Projects[projectKey]
		return ok
	}
	a := &adapter{}
	handler := a.withAuthHolder(h, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": seen(r)})
	}))
	call := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/health", nil)
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	if w := call(); w.Code != http.StatusOK || bytes.Contains(w.Body.Bytes(), []byte(`"ok":true`)) {
		t.Fatalf("before update: code %d body %s", w.Code, w.Body.String())
	}

	write(`{"tokens":{"` + tok + `":{"tenant":"aldine","projects":["projects/p1"]}}}`)
	if w := call(); w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte(`"ok":true`)) {
		t.Fatalf("after allowlist update: code %d body %s", w.Code, w.Body.String())
	}

	write(`{not json`)
	if w := call(); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("invalid registry must fail closed: got %d", w.Code)
	}

	write(`{"tokens":{"` + tok + `":{"tenant":"aldine","projects":["projects/p1"]}}}`)
	if w := call(); w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte(`"ok":true`)) {
		t.Fatalf("after restoring a valid registry: code %d body %s", w.Code, w.Body.String())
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
	a := &adapter{}
	cfg := testConfig(t, "aldine", "")
	handler := a.withAuth(cfg, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}))
	r := httptest.NewRequest("GET", "/health", nil)
	r.Header.Add("Authorization", "Bearer 0123456789abcdef0123456789abcdef")
	r.Header.Add("Authorization", "Bearer 0123456789abcdef0123456789abcdef")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("duplicate Authorization must be rejected, got %d", w.Code)
	}
}

func TestLoadAuthConfigFailClosed(t *testing.T) {
	root := t.TempDir()
	proj := filepath.Join(root, "proj")
	if err := os.Mkdir(proj, 0o700); err != nil {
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

	if _, err := loadAuthConfig(write(map[string]any{"tokens": map[string]any{}}), root); err == nil {
		t.Fatal("empty token registry must fail closed")
	}
	if _, err := loadAuthConfig(write(map[string]any{"tokens": map[string]any{"short": map[string]any{"tenant": "t"}}}), root); err == nil {
		t.Fatal("short token must be rejected")
	}
	if _, err := loadAuthConfig(write(map[string]any{"tokens": map[string]any{"0123456789abcdef0123456789abcdef": map[string]any{"tenant": "t", "projects": []string{"../escape"}}}}), root); err == nil {
		t.Fatal("project escaping DATA_DIR must be rejected")
	}
	cfg, err := loadAuthConfig(write(map[string]any{"tokens": map[string]any{"0123456789abcdef0123456789abcdef": map[string]any{"tenant": "t", "projects": []string{"proj"}}}}), root)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.resolve("0123456789abcdef0123456789abcdef"); got == nil || got.Tenant != "t" {
		t.Fatalf("valid token not resolved: %+v", got)
	}
	if cfg.resolve("ffffffffffffffffffffffffffffffff") != nil {
		t.Fatal("unknown token must not resolve")
	}
	if !cfg.contains("0123456789abcdef0123456789abcdef") {
		t.Fatal("configured token must be detected for worker-token separation")
	}
	if cfg.contains("ffffffffffffffffffffffffffffffff") {
		t.Fatal("unknown token must not be detected")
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
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":"unauthorized"}`))
	}))
	defer srv.Close()
	a := &adapter{apiURL: srv.URL, token: "token"}
	if _, err := a.wait(context.Background(), "job-1"); err == nil {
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
