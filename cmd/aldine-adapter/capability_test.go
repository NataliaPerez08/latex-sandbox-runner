package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func signCapability(t *testing.T, priv ed25519.PrivateKey, keyID, tenant, project, actor, action string, nbf, exp int64) string {
	t.Helper()
	c := capabilityClaims{
		V: 1, TenantID: tenant, ProjectID: project, Actor: actor, Action: action,
		Nbf: nbf, Exp: exp, Aud: capabilityAud,
		Nonce: hex.EncodeToString([]byte(tenant + project + action + actor + time.Now().Format(time.RFC3339Nano))),
		KeyID: keyID,
	}
	payload, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString(payload)
	return enc + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, []byte(enc)))
}

// F-01: a capability request must reach the Runner with its tenant credential,
// never with the shared Worker token; the service identity keeps the fallback.
func TestRunnerCredentialIsPerTenant(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "projects", "pA"), 0o700); err != nil {
		t.Fatal(err)
	}
	const tenantTok = "tenant-a-runner-token-0123456789abcdef0123"
	path := filepath.Join(t.TempDir(), "auth.json")
	b, _ := json.Marshal(map[string]any{
		"capability_keys": map[string]string{"key-1": base64.StdEncoding.EncodeToString(pub)},
		"tenants": map[string]any{"tA": map[string]any{
			"compileToken": tenantTok, "projects": []string{"pA"}, "projectDirs": []string{"projects/pA"}, "maxActiveJobs": 2,
		}},
	})
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadAuthConfig(path, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.withCapabilities(nil); err != nil {
		t.Fatal(err)
	}
	var got string
	h := (&adapter{}).withAuth(cfg, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = runnerToken(identityFrom(r), "worker-token")
		w.WriteHeader(200)
	}))
	now := time.Now().UTC().Unix()
	r := httptest.NewRequest("POST", "/compile", nil)
	r.Header.Set("X-Texentia-Capability", signCapability(t, priv, "key-1", "tA", "pA", "u1", "compile", now, now+60))
	h.ServeHTTP(httptest.NewRecorder(), r)
	if got != tenantTok {
		t.Fatalf("capability request used %q, want tenant token", got)
	}
	if runnerToken(nil, "worker-token") != "worker-token" {
		t.Fatal("service identity must fall back to the Worker token")
	}
}

