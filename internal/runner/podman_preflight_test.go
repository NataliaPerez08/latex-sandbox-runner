package runner

import (
	"context"
	"os"
	"strings"
	"testing"
)

// SBXR-03 / gVisor root-en-VM: root is rejected by default and root mode is
// never enabled implicitly. Both checks return before invoking podman, so they
// are deterministic in any CI environment.
func TestPreflightRootGuards(t *testing.T) {
	ctx := context.Background()
	if os.Geteuid() == 0 {
		err := (&PodmanExecutor{}).Preflight(ctx)
		if err == nil || !strings.Contains(err.Error(), "run as non-root") {
			t.Fatalf("root without -gvisor-root must be rejected, got %v", err)
		}
	} else {
		err := (&PodmanExecutor{GVisorRoot: true}).Preflight(ctx)
		if err == nil || !strings.Contains(err.Error(), "requires root-en-VM") {
			t.Fatalf("-gvisor-root as non-root must be rejected, got %v", err)
		}
	}
}

func TestRuntimeArgsPinnedOnlyInGVisorRoot(t *testing.T) {
	if got := (&PodmanExecutor{}).runtimeArgs(); len(got) != 0 {
		t.Fatalf("unexpected runtime args in rootless mode: %v", got)
	}
	got := (&PodmanExecutor{GVisorRoot: true}).runtimeArgs()
	if len(got) != 1 || got[0] != "--runtime=runsc" {
		t.Fatalf("expected --runtime=runsc, got %v", got)
	}
}
