package main

import "net/http"

// acquireCompileSlot enforces the plan's concurrent compile limit per caller.
// A limit of zero means unlimited, preserving the existing deployments.
func (a *adapter) acquireCompileSlot(id *requestIdentity) (func(), bool) {
	if id == nil || id.MaxActiveJobs <= 0 {
		return func() {}, true
	}
	a.mu.Lock()
	if a.slots == nil {
		a.slots = map[string]chan struct{}{}
	}
	slots, ok := a.slots[id.Tenant]
	if !ok || cap(slots) != id.MaxActiveJobs {
		slots = make(chan struct{}, id.MaxActiveJobs)
		a.slots[id.Tenant] = slots
	}
	a.mu.Unlock()

	select {
	case slots <- struct{}{}:
		return func() { <-slots }, true
	default:
		return nil, false
	}
}

func quotaExceeded(w http.ResponseWriter) {
	writeJSON(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "compile quota exceeded for this tenant"})
}
