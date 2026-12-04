package runtime

import (
	"testing"

	"github.com/777genius/agent-notifications/internal/agentnotify"
	"github.com/777genius/agent-notifications/internal/agentnotify/origin"
	"github.com/777genius/agent-notifications/internal/notification"
	"github.com/777genius/agent-notifications/internal/windowscallback"
)

// The callback tests in this package exercise the Windows route itself, so the
// shipped qualification gate is open for them.
func init() { windowscallback.Qualified = true }

func TestWindowsNavigationRequiresQualification(t *testing.T) {
	windowscallback.Qualified = false
	t.Cleanup(func() { windowscallback.Qualified = true })

	status := Status{ExplicitIntent: true, OfflineCapability: "eligible"}
	policy := agentnotify.Policy{
		Delivery: notification.PolicySnapshot{ExplicitEnabled: true, DesktopEnabled: true, ClickToFocus: true},
		Route: origin.RoutePolicy{LocalRouting: true, Windows: notification.WindowsBinding{
			SnapshotPath: `\\?\C:\TEST\windows-callback\aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\generation.wne`,
			SHA256:       "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		}},
	}
	caller := origin.Context{Provider: "codex", Namespace: "mcp", SessionID: "private-thread", Provenance: origin.ClientMetadata, Locality: origin.Local, Interface: origin.Desktop}
	want := agentnotify.NavigationStatus{Capability: "unavailable", Precision: "none", Reason: "unsupported_platform"}
	if got := navigationStatus(status, policy, &caller, "windows"); got != want {
		t.Fatalf("unqualified Windows navigation: %+v, want %+v", got, want)
	}
}
