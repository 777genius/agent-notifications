package testenv

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// BlockCodexFixtureRemoval injects a native removal refusal into the selected
// synthetic CLI profile. The returned function simulates a separate successful
// external uninstall and observes exact absence before the test attests it.
func BlockCodexFixtureRemoval(t *testing.T, profile string) func(context.Context, string) {
	t.Helper()
	marker := filepath.Join(profile, "TEST-refuse-native-remove")
	if err := os.WriteFile(marker, []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(marker) })
	return func(ctx context.Context, executable string) {
		t.Helper()
		run := func(args ...string) []byte {
			t.Helper()
			cmd := exec.CommandContext(ctx, executable, args...)
			cmd.Env = append(os.Environ(), "CODEX_HOME="+profile)
			body, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("Codex fixture %v: %s: %v", args, body, err)
			}
			return body
		}
		type entry struct {
			PluginID  string
			Installed bool
		}
		list := func() []entry {
			t.Helper()
			var got struct{ Installed []entry }
			if err := json.Unmarshal(run("plugin", "list", "--json"), &got); err != nil || got.Installed == nil {
				t.Fatalf("invalid fixture registry: %+v %v", got, err)
			}
			return got.Installed
		}
		entries := list()
		if len(entries) != 1 || !entries[0].Installed || !strings.HasPrefix(entries[0].PluginID, "agent-notify@") {
			t.Fatalf("held removal lost the installed fixture: %+v", entries)
		}
		if err := os.Remove(marker); err != nil {
			t.Fatal(err)
		}
		run("plugin", "remove", entries[0].PluginID, "--json")
		if entries := list(); len(entries) != 0 {
			t.Fatalf("fixture external removal did not prove absence: %+v", entries)
		}
	}
}
