//go:build !windows

package codexsetup

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeCodex answers the app-server exchange with one owned and one foreign hook,
// recording the batchWrite request so the test can check what gets trusted.
func fakeCodex(t *testing.T, home, ownedCmd string) (exe, record string) {
	t.Helper()
	dir := t.TempDir()
	record = filepath.Join(dir, "write.json")
	hooksPath := filepath.Join(home, "hooks.json")
	hooks := func(id int, status string) string {
		entry := func(idx int, hash, st, command string) map[string]any {
			return map[string]any{"key": fmt.Sprintf("%s:stop:%d:0", hooksPath, idx), "currentHash": hash, "trustStatus": st,
				"source": "user", "isManaged": false, "sourcePath": hooksPath, "command": command}
		}
		body, _ := json.Marshal(map[string]any{"id": id, "result": map[string]any{"data": []any{
			map[string]any{"hooks": []any{entry(0, "sha256:aa", status, ownedCmd), entry(1, "sha256:bb", "untrusted", "foreign")}}}}})
		return string(body) + "\n"
	}
	before, after := filepath.Join(dir, "before.json"), filepath.Join(dir, "after.json")
	if err := os.WriteFile(before, []byte(hooks(2, "untrusted")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(after, []byte(hooks(4, "trusted")), 0o600); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf(`#!/bin/sh
while IFS= read -r line; do
  case "$line" in
    *'"initialize"'*) echo '{"id":1,"result":{}}';;
    *'"hooks/list"'*) if [ -f %[1]q ]; then cat %[2]q; else cat %[3]q; fi;;
    *'"config/batchWrite"'*) printf '%%s' "$line" > %[1]q; echo '{"id":3,"result":{}}';;
  esac
done
`, record, after, before)
	exe = filepath.Join(dir, "codex")
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe, record
}

func TestTrustManagedHooksTrustsOnlyOwnedHooks(t *testing.T) {
	home := t.TempDir()
	installDir := filepath.Join(home, InstallDirName)
	posix, _ := HookCommands(installDir, "Stop")
	exe, record := fakeCodex(t, home, posix)

	n, err := TrustManagedHooks(context.Background(), exe, home, installDir)
	if err != nil || n != 1 {
		t.Fatalf("trusted=%d err=%v", n, err)
	}
	body, _ := os.ReadFile(record)
	if !strings.Contains(string(body), "stop:0:0") || strings.Contains(string(body), "stop:1:0") {
		t.Fatalf("batchWrite must cover only the owned hook: %s", body)
	}
}

func TestTrustManagedHooksFailsWithoutOwnedHooks(t *testing.T) {
	home := t.TempDir()
	exe, _ := fakeCodex(t, home, "someone-else")
	if _, err := TrustManagedHooks(context.Background(), exe, home, filepath.Join(home, InstallDirName)); err == nil {
		t.Fatal("expected error when codex reports no managed hooks")
	}
}
