package testenv

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestCodexNativeCLIProbeRegistryRetainsExactEntries(t *testing.T) {
	probe := GoFixture(t, CodexNativeCLIProbeSource)
	profile := t.TempDir()
	run := func(args ...string) ([]byte, error) {
		t.Helper()
		cmd := exec.Command(probe, args...)
		cmd.Env = append(os.Environ(), "CODEX_HOME="+profile)
		return cmd.CombinedOutput()
	}
	must := func(args ...string) []byte {
		t.Helper()
		body, err := run(args...)
		if err != nil {
			t.Fatalf("%v: %s: %v", args, body, err)
		}
		return body
	}
	add := func(market, version string) string {
		t.Helper()
		source := t.TempDir()
		for rel, body := range map[string]string{
			".agents/plugins/marketplace.json": `{"name":"` + market + `"}`,
			".codex-plugin/plugin.json":        `{"name":"agent-notify","version":"` + version + `"}`,
		} {
			path := filepath.Join(source, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
		must("plugin", "marketplace", "add", source, "--json")
		must("plugin", "add", "agent-notify@"+market, "--json")
		return source
	}
	check := func(want map[string]string) {
		t.Helper()
		var listed struct {
			Installed []struct {
				PluginID string
				Version  string
			}
		}
		if err := json.Unmarshal(must("plugin", "list", "--json"), &listed); err != nil {
			t.Fatal(err)
		}
		if len(listed.Installed) != len(want) {
			t.Fatalf("registry = %+v, want %v", listed, want)
		}
		for _, entry := range listed.Installed {
			if want[entry.PluginID] != entry.Version {
				t.Fatalf("unexpected registry entry: %+v", entry)
			}
		}
	}
	const one, two = "agentplugins-first", "agentplugins-second"
	id1, id2 := "agent-notify@"+one, "agent-notify@"+two
	oldSource := add(one, "1.0.0")
	add(two, "2.0.0")
	check(map[string]string{id1: "1.0.0", id2: "2.0.0"})
	// Listing is a registry observation, not a fresh read of the old package.
	if err := os.RemoveAll(oldSource); err != nil {
		t.Fatal(err)
	}
	check(map[string]string{id1: "1.0.0", id2: "2.0.0"})
	if _, err := run("plugin", "marketplace", "remove", two, "--json"); err == nil {
		t.Fatal("marketplace removal accepted while its plugin is installed")
	}
	if _, err := run("plugin", "remove", "agent-notify@unregistered", "--json"); err == nil {
		t.Fatal("unknown plugin removal reported success")
	}
	check(map[string]string{id1: "1.0.0", id2: "2.0.0"})
	must("plugin", "remove", id1, "--json")
	must("plugin", "marketplace", "remove", one, "--json")
	check(map[string]string{id2: "2.0.0"})
	must("plugin", "marketplace", "update", two, "--json")
	must("plugin", "add", id2, "--json")
	check(map[string]string{id2: "2.0.0"})
}
