package api

import (
	"encoding/json"
	"testing"
)

// NEW-03: the submission rate limit is per tenant. One tenant exhausting its
// own budget must not return 429 to another tenant, and the global ceiling
// still caps the total across tokens.
func TestRateLimitPerTenant(t *testing.T) {
	ts, _ := newTestServer(t, &mockExec{}, func(c *Config) {
		c.RatePerMin = 1
		c.Tokens = map[string]string{"tokA": "tenant-a", "tokB": "tenant-b"}
	})

	post := func(token string) int {
		body, ctype := multipartBody(t, map[string]string{"main.tex": "x"})
		r := doReq(t, "POST", ts.URL+"/v1/jobs", token, body, ctype, "")
		defer r.Body.Close()
		var v struct {
			ID string `json:"id"`
		}
		json.NewDecoder(r.Body).Decode(&v)
		if v.ID != "" {
			waitState(t, ts, token, v.ID, "succeeded")
		}
		return r.StatusCode
	}

	if code := post("tokA"); code != 202 {
		t.Fatalf("tenant-a first submit: %d", code)
	}
	if code := post("tokA"); code != 429 {
		t.Fatalf("tenant-a second submit should hit its own limit, got %d", code)
	}
	if code := post("tokB"); code != 202 {
		t.Fatalf("tenant-b must not inherit tenant-a's limit, got %d", code)
	}
}
