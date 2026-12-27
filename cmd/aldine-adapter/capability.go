// SBXR-07 Fase 2: verification of short-lived signed compile capabilities
// issued by Core. The contract matches texentia-platform/internal/authz.
package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	capabilityVersion = 1
	capabilityAud     = "aldine-adapter"
	capabilityTTL     = 60 * time.Second
	capabilitySkew    = 5 * time.Second
	capabilityMaxBody = 4096
	nonceTTL          = 120 * time.Second
	nonceMax          = 16384
)

var (
	capabilityIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	capabilityActions   = map[string]bool{"compile": true, "stop": true, "synctex": true, "format": true}
)

type capabilityClaims struct {
	V         int    `json:"v"`
	TenantID  string `json:"tenant_id"`
	ProjectID string `json:"project_id"`
	Actor     string `json:"actor"`
	Action    string `json:"action"`
	Nbf       int64  `json:"nbf"`
	Exp       int64  `json:"exp"`
	Aud       string `json:"aud"`
	Nonce     string `json:"nonce"`
	KeyID     string `json:"key_id"`
}

type capabilityVerifier struct {
	keys   map[string]ed25519.PublicKey
	now    func() time.Time
	replay *nonceCache
}

type nonceCache struct {
	mu      sync.Mutex
	entries map[string]int64
}

func newCapabilityVerifier(keyMap map[string]string, replay *nonceCache) (*capabilityVerifier, error) {
	if len(keyMap) == 0 {
		return nil, errors.New("capability_keys required for signed capabilities")
	}
	keys := make(map[string]ed25519.PublicKey, len(keyMap))
	for id, b64 := range keyMap {
		if !capabilityIDPattern.MatchString(id) {
			return nil, errors.New("invalid capability key_id")
		}
		pub, err := base64.StdEncoding.DecodeString(b64)
		if err != nil || len(pub) != ed25519.PublicKeySize {
			return nil, errors.New("invalid capability public key")
		}
		keys[id] = ed25519.PublicKey(pub)
	}
	if replay == nil {
		replay = &nonceCache{entries: map[string]int64{}}
	}
	return &capabilityVerifier{keys: keys, now: time.Now, replay: replay}, nil
}

// verify authenticates one capability for the expected route action. A single
// capability can authorize only one operation (nonce anti-replay).
func (v *capabilityVerifier) verify(token, expectedAction string) (capabilityClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return capabilityClaims{}, errors.New("malformed capability")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || len(payload) > capabilityMaxBody {
		return capabilityClaims{}, errors.New("invalid capability payload")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(sig) != ed25519.SignatureSize {
		return capabilityClaims{}, errors.New("invalid capability signature")
	}
	var c capabilityClaims
	dec := json.NewDecoder(strings.NewReader(string(payload)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return capabilityClaims{}, errors.New("invalid capability claims")
	}
	pub, ok := v.keys[c.KeyID]
	if !ok || !ed25519.Verify(pub, []byte(parts[0]), sig) {
		return capabilityClaims{}, errors.New("capability signature or key rejected")
	}
	if c.V != capabilityVersion || c.Aud != capabilityAud {
		return capabilityClaims{}, errors.New("unsupported capability version or audience")
	}
	if !capabilityActions[c.Action] || (expectedAction != "" && c.Action != expectedAction) {
		return capabilityClaims{}, errors.New("capability action mismatch")
	}
	now := v.now().UTC().Unix()
	if c.Nbf-now > int64(capabilitySkew.Seconds()) || now-c.Exp >= int64(capabilitySkew.Seconds()) {
		return capabilityClaims{}, errors.New("capability outside validity window")
	}
	if c.Exp-c.Nbf > int64((capabilityTTL + capabilitySkew).Seconds()) {
		return capabilityClaims{}, errors.New("capability TTL too long")
	}
	if !v.replay.add(c.Nonce, now) {
		return capabilityClaims{}, errors.New("capability replay rejected")
	}
	return c, nil
}

func (n *nonceCache) add(nonce string, now int64) bool {
	if nonce == "" {
		return false
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for k, exp := range n.entries {
		if exp <= now {
			delete(n.entries, k)
		}
	}
	if _, exists := n.entries[nonce]; exists || len(n.entries) >= nonceMax {
		return false
	}
	n.entries[nonce] = now + int64(nonceTTL.Seconds())
	return true
}

// expectedAction maps a route to its capability action. Non-project routes
// accept any valid capability action (service-level operations).
func expectedAction(r *http.Request) string {
	if r.Method != http.MethodPost {
		return ""
	}
	switch r.URL.Path {
	case "/compile", "/stop", "/synctex", "/format":
		return strings.TrimPrefix(r.URL.Path, "/")
	default:
		return ""
	}
}