func TestServiceTokenRestrictedToProbesAndTemplatePreviews(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"projects/pA", "template-previews/abc"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "auth.json")
	cfgMap := map[string]any{
		"service_token":   "service-token-0123456789abcdef0123456789",
		"capability_keys": map[string]string{"key-1": "AAAA"},
		"tenants": map[string]any{"tA": map[string]any{
			"compileToken": "tenant-token-0123456789abcdef0123456789", "projects": []string{"pA"}, "projectDirs": []string{"projects/pA"},
		}},
	}
	b, _ := json.Marshal(cfgMap)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadAuthConfig(path, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.withCapabilities(nil); err == nil {
		t.Fatal("invalid capability key must be rejected")
	}
	// Rebuild with a valid public key for route checks.
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cfgMap["capability_keys"] = map[string]string{"key-1": base64.StdEncoding.EncodeToString(pub)}
	b, _ = json.Marshal(cfgMap)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = loadAuthConfig(path, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.withCapabilities(nil); err != nil {
		t.Fatal(err)
	}
	h := (&adapter{}).withAuth(cfg, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	call := func(method, path, body string) int {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer service-token-0123456789abcdef0123456789")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for _, tc := range []struct {
		method, path, body string
		want               int
	}{
		{"GET", "/catalog", "", 200},
		{"GET", "/health", "", 200},
		{"GET", "/healthz", "", 200},
		{"POST", "/compile", `{"projectDir":"template-previews/abc"}`, 200},
		{"POST", "/compile", `{"projectDir":"projects/pA"}`, 401},
		{"POST", "/stop", `{"projectDir":"projects/pA"}`, 401},
		{"POST", "/synctex", `{"projectDir":"projects/pA"}`, 401},
		{"POST", "/format", `{"text":"x"}`, 401},
	} {
		if got := call(tc.method, tc.path, tc.body); got != tc.want {
			t.Fatalf("%s %s %s: want %d, got %d", tc.method, tc.path, tc.body, tc.want, got)
		}
	}
}

func TestCapabilityAuthorizesSingleTenantProject(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for _, p := range []string{"pA", "pB"} {
		if err := os.MkdirAll(filepath.Join(root, "projects", p), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "auth.json")
	cfgMap := map[string]any{
		"capability_keys": map[string]string{"key-1": base64.StdEncoding.EncodeToString(pub)},
		"tenants": map[string]any{
			"tA": map[string]any{
				"compileToken":  "tenant-a-token-0123456789abcdef01234567",
				"projects":      []string{"pA"},
				"projectDirs":   []string{"projects/pA"},
				"maxActiveJobs": 2,
			},
		},
	}
	b, _ := json.Marshal(cfgMap)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadAuthConfig(path, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.withCapabilities(&nonceCache{entries: map[string]int64{}}); err != nil {
		t.Fatal(err)
	}
	h := (&adapter{}).withAuth(cfg, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := identityFrom(r)
		if id == nil {
			writeJSON(w, 200, map[string]any{"tenant": ""})
			return
		}
		// authorizedProject must accept only pA for tenant tA.
		if _, err := (&adapter{data: root}).authorizedProject(r, "projects/pA"); err != nil {
			forbidden(w)
			return
		}
		writeJSON(w, 200, map[string]any{"tenant": id.Tenant, "jobs": len(id.Projects)})
	}))

	now := time.Now().UTC().Unix()
	valid := signCapability(t, priv, "key-1", "tA", "pA", "u1", "compile", now, now+60)
	req := httptest.NewRequest("POST", "/compile", nil)
	req.Header.Set("X-Texentia-Capability", valid)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"tenant":"tA"`) || !strings.Contains(w.Body.String(), `"jobs":1`) {
		t.Fatalf("valid capability rejected: %d %s", w.Code, w.Body.String())
	}

	// Replay of the same capability must fail.
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 401 {
		t.Fatalf("replay accepted: %d", w.Code)
	}

	// Expired / wrong action / wrong key must fail closed.
	for _, bad := range []struct {
		cap    string
		action string
	}{
		{signCapability(t, priv, "key-1", "tA", "pA", "u1", "compile", now-120, now-61), "compile"},
		{signCapability(t, priv, "key-1", "tA", "pA", "u1", "stop", now, now+60), "compile"},
		{signCapability(t, priv, "unknown", "tA", "pA", "u1", "compile", now, now+60), "compile"},
	} {
		r := httptest.NewRequest("POST", "/"+bad.action, nil)
		r.Header.Set("X-Texentia-Capability", bad.cap)
		wr := httptest.NewRecorder()
		h.ServeHTTP(wr, r)
		if wr.Code != 401 {
			t.Fatalf("invalid capability accepted: %d %s", wr.Code, wr.Body.String())
		}
	}

	// F-03: no global legacy credential is accepted under any circumstances.
	legacy := httptest.NewRequest("POST", "/compile", nil)
	legacy.Header.Set("Authorization", "Bearer legacy-token-0123456789abcdef0123456789")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, legacy)
	if w.Code != 401 {
		t.Fatalf("legacy token accepted: %d", w.Code)
	}
	// A tenant compile token is not an inbound authorization credential either.
	tenantAsInbound := httptest.NewRequest("POST", "/compile", nil)
	tenantAsInbound.Header.Set("Authorization", "Bearer "+cfg.Tenants["tA"].CompileToken)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, tenantAsInbound)
	if w.Code != 401 {
		t.Fatalf("tenant compile token accepted as inbound credential: %d", w.Code)
	}
}
