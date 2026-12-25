//go:build linux || darwin

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/777genius/agent-notifications/internal/agentnotify/clientsetup"
	"github.com/777genius/agent-notifications/internal/agentnotify/journal"
	"github.com/777genius/agent-notifications/internal/agentnotify/portable"
	"github.com/777genius/agent-notifications/internal/agentnotify/registration"
	"github.com/777genius/agent-notifications/internal/codexcommand"
	"github.com/777genius/agent-notifications/internal/installruntime"
)

// Regression: the OS removed two throwaway Codex profiles from /tmp. Every read
// failed, MCP explained nothing, and each missing profile (as well as the
// retained private OpenCode registration) blocked recovery of the other one.
func TestMissingProfilesRealCLIFromBrokenToWorking(t *testing.T) {
	compiler, err := orphanCLIObserveCompiler() // Observe caches before HOME isolation.
	if err != nil {
		t.Fatal(err)
	}
	// Not t.TempDir: the shared sender binary is built next to this root and
	// must outlive this test.
	root, err := os.MkdirTemp(os.Getenv("TMPDIR"), "TEST-missing-profiles-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	env := orphanCLIEnvironment(t, root)
	binary, evidence := orphanCLIRealBinary(t, compiler, env, root)
	control, err := installruntime.ControlRoot()
	if err != nil {
		t.Fatal(err)
	}
	control, err = installruntime.CanonicalPath(control)
	if err != nil || !orphanCLIWithin(root, control) {
		t.Fatalf("control escaped TEST: %s %v", control, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	commit := func(r installruntime.Request) installruntime.Ledger {
		t.Helper()
		r.ControlRoot, r.Owner = control, "existing-installer"
		ledger, e := installruntime.Commit(ctx, r)
		if e != nil {
			t.Fatal(e)
		}
		return ledger
	}
	inert := []byte("TEST inert asset\n" + installruntime.WriterProtocolMarker + "\n" + installruntime.LocalWriterProtocolMarker + "\n" + installruntime.OpenCodeWriterProtocolMarker)
	primary := filepath.Join(root, "primary")
	sender := filepath.Join(primary, filepath.Base(portable.PlatformPrimary()))
	command := filepath.Join(primary, "bin", "claude-notifications")
	commit(installruntime.Request{RuntimeRoot: primary, ConsumerID: "claude-hooks", Files: []installruntime.File{{Path: sender, Data: inert, Mode: 0755}, {Path: command, Data: inert, Mode: 0755}}})
	profile := func(name string) string {
		dir := filepath.Join(root, "tmp profiles", name)
		runtimeRoot, hooks := filepath.Join(dir, codexcommand.InstallDirName), filepath.Join(dir, "hooks.json")
		embeddedPut(t, hooks, []byte("TEST registration\n"), 0600)
		commit(installruntime.Request{RuntimeRoot: runtimeRoot, ConsumerID: "codex:" + hooks, Consumer: installruntime.Consumer{Registration: hooks, Commands: codexcommand.Commands(runtimeRoot)}, Files: []installruntime.File{
			{Path: filepath.Join(runtimeRoot, "bin", "codex-hook-wrapper.sh"), Data: inert, Mode: 0755},
			{Path: filepath.Join(runtimeRoot, "bin", "codex-hook-wrapper.cmd"), Data: inert, Mode: 0644},
		}})
		return dir
	}
	first, second := profile("ch2"), profile("ch3")
	plugin := filepath.Join(root, "config", "opencode", "plugins", "agent-notifications.js")
	bundle := installruntime.File{Path: plugin, Data: []byte("// TEST bundle\n"), Mode: 0600}
	digest := strings.Repeat("a", 64)
	private := &installruntime.OpenCodeRegistration{Origin: digest, Salt: digest, Namespace: digest, BundleSHA256: fmt.Sprintf("%x", sha256.Sum256(bundle.Data)), OriginBound: true}
	ledger := commit(installruntime.Request{RuntimeRoot: primary, ConsumerID: "opencode-notifications", Consumer: installruntime.Consumer{Registration: plugin, Commands: []string{sender, "opencode-event", "--protocol", "1"}, OpenCode: private}, Files: []installruntime.File{bundle}})
	mcpConfig := filepath.Join(first, "config.toml")
	direct, err := clientsetup.Apply(ctx, clientsetup.Request{ControlRoot: control, RuntimeRoot: primary, Command: command, ConfigPath: mcpConfig, Provider: registration.Codex, Mode: clientsetup.Managed, ExpectedGeneration: ledger.Generation})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Join(control, "state", "journal"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = journal.Initialize(ctx, journal.Options{Root: filepath.Join(control, "state", "journal"), Clock: journal.DefaultClock()}); err != nil {
		t.Fatal(err)
	}
	if _, err = installruntime.ReadInstalledSnapshot(control); err != nil {
		t.Fatalf("initial installation: %v", err)
	}
	list := func() []missingProfileResult {
		t.Helper()
		var result struct {
			MissingProfiles []missingProfileResult `json:"missing_profiles"`
		}
		if e := json.Unmarshal(orphanCLIRun(t, binary, env, evidence, 0, "internal-install-runtime", "--list-missing-profiles", "--json"), &result); e != nil {
			t.Fatal(e)
		}
		return result.MissingProfiles
	}
	if got := list(); len(got) != 0 {
		t.Fatalf("healthy profiles listed: %+v", got)
	}

	if err = os.RemoveAll(filepath.Join(root, "tmp profiles")); err != nil {
		t.Fatal(err)
	}
	broken := orphanCLITree(t, control)
	status := string(orphanCLIRun(t, binary, env, evidence, 1, "setup-notifications", "status", "--json"))
	if !strings.Contains(status, `"managed_file_missing"`) || !strings.Contains(status, "--list-missing-profiles") {
		t.Fatalf("setup status does not name the repair: %s", status)
	}
	for _, response := range missingProfilesMCP(t, binary, env) {
		if !strings.Contains(response, `"code":"managed_file_missing"`) || !strings.Contains(response, "--list-missing-profiles") || strings.Contains(response, root) {
			t.Fatalf("MCP response is unexplained or leaks paths: %s", response)
		}
	}
	refused := string(orphanCLIRun(t, binary, env, evidence, 1, "internal-install-runtime", "--remove", "--target", filepath.Dir(command), "--control-root", control))
	if !strings.Contains(refused, "managed fingerprint changed without transaction") || !strings.Contains(refused, "--list-missing-profiles") {
		t.Fatalf("installer refusal does not name the repair: %s", refused)
	}
	// The public bootstrap refuses even earlier, and setup-codex has its own path.
	embeddedPut(t, filepath.Join(root, "client bin", "claude"), []byte("#!/bin/sh\nexit 0\n"), 0755)
	bootstrap := string(orphanCLIRun(t, binary, append(append([]string{}, env...), "PATH="+filepath.Join(root, "client bin")+":/usr/bin:/bin"), evidence, 1,
		"setup-products", "prepare", "--products", "claude", "--control-root", control, "--intent-file", filepath.Join(evidence, "intent.json")))
	if !strings.Contains(bootstrap, "'--list-missing-profiles' '--control-root' '"+control+"'") {
		t.Fatalf("bootstrap refusal does not name the repair: %s", bootstrap)
	}
	codexBundle := filepath.Join(root, "bundle")
	for _, name := range []string{"codex-hook-wrapper.sh", "codex-hook-wrapper.cmd"} {
		embeddedPut(t, filepath.Join(codexBundle, "bin", name), embeddedRead(t, filepath.Join("..", "..", "bin", name)), 0755)
	}
	codex := string(orphanCLIRun(t, binary, env, evidence, 1, "setup-codex", "--codex-home", filepath.Join(root, "codex"), "--plugin-root", codexBundle, "--skip-agent-notify"))
	if !strings.Contains(codex, "'--list-missing-profiles'") {
		t.Fatalf("setup-codex refusal does not name the repair: %s", codex)
	}
	refuseMissingProfilesUpgrade(t, binary, env, root, filepath.Dir(command))
	profiles := list()
	if len(profiles) != 2 || !profiles[0].Admissible || !profiles[1].Admissible || profiles[0].SelectedCount != 2 {
		t.Fatalf("missing profiles: %+v", profiles)
	}
	human := string(orphanCLIRun(t, binary, env, evidence, 0, "internal-install-runtime", "--list-missing-profiles"))
	shell := exec.CommandContext(ctx, "/bin/sh", "-c", strings.TrimSpace(strings.Split(human, "\n")[3]))
	shell.Env = env
	if out, e := shell.CombinedOutput(); e != nil || !strings.Contains(string(out), "admissible=true") {
		t.Fatalf("printed command is not runnable: %v %s\n%s", e, out, human)
	}
	if !reflect.DeepEqual(broken, orphanCLITree(t, control)) {
		t.Fatal("diagnosis, listing or preview changed the installation")
	}
	for left := 2; left > 0; left-- {
		args := list()[0].PreviewCommand
		if args[0] != binary || args[len(args)-1] != "--dry-run" {
			t.Fatalf("unexpected preview command: %q", args)
		}
		orphanCLIRun(t, binary, env, evidence, 0, args[1:]...)
		orphanCLIRun(t, binary, env, evidence, 0, args[1:len(args)-1]...)
		if got := len(list()); got != left-1 {
			t.Fatalf("profiles left=%d want=%d", got, left-1)
		}
	}
	s, err := installruntime.ReadInstalledSnapshot(control)
	if err != nil || s.Recovery {
		t.Fatalf("installation still broken: %v", err)
	}
	if len(s.Ledger.Consumers) != 3 || !reflect.DeepEqual(s.Ledger.Consumers["opencode-notifications"].OpenCode, private) || s.Ledger.Consumers[direct.ConsumerID].Registration != mcpConfig {
		t.Fatalf("retained consumers changed: %+v", s.Ledger.Consumers)
	}
	for _, path := range []string{first, second} {
		embeddedAbsent(t, path)
	}
	for _, response := range missingProfilesMCP(t, binary, env) {
		if strings.Contains(response, "--list-missing-profiles") {
			t.Fatalf("stale diagnosis: %s", response)
		}
	}
}

// refuseMissingProfilesUpgrade runs the real install.sh over an older release
// that has no recovery command. The installer deletes its staged binary, so the
// printed command must survive that and must not depend on the old release.
func refuseMissingProfilesUpgrade(t *testing.T, binary string, env []string, root, live string) {
	t.Helper()
	installer := filepath.Join(root, "install-functions.sh")
	source := strings.TrimSuffix(string(embeddedRead(t, filepath.Join("..", "..", "bin", "install.sh"))), "main \"$@\"\n")
	embeddedPut(t, installer, []byte(source), 0600)
	assets := filepath.Join(root, "assets")
	image, name := embeddedRead(t, binary), "claude-notifications-linux-amd64"
	embeddedPut(t, filepath.Join(assets, name), image, 0755)
	embeddedPut(t, filepath.Join(assets, "checksums.txt"), []byte(fmt.Sprintf("%x  %s\n", sha256.Sum256(image), name)), 0600)
	before := orphanCLITree(t, live)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	// The Linux branch needs no signed companion app and is shared by Windows.
	cmd := exec.CommandContext(ctx, "/bin/bash", "-c", `source "$1"
pin_release_urls() { :; }
uname() { if [ "${1:-}" = -m ]; then echo x86_64; else echo Linux; fi; }
main --force`, "install-test", installer)
	cmd.Env = append(append([]string{}, env...), "INSTALL_TARGET_DIR="+live, "INSTALL_STAGED_ASSETS="+assets)
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "managed fingerprint changed without transaction") {
		t.Fatalf("upgrade was not refused by the missing profiles: %v\n%s", err, out)
	}
	if !reflect.DeepEqual(before, orphanCLITree(t, live)) {
		t.Fatal("refused upgrade changed the installed release or left its stage")
	}
	if err = os.RemoveAll(assets); err != nil {
		t.Fatal(err)
	}
	printed := ""
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, "--list-missing-profiles") {
			printed = strings.TrimSpace(line)
		}
	}
	shell := exec.CommandContext(ctx, "/bin/sh", "-c", printed)
	shell.Env = env
	listed, err := shell.CombinedOutput()
	if err != nil || !strings.HasPrefix(string(listed), "missing profiles: 2\n") || !strings.Contains(string(listed), "'--recover-orphan-consumer'") {
		t.Fatalf("printed command %q: %v\n%s\ninstaller output:\n%s", printed, err, listed, out)
	}
	t.Logf("printed command: %s", printed)
}

// missingProfilesMCP returns the notify and notification_status responses.
func missingProfilesMCP(t *testing.T, binary string, env []string) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "mcp-server", "--integration", "codex")
	cmd.Env = env
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close(); _ = cmd.Wait() }()
	decoder := json.NewDecoder(out)
	var responses []string
	for i, frame := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"notify","arguments":{"title":"TEST","body":"TEST","category":"info","navigation":"none"},"_meta":{"threadId":"test"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"notification_status","arguments":{},"_meta":{"threadId":"test"}}}`,
	} {
		if i == 1 {
			frame = `{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" + frame
		}
		if _, err = in.Write([]byte(frame + "\n")); err != nil {
			t.Fatal(err)
		}
		var response struct {
			Result struct {
				StructuredContent json.RawMessage `json:"structuredContent"`
			} `json:"result"`
		}
		if err = decoder.Decode(&response); err != nil {
			t.Fatal(err)
		}
		if i > 0 {
			t.Logf("MCP %s", response.Result.StructuredContent)
			responses = append(responses, string(response.Result.StructuredContent))
		}
	}
	return responses
}
