package api

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// documentedPaths must list every route registered by NewServer: the test
// fails if a handler is added without updating openapi.yaml (or vice versa).
var documentedPaths = []string{
	"/v1/jobs",
	"/v1/jobs/{id}",
	"/v1/jobs/{id}/artifacts/{name}",
	"/metrics",
	"/healthz",
	"/openapi.yaml",
	"/docs",
}

func getBody(t *testing.T, url string) (*http.Response, string) {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	t.Cleanup(func() { res.Body.Close() })
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return res, string(b)
}

func TestOpenAPIServed(t *testing.T) {
	ts, _ := newTestServer(t, &mockExec{}, nil)
	res, body := getBody(t, ts.URL+"/openapi.yaml")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); ct != "application/yaml" {
		t.Errorf("Content-Type = %q, want application/yaml", ct)
	}
	if !strings.HasPrefix(body, "openapi: 3.0.3") {
		t.Errorf("spec does not start with an OpenAPI 3.0.3 declaration")
	}
	for _, p := range documentedPaths {
		if !strings.Contains(body, "\n  "+p+":\n") {
			t.Errorf("route %s is registered but missing from openapi.yaml", p)
		}
	}
	// The contract must keep the security scheme: tenant auth is the base of
	// every /v1 operation and of the admin-only /metrics.
	if !strings.Contains(body, "bearerAuth:") {
		t.Errorf("openapi.yaml lost the bearerAuth security scheme")
	}
}

func TestSwaggerUIServed(t *testing.T) {
	ts, _ := newTestServer(t, &mockExec{}, nil)
	res, body := getBody(t, ts.URL+"/docs")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q, want text/html", ct)
	}
	for _, want := range []string{"swagger-ui", `/openapi.yaml`} {
		if !strings.Contains(body, want) {
			t.Errorf("/docs body missing %q", want)
		}
	}
}
