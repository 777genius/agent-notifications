//go:build linux || darwin

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/777genius/plugin-kit-ai/install/integrationctl/adapters/dirswap"

	"github.com/777genius/agent-notifications/install/uapinstaller"
	"github.com/777genius/agent-notifications/internal/agentnotify/clientsetup"
	"github.com/777genius/agent-notifications/internal/agentnotify/portable"
	"github.com/777genius/agent-notifications/internal/agentnotify/portableasset"
	"github.com/777genius/agent-notifications/internal/agentnotify/portablesetup"
	"github.com/777genius/agent-notifications/internal/agentnotify/registration"
	"github.com/777genius/agent-notifications/internal/agentnotify/setupwizard"
	"github.com/777genius/agent-notifications/internal/installruntime"
	"github.com/777genius/agent-notifications/internal/testenv"
)

func TestSetupWizardJSONLifecycleE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	root := setupCommandRoot(t)
	control := filepath.Join(root, "control")
	runtime := filepath.Join(root, "runtime")
	global := filepath.Join(root, "global", "config.json")
	probe := buildWizardProbe(t)
	pkg := filepath.Join(root, "package")
	writeWizardPackage(t, pkg, probe)
	codexHome := filepath.Join(root, "codex-profile")
	scope := filepath.Join(root, "scope")
	for _, dir := range []string{filepath.Dir(global), codexHome, scope} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	body, err := os.ReadFile(probe)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := installruntime.Commit(ctx, installruntime.Request{
		ControlRoot: control, RuntimeRoot: runtime, Owner: "existing-installer", ConsumerID: "existing",
		Files: []installruntime.File{
			{Path: filepath.Join(runtime, "primary"), Data: body, Mode: 0700},
			{Path: filepath.Join(runtime, filepath.FromSlash(portable.PlatformPrimary())), Data: append(body, []byte(installruntime.WriterProtocolMarker)...), Mode: 0700},
		},
	}); err != nil {
		t.Fatal(err)
	}
	flags := func(action string, extra ...string) []string {
		args := []string{
			"--action", action, "--agents", "codex", "--hooks", "false",
			"--package", pkg, "--control-root", control, "--runtime-root", runtime,
			"--global-config", global, "--codex-home", codexHome,
			"--client-executable", probe, "--helper", probe, "--scope-root", scope,
		}
		return append(args, extra...)
	}
	decode := func(t *testing.T, out bytes.Buffer) setupwizard.Result {
		t.Helper()
		var result setupwizard.Result
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatalf("json: %v %s", err, out.String())
		}
		return result
	}
	var out bytes.Buffer
	if code := executeSetupWizardWith(ctx, flags("install", "--yes", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install: %d %s", code, out.String())
	}
	installed := decode(t, out)
	if installed.Outcome != "completed" || installed.InstallationID == "" {
		t.Fatalf("install result: %+v", installed)
	}
	kinds := map[string]bool{}
	for _, next := range installed.NextActions {
		kinds[next.Kind] = true
		if next.Kind == "test-notification" && (len(next.Command) == 0 || next.Command[0] != "notify" || next.Reason != "delivery_not_verified") {
			t.Fatalf("test action: %+v", next)
		}
		if next.Kind == "request-permission" && (len(next.Command) < 2 || next.Command[1] != "request-permission") {
			t.Fatalf("permission action: %+v", next)
		}
	}
	if !kinds["test-notification"] || !kinds["request-permission"] || !kinds["restart-client"] {
		t.Fatalf("install next actions: %+v", installed.NextActions)
	}
	if len(installed.Readiness) == 0 || installed.Readiness[0].Delivery != "not_verified" {
		t.Fatalf("delivery treated as proven: %+v", installed.Readiness)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags("inspect", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect: %d %s", code, out.String())
	}
	view := decode(t, out)
	if view.Outcome != "completed" {
		t.Fatalf("inspect result: %+v", view)
	}
	var notifyInstalled bool
	for _, target := range view.Targets {
		if target.Unit == "agent-notify" && target.Outcome == "installed" {
			notifyInstalled = true
		}
	}
	if !notifyInstalled {
		t.Fatalf("inspect missed notify: %+v", view.Targets)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags("update"), &out, io.Discard, strings.NewReader("n\n"), true); code != 0 || !strings.Contains(out.String(), "cancelled") {
		t.Fatalf("update cancel: %d %s", code, out.String())
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags("update", "--yes", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("update: %d %s", code, out.String())
	}
	updated := decode(t, out)
	if updated.Outcome != "completed" && updated.Outcome != "unchanged" {
		t.Fatalf("update result: %+v", updated)
	}
	if updated.InstallationID != installed.InstallationID {
		t.Fatalf("update changed installation: %s vs %s", installed.InstallationID, updated.InstallationID)
	}
	eng, err := uapinstaller.New(uapinstaller.Config{StateRoot: filepath.Join(root, "uap", "state")})
	if err != nil {
		t.Fatal(err)
	}
	uapView, err := eng.Inspect(ctx)
	if err != nil || len(uapView.Installations) != 1 || len(uapView.Installations[0].Bindings) == 0 {
		t.Fatalf("uap inspect: %+v %v", uapView, err)
	}
	target := uapView.Installations[0].Bindings[0].TargetPath
	if target == "" {
		t.Fatal("missing live target")
	}
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags("repair", "--yes", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("repair: %d %s", code, out.String())
	}
	repaired := decode(t, out)
	if repaired.Outcome != "completed" {
		t.Fatalf("repair result: %+v", repaired)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("repair did not restore target: %v", err)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags("uninstall", "--yes", "--json", "--external-uninstalled"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("uninstall: %d %s", code, out.String())
	}
	removed := decode(t, out)
	if removed.Outcome != "completed" {
		t.Fatalf("uninstall result: %+v", removed)
	}
	for _, next := range removed.NextActions {
		if next.Kind == "test-notification" || next.Kind == "request-permission" {
			t.Fatalf("uninstall offered setup action: %+v", removed.NextActions)
		}
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags("inspect", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after uninstall: %d %s", code, out.String())
	}
	after := decode(t, out)
	for _, target := range after.Targets {
		if target.Unit == "agent-notify" && target.Outcome == "installed" {
			t.Fatalf("notify survived uninstall: %+v", after.Targets)
		}
	}
}

func TestSetupWizardBothClientsRemoveOneE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	root := setupCommandRoot(t)
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	control := filepath.Join(root, "control")
	runtime := filepath.Join(root, "runtime")
	global := filepath.Join(root, "global", "config.json")
	probe := buildWizardProbe(t)
	pkg := filepath.Join(root, "package")
	writeWizardPackage(t, pkg, probe)
	codexHome := filepath.Join(root, "codex-profile")
	claudeConfig := filepath.Join(root, "claude-profile")
	scope := filepath.Join(root, "scope")
	for _, dir := range []string{filepath.Dir(global), codexHome, claudeConfig, scope} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	body, err := os.ReadFile(probe)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := installruntime.Commit(ctx, installruntime.Request{
		ControlRoot: control, RuntimeRoot: runtime, Owner: "existing-installer", ConsumerID: "existing",
		Files: []installruntime.File{
			{Path: filepath.Join(runtime, "primary"), Data: body, Mode: 0700},
			{Path: filepath.Join(runtime, filepath.FromSlash(portable.PlatformPrimary())), Data: append(body, []byte(installruntime.WriterProtocolMarker)...), Mode: 0700},
		},
	}); err != nil {
		t.Fatal(err)
	}
	shared := []string{
		"--hooks", "false", "--package", pkg, "--control-root", control, "--runtime-root", runtime,
		"--global-config", global, "--codex-home", codexHome, "--claude-config", claudeConfig,
		"--claude-executable", probe, "--codex-executable", probe, "--helper", probe, "--scope-root", scope,
	}
	decode := func(t *testing.T, out bytes.Buffer) setupwizard.Result {
		t.Helper()
		var result setupwizard.Result
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatalf("json: %v %s", err, out.String())
		}
		return result
	}
	notify := func(result setupwizard.Result) map[string]string {
		out := map[string]string{}
		for _, target := range result.Targets {
			if target.Unit == "agent-notify" {
				out[target.Client] = target.Outcome
			}
		}
		return out
	}
	var out bytes.Buffer
	claudeFlags := append([]string{"--action", "install", "--agents", "claude", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, claudeFlags, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install claude: %d %s", code, out.String())
	}
	claude := decode(t, out)
	if claude.Outcome != "completed" || claude.InstallationID == "" {
		t.Fatalf("install claude result: %+v", claude)
	}
	out.Reset()
	codexFlags := append([]string{"--action", "install", "--agents", "codex", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, codexFlags, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("add codex: %d %s", code, out.String())
	}
	added := decode(t, out)
	if added.Outcome != "completed" || added.InstallationID != claude.InstallationID {
		t.Fatalf("add codex result: %+v", added)
	}
	out.Reset()
	inspectFlags := append([]string{"--action", "inspect", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, inspectFlags, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect both: %d %s", code, out.String())
	}
	both := notify(decode(t, out))
	if both["claude"] != "installed" || both["codex"] != "installed" {
		t.Fatalf("inspect both: %+v", both)
	}
	out.Reset()
	removeFlags := append([]string{"--action", "uninstall", "--agents", "claude", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, removeFlags, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("uninstall claude: %d %s", code, out.String())
	}
	removed := decode(t, out)
	if removed.Outcome != "completed" && removed.Outcome != "unchanged" {
		t.Fatalf("uninstall claude result: %+v", removed)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, inspectFlags, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after remove: %d %s", code, out.String())
	}
	after := notify(decode(t, out))
	if after["codex"] != "installed" {
		t.Fatalf("codex lost after claude remove: %+v", after)
	}
	if after["claude"] == "installed" {
		t.Fatalf("claude survived remove: %+v", after)
	}
}

func TestSetupWizardHooksOnlyDoesNotOpenUAP(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	envHome := t.TempDir()
	testenv.Set(t, envHome)
	root := setupCommandRoot(t)
	control := filepath.Join(root, "control")
	runtime := filepath.Join(root, "runtime")
	global := filepath.Join(root, "global", "config.json")
	bundle := writeWizardPluginBundle(t)
	canonical := filepath.Join(envHome, "fixture-config.json")
	if err := os.WriteFile(canonical, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENT_NOTIFICATIONS_CONFIG", canonical)
	codexHome := filepath.Join(envHome, "codex-home")
	if err := os.MkdirAll(codexHome, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(global), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := installruntime.Commit(ctx, installruntime.Request{
		ControlRoot: control, RuntimeRoot: runtime, Owner: "existing-installer", ConsumerID: "existing",
		Files: []installruntime.File{{Path: filepath.Join(runtime, "primary"), Data: []byte("inert"), Mode: 0700}},
	}); err != nil {
		t.Fatal(err)
	}
	flags := func(action string, extra ...string) []string {
		args := []string{
			"--action", action, "--agents", "codex", "--hooks", "true", "--agent-notify", "false",
			"--plugin-root", bundle, "--control-root", control, "--runtime-root", runtime,
			"--global-config", global, "--codex-home", codexHome,
		}
		return append(args, extra...)
	}
	decode := func(t *testing.T, out bytes.Buffer) setupwizard.Result {
		t.Helper()
		var result setupwizard.Result
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatalf("json: %v %s", err, out.String())
		}
		return result
	}
	var out bytes.Buffer
	if code := executeSetupWizardWith(ctx, flags("install", "--yes", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("hooks install: %d %s", code, out.String())
	}
	installed := decode(t, out)
	if installed.Outcome != "completed" {
		t.Fatalf("hooks install result: %+v", installed)
	}
	hooks := filepath.Join(codexHome, "hooks.json")
	data, err := os.ReadFile(hooks)
	if err != nil || !strings.Contains(string(data), "codex-hook-wrapper") {
		t.Fatalf("hooks.json: %s %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(root, "uap", "state", "state-v2.json")); !os.IsNotExist(err) {
		t.Fatal("hooks-only CLI install opened UAP state")
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags("inspect", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("hooks inspect: %d %s", code, out.String())
	}
	view := decode(t, out)
	var hooksInstalled, notifyInstalled bool
	for _, target := range view.Targets {
		if target.Unit == "hooks" && target.Outcome == "installed" {
			hooksInstalled = true
		}
		if target.Unit == "agent-notify" && target.Outcome == "installed" {
			notifyInstalled = true
		}
	}
	if !hooksInstalled || notifyInstalled {
		t.Fatalf("inspect after hooks-only: %+v", view.Targets)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags("uninstall", "--yes", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("hooks uninstall: %d %s", code, out.String())
	}
	removed := decode(t, out)
	if removed.Outcome != "completed" {
		t.Fatalf("hooks uninstall result: %+v", removed)
	}
	data, err = os.ReadFile(hooks)
	if err == nil && strings.Contains(string(data), "codex-hook-wrapper") {
		t.Fatalf("hooks survived uninstall: %s", data)
	}
}

func TestSetupWizardReinstallRetainsInstallationE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	flags := func(action string, extra ...string) []string {
		args := []string{
			"--action", action, "--agents", "codex", "--hooks", "false",
			"--package", env.pkg, "--control-root", env.control, "--runtime-root", env.runtime,
			"--global-config", env.global, "--codex-home", env.codexHome,
			"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
		}
		return append(args, extra...)
	}
	var out bytes.Buffer
	if code := executeSetupWizardWith(ctx, flags("install", "--yes", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install: %d %s", code, out.String())
	}
	installed := decodeWizardJSON(t, out)
	if installed.Outcome != "completed" || installed.InstallationID == "" {
		t.Fatalf("install result: %+v", installed)
	}
	eng, err := uapinstaller.New(uapinstaller.Config{StateRoot: filepath.Join(env.root, "uap", "state")})
	if err != nil {
		t.Fatal(err)
	}
	uapView, err := eng.Inspect(ctx)
	if err != nil || len(uapView.Installations) != 1 || len(uapView.Installations[0].Bindings) == 0 {
		t.Fatalf("uap inspect: %+v %v", uapView, err)
	}
	dataRoot := uapView.Installations[0].Bindings[0].DataRoot
	if dataRoot == "" {
		t.Fatal("missing plugin data root")
	}
	sentinel := filepath.Join(dataRoot, "keep.txt")
	if err := os.WriteFile(sentinel, []byte("retain\n"), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags("uninstall", "--yes", "--json", "--external-uninstalled"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("uninstall: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("uninstall result: %+v", got)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags("install", "--yes", "--json", "--installation-id", installed.InstallationID), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("reinstall: %d %s", code, out.String())
	}
	reinstalled := decodeWizardJSON(t, out)
	if reinstalled.Outcome != "completed" || reinstalled.InstallationID != installed.InstallationID {
		t.Fatalf("reinstall lost installation: %+v", reinstalled)
	}
	got, err := os.ReadFile(sentinel)
	if err != nil || string(got) != "retain\n" {
		t.Fatalf("reinstall lost plugin data: %s %v", got, err)
	}
}

func TestSetupWizardReinstallPreservesNotificationOptOutsE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	flags := func(action string, extra ...string) []string {
		args := []string{
			"--action", action, "--agents", "codex", "--hooks", "false",
			"--package", env.pkg, "--control-root", env.control, "--runtime-root", env.runtime,
			"--global-config", env.global, "--codex-home", env.codexHome,
			"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
		}
		return append(args, extra...)
	}
	var out bytes.Buffer
	if code := executeSetupWizardWith(ctx, flags("install", "--yes", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install: %d %s", code, out.String())
	}
	installed := decodeWizardJSON(t, out)
	if installed.Outcome != "completed" || installed.InstallationID == "" {
		t.Fatalf("install result: %+v", installed)
	}
	optOut := `{"foreign":{"keep":true},"notifications":{"desktop":{"enabled":false,"sound":false,"clickToFocus":false}}}`
	if err := os.WriteFile(env.global, []byte(optOut), 0600); err != nil {
		t.Fatal(err)
	}
	snap, err := installruntime.ReadInstalledSnapshot(env.control)
	if err != nil {
		t.Fatal(err)
	}
	disabled := false
	if _, err := installruntime.Commit(ctx, installruntime.Request{
		ControlRoot: env.control, RuntimeRoot: env.runtime, Owner: "existing-installer", ConsumerID: "existing",
		RefreshOnly: true, PolicyEnabled: &disabled, ExpectedGeneration: &snap.Ledger.Generation,
	}); err != nil {
		t.Fatalf("disable policy: %v", err)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags("uninstall", "--yes", "--json", "--external-uninstalled"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("uninstall: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("uninstall result: %+v", got)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags("install", "--yes", "--json", "--installation-id", installed.InstallationID), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("reinstall: %d %s", code, out.String())
	}
	reinstalled := decodeWizardJSON(t, out)
	if reinstalled.Outcome != "completed" || reinstalled.InstallationID != installed.InstallationID {
		t.Fatalf("reinstall lost installation: %+v", reinstalled)
	}
	policy, err := installruntime.ReadUserPolicy(env.control)
	if err != nil || policy.Enabled {
		t.Fatalf("reinstall re-enabled policy: %+v %v", policy, err)
	}
	body, err := os.ReadFile(env.global)
	if err != nil || !strings.Contains(string(body), `"enabled":false`) || !strings.Contains(string(body), `"sound":false`) || !strings.Contains(string(body), `"clickToFocus":false`) || !strings.Contains(string(body), `"keep":true`) {
		t.Fatalf("reinstall lost global opt-outs: %s %v", body, err)
	}
}

func TestSetupWizardMixedPerClientOptOutsE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	shared := []string{
		"--hooks", "false", "--claude-agent-notify", "false", "--codex-agent-notify", "true",
		"--package", env.pkg, "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome, "--claude-config", env.claudeConfig,
		"--claude-executable", env.probe, "--codex-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	var out bytes.Buffer
	install := append([]string{"--action", "install", "--agents", "claude,codex", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("mixed install: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("mixed install result: %+v", got)
	}
	out.Reset()
	inspect := append([]string{"--action", "inspect", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("mixed inspect: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	var claudeMCP, codexMCP string
	for _, target := range view.Targets {
		if target.Unit != "agent-notify" {
			continue
		}
		switch target.Client {
		case "claude":
			claudeMCP = target.Outcome
		case "codex":
			codexMCP = target.Outcome
		}
	}
	if claudeMCP == "installed" || codexMCP != "installed" {
		t.Fatalf("mixed opt-outs: %+v", view.Targets)
	}
}

func TestSetupWizardTTYMixedAddKeepsPerClientUnits(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	shared := []string{
		"--agents", "claude,codex", "--package", env.pkg, "--control-root", env.control,
		"--runtime-root", env.runtime, "--global-config", env.global,
		"--codex-home", env.codexHome, "--claude-config", env.claudeConfig,
		"--claude-executable", env.probe, "--codex-executable", env.probe,
		"--helper", env.probe, "--scope-root", env.scope,
	}
	var out bytes.Buffer
	install := append([]string{
		"--action", "install", "--hooks", "false", "--claude-agent-notify", "false",
		"--codex-agent-notify", "true", "--yes", "--json",
	}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("mixed install: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("mixed install result: %+v", got)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, shared, &out, io.Discard, strings.NewReader("2\n1\nn\n"), true); code != 0 || !strings.Contains(out.String(), "cancelled") {
		t.Fatalf("mixed tty keep: %d %s", code, out.String())
	}
	if !strings.Contains(out.String(), "differ per client") || !strings.Contains(out.String(), "claude: hooks=true agent-notify=true") || !strings.Contains(out.String(), "codex: hooks=false agent-notify=true") {
		t.Fatalf("mixed tty hid differences: %s", out.String())
	}
	if strings.Contains(out.String(), "Units: 1) Hooks") || strings.Contains(out.String(), "hooks=on") {
		t.Fatalf("mixed tty collapsed omission: %s", out.String())
	}
	if !strings.Contains(out.String(), "hooks=per-client") || !strings.Contains(out.String(), "agents=claude") || !strings.Contains(out.String(), "claude-agent-notify=true") || !strings.Contains(out.String(), "codex-agent-notify=true") {
		t.Fatalf("mixed tty plan: %s", out.String())
	}
	inspect := append([]string{"--action", "inspect", "--json"}, shared...)
	out.Reset()
	if code := executeSetupWizardWith(ctx, shared, &out, io.Discard, strings.NewReader("3\n3\nn\n"), true); !strings.Contains(out.String(), "differ per client") || strings.Contains(out.String(), "Units: 1) Hooks") {
		t.Fatalf("mixed uninstall tty: %d %s", code, out.String())
	}
	if !strings.Contains(out.String(), "hooks=false") || !strings.Contains(out.String(), "agent-notify=true") {
		t.Fatalf("mixed uninstall notify-only plan: %s", out.String())
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, shared, &out, io.Discard, strings.NewReader("3\n1\n"), true); code != 0 || !strings.Contains(out.String(), "cancelled") {
		t.Fatalf("mixed uninstall keep: %d %s", code, out.String())
	}
	if strings.Contains(out.String(), "[y/N]") {
		t.Fatalf("mixed uninstall keep asked confirm: %s", out.String())
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after uninstall keep: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	var claudeMCP, codexMCP string
	hooksInstalled := false
	for _, target := range view.Targets {
		switch {
		case target.Unit == "agent-notify" && target.Client == "claude":
			claudeMCP = target.Outcome
		case target.Unit == "agent-notify" && target.Client == "codex":
			codexMCP = target.Outcome
		case target.Unit == "hooks" && target.Outcome == "installed":
			hooksInstalled = true
		}
	}
	if claudeMCP == "installed" || codexMCP != "installed" || hooksInstalled {
		t.Fatalf("uninstall keep mutated mixed units: %+v", view.Targets)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, shared, &out, io.Discard, strings.NewReader("2\n1\ny\n"), true); code != 0 || !strings.Contains(out.String(), "Installation complete") {
		t.Fatalf("mixed tty keep run: %d %s", code, out.String())
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after keep add: %d %s", code, out.String())
	}
	view = decodeWizardJSON(t, out)
	claudeMCP, codexMCP, hooksInstalled = "", "", false
	for _, target := range view.Targets {
		switch {
		case target.Unit == "agent-notify" && target.Client == "claude":
			claudeMCP = target.Outcome
		case target.Unit == "agent-notify" && target.Client == "codex":
			codexMCP = target.Outcome
		case target.Unit == "hooks" && target.Outcome == "installed":
			hooksInstalled = true
		}
	}
	if claudeMCP != "installed" || codexMCP != "installed" || hooksInstalled {
		t.Fatalf("keep did not add unbound claude: %+v", view.Targets)
	}
}

func TestSetupWizardTTYAddSecondClientKeepProposesDefaultsE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	envHome := t.TempDir()
	testenv.Set(t, envHome)
	canonical := filepath.Join(envHome, "fixture-config.json")
	if err := os.WriteFile(canonical, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENT_NOTIFICATIONS_CONFIG", canonical)
	env := newWizardCLIEnv(t, ctx, false)
	bundle := writeWizardPluginBundle(t)
	claude := []string{
		"--agents", "claude", "--package", env.pkg, "--plugin-root", bundle,
		"--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--claude-config", env.claudeConfig,
		"--claude-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	both := []string{
		"--agents", "claude,codex", "--package", env.pkg, "--plugin-root", bundle,
		"--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global,
		"--codex-home", env.codexHome, "--claude-config", env.claudeConfig,
		"--claude-executable", env.probe, "--codex-executable", env.probe,
		"--helper", env.probe, "--scope-root", env.scope,
	}
	var out bytes.Buffer
	install := append([]string{"--action", "install", "--hooks", "false", "--yes", "--json"}, claude...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("claude notify-only: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("claude notify-only result: %+v", got)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, both, &out, io.Discard, strings.NewReader("2\n1\nn\n"), true); code != 0 || !strings.Contains(out.String(), "cancelled") {
		t.Fatalf("add keep cancel: %d %s", code, out.String())
	}
	if !strings.Contains(out.String(), "differ per client") || !strings.Contains(out.String(), "claude: hooks=false agent-notify=true") || !strings.Contains(out.String(), "codex: hooks=true agent-notify=true") {
		t.Fatalf("add keep hid new defaults: %s", out.String())
	}
	if !strings.Contains(out.String(), "agents=codex") {
		t.Fatalf("add keep still planned bound claude: %s", out.String())
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, both, &out, io.Discard, strings.NewReader("2\n1\ny\n"), true); code != 0 || !strings.Contains(out.String(), "Installation complete") {
		t.Fatalf("add keep run: %d %s", code, out.String())
	}
	out.Reset()
	inspect := append([]string{"--action", "inspect", "--json"}, both...)
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after add: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	saw := map[string]string{}
	for _, target := range view.Targets {
		saw[target.Client+"/"+target.Unit] = target.Outcome
	}
	if saw["claude/agent-notify"] != "installed" || saw["codex/agent-notify"] != "installed" {
		t.Fatalf("notify after add: %+v", view.Targets)
	}
	if saw["codex/hooks"] != "installed" {
		t.Fatalf("codex hooks after add: %+v", view.Targets)
	}
	if saw["claude/hooks"] == "installed" {
		t.Fatalf("claude hooks appeared after add: %+v", view.Targets)
	}
}

func TestSetupWizardTTYKeepBoundMixedDoesNotMutateE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	envHome := t.TempDir()
	testenv.Set(t, envHome)
	canonical := filepath.Join(envHome, "fixture-config.json")
	if err := os.WriteFile(canonical, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENT_NOTIFICATIONS_CONFIG", canonical)
	env := newWizardCLIEnv(t, ctx, false)
	bundle := writeWizardPluginBundle(t)
	shared := []string{
		"--agents", "claude,codex", "--package", env.pkg, "--plugin-root", bundle,
		"--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global,
		"--codex-home", env.codexHome, "--claude-config", env.claudeConfig,
		"--claude-executable", env.probe, "--codex-executable", env.probe,
		"--helper", env.probe, "--scope-root", env.scope,
	}
	var out bytes.Buffer
	install := append([]string{
		"--action", "install", "--claude-hooks", "false", "--codex-hooks", "true",
		"--claude-agent-notify", "true", "--codex-agent-notify", "true", "--yes", "--json",
	}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("bound mixed install: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("bound mixed install result: %+v", got)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, shared, &out, io.Discard, strings.NewReader("2\n1\n"), true); code != 0 || !strings.Contains(out.String(), "cancelled") {
		t.Fatalf("bound mixed keep: %d %s", code, out.String())
	}
	if !strings.Contains(out.String(), "differ per client") || !strings.Contains(out.String(), "claude: hooks=false agent-notify=true") || !strings.Contains(out.String(), "codex: hooks=true agent-notify=true") {
		t.Fatalf("bound mixed hid live units: %s", out.String())
	}
	if strings.Contains(out.String(), "[y/N]") {
		t.Fatalf("bound mixed keep asked confirm: %s", out.String())
	}
	out.Reset()
	inspect := append([]string{"--action", "inspect", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after bound keep: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	saw := map[string]string{}
	for _, target := range view.Targets {
		saw[target.Client+"/"+target.Unit] = target.Outcome
	}
	if saw["claude/agent-notify"] != "installed" || saw["codex/agent-notify"] != "installed" {
		t.Fatalf("notify after bound keep: %+v", view.Targets)
	}
	if saw["codex/hooks"] != "installed" {
		t.Fatalf("codex hooks after bound keep: %+v", view.Targets)
	}
	if saw["claude/hooks"] == "installed" {
		t.Fatalf("claude hooks appeared after bound keep: %+v", view.Targets)
	}
}

func TestSetupWizardTTYUpdateRepairOmittedKeepsMixedE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	shared := []string{
		"--agents", "claude,codex", "--package", env.pkg, "--control-root", env.control,
		"--runtime-root", env.runtime, "--global-config", env.global,
		"--codex-home", env.codexHome, "--claude-config", env.claudeConfig,
		"--claude-executable", env.probe, "--codex-executable", env.probe,
		"--helper", env.probe, "--scope-root", env.scope,
	}
	mixed := func(result setupwizard.Result) (claudeMCP, codexMCP string, hooks bool) {
		for _, target := range result.Targets {
			switch {
			case target.Unit == "agent-notify" && target.Client == "claude":
				claudeMCP = target.Outcome
			case target.Unit == "agent-notify" && target.Client == "codex":
				codexMCP = target.Outcome
			case target.Unit == "hooks" && target.Outcome == "installed":
				hooks = true
			}
		}
		return claudeMCP, codexMCP, hooks
	}
	assertMixed := func(label string, result setupwizard.Result) {
		t.Helper()
		claudeMCP, codexMCP, hooks := mixed(result)
		if claudeMCP == "installed" || codexMCP != "installed" || hooks {
			t.Fatalf("%s mutated mixed units: %+v", label, result.Targets)
		}
	}
	var out bytes.Buffer
	install := append([]string{
		"--action", "install", "--hooks", "false", "--claude-agent-notify", "false",
		"--codex-agent-notify", "true", "--yes", "--json",
	}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("mixed install: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("mixed install result: %+v", got)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, shared, &out, io.Discard, strings.NewReader("4\ny\n"), true); code != 0 || !strings.Contains(out.String(), "Update complete") {
		t.Fatalf("tty omitted update: %d %s", code, out.String())
	}
	if strings.Contains(out.String(), "Units: 1) Hooks") || strings.Contains(out.String(), "differ per client") {
		t.Fatalf("tty update asked units: %s", out.String())
	}
	if !strings.Contains(out.String(), "Plan: action=update") || !strings.Contains(out.String(), "hooks=unchanged") || !strings.Contains(out.String(), "agent-notify=unchanged") {
		t.Fatalf("tty update plan: %s", out.String())
	}
	out.Reset()
	inspect := append([]string{"--action", "inspect", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after tty update: %d %s", code, out.String())
	}
	assertMixed("tty update", decodeWizardJSON(t, out))
	out.Reset()
	if code := executeSetupWizardWith(ctx, shared, &out, io.Discard, strings.NewReader("5\ny\n"), true); code != 0 || !strings.Contains(out.String(), "Repair complete") {
		t.Fatalf("tty omitted repair: %d %s", code, out.String())
	}
	if strings.Contains(out.String(), "Units: 1) Hooks") || strings.Contains(out.String(), "differ per client") {
		t.Fatalf("tty repair asked units: %s", out.String())
	}
	if !strings.Contains(out.String(), "Plan: action=repair") || !strings.Contains(out.String(), "hooks=unchanged") || !strings.Contains(out.String(), "agent-notify=unchanged") {
		t.Fatalf("tty repair plan: %s", out.String())
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after tty repair: %d %s", code, out.String())
	}
	assertMixed("tty repair", decodeWizardJSON(t, out))
}

func TestSetupWizardSpaceContainingRootsE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, true)
	flags := func(action string, extra ...string) []string {
		args := []string{
			"--action", action, "--agents", "codex", "--hooks", "false",
			"--package", env.pkg, "--control-root", env.control, "--runtime-root", env.runtime,
			"--global-config", env.global, "--codex-home", env.codexHome,
			"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
		}
		return append(args, extra...)
	}
	var out bytes.Buffer
	if code := executeSetupWizardWith(ctx, flags("install", "--yes", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("space install: %d %s", code, out.String())
	}
	installed := decodeWizardJSON(t, out)
	if installed.Outcome != "completed" {
		t.Fatalf("space install result: %+v", installed)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags("inspect", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("space inspect: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	found := false
	for _, target := range view.Targets {
		if target.Unit == "agent-notify" && target.Outcome == "installed" && target.Profile == env.codexHome {
			found = true
		}
	}
	if !found {
		t.Fatalf("space inspect missed profile: %+v", view.Targets)
	}
}

func TestSetupWizardDirectMCPHandoffDoesNotRestoreE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	snap, err := installruntime.ReadInstalledSnapshot(env.control)
	if err != nil {
		t.Fatal(err)
	}
	mcpConfig := filepath.Join(env.root, "client", "config")
	if err := os.MkdirAll(filepath.Dir(mcpConfig), 0700); err != nil {
		t.Fatal(err)
	}
	primary := filepath.Join(env.runtime, "bin", "claude-notifications")
	if _, err := clientsetup.Apply(ctx, clientsetup.Request{
		ControlRoot: env.control, RuntimeRoot: env.runtime, Command: primary, ConfigPath: mcpConfig,
		Provider: registration.Codex, Mode: clientsetup.Managed, ExpectedGeneration: snap.Ledger.Generation,
	}); err != nil {
		t.Fatal(err)
	}
	flags := func(action string, extra ...string) []string {
		args := []string{
			"--action", action, "--agents", "codex", "--hooks", "false",
			"--package", env.pkg, "--control-root", env.control, "--runtime-root", env.runtime,
			"--global-config", env.global, "--codex-home", env.codexHome,
			"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
			"--mcp-config", mcpConfig,
		}
		return append(args, extra...)
	}
	unit := func(result setupwizard.Result, name string) string {
		for _, target := range result.Targets {
			if target.Unit == name {
				return target.Outcome
			}
		}
		return ""
	}
	var out bytes.Buffer
	if code := executeSetupWizardWith(ctx, flags("install", "--yes", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("handoff install: %d %s", code, out.String())
	}
	installed := decodeWizardJSON(t, out)
	if installed.Outcome != "completed" {
		t.Fatalf("handoff install result: %+v", installed)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags("inspect", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("handoff inspect: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	if unit(view, "agent-notify") != "installed" || unit(view, "direct-mcp") != "absent" {
		t.Fatalf("handoff inspect: %+v", view.Targets)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags("uninstall", "--yes", "--json", "--external-uninstalled"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("handoff uninstall: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("handoff uninstall result: %+v", got)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags("inspect", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after uninstall: %d %s", code, out.String())
	}
	after := decodeWizardJSON(t, out)
	if unit(after, "agent-notify") == "installed" {
		t.Fatalf("portable survived uninstall: %+v", after.Targets)
	}
	if unit(after, "direct-mcp") == "installed" {
		t.Fatalf("uninstall restored direct MCP: %+v", after.Targets)
	}
}

func TestSetupWizardOmitsPackageInspectRepairUninstallE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	shared := []string{
		"--agents", "codex", "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome,
		"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	notifyInstalled := func(result setupwizard.Result) bool {
		for _, target := range result.Targets {
			if target.Unit == "agent-notify" && target.Outcome == "installed" {
				return true
			}
		}
		return false
	}
	var out, stderr bytes.Buffer
	install := append([]string{"--action", "install", "--hooks", "false", "--package", env.pkg, "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install: %d %s", code, out.String())
	}
	installed := decodeWizardJSON(t, out)
	if installed.Outcome != "completed" || installed.InstallationID == "" {
		t.Fatalf("install result: %+v", installed)
	}
	out.Reset()
	inspect := append([]string{"--action", "inspect", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, inspect, &out, &stderr, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect without package: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	if view.Outcome != "completed" || !notifyInstalled(view) {
		t.Fatalf("inspect without package: %+v", view)
	}
	if strings.Contains(stderr.String(), "phase prepare") {
		t.Fatalf("inspect acquired a package: %s", stderr.String())
	}
	for _, next := range view.NextActions {
		if next.Kind == "request-permission" {
			t.Fatalf("inspect opened permission action: %+v", view.NextActions)
		}
	}
	eng, err := uapinstaller.New(uapinstaller.Config{StateRoot: filepath.Join(env.root, "uap", "state")})
	if err != nil {
		t.Fatal(err)
	}
	uapView, err := eng.Inspect(ctx)
	if err != nil || len(uapView.Installations) != 1 || len(uapView.Installations[0].Bindings) == 0 {
		t.Fatalf("uap inspect: %+v %v", uapView, err)
	}
	target := uapView.Installations[0].Bindings[0].TargetPath
	if target == "" {
		t.Fatal("missing live target")
	}
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	repair := append([]string{"--action", "repair", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, repair, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("repair without package: %d %s", code, out.String())
	}
	repaired := decodeWizardJSON(t, out)
	if repaired.Outcome != "completed" {
		t.Fatalf("repair without package: %+v", repaired)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("repair did not restore recorded source: %v", err)
	}
	if err := os.RemoveAll(env.pkg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(env.pkg, []byte("not-a-package"), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	stderr.Reset()
	if code := executeSetupWizardWith(ctx, inspect, &out, &stderr, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after poisoned package: %d %s", code, out.String())
	}
	if !notifyInstalled(decodeWizardJSON(t, out)) {
		t.Fatalf("inspect after poisoned package: %s", out.String())
	}
	if strings.Contains(stderr.String(), "phase prepare") {
		t.Fatalf("inspect opened poisoned package: %s", stderr.String())
	}
	out.Reset()
	uninstall := append([]string{"--action", "uninstall", "--yes", "--json", "--external-uninstalled"}, shared...)
	if code := executeSetupWizardWith(ctx, uninstall, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("uninstall without package: %d %s", code, out.String())
	}
	removed := decodeWizardJSON(t, out)
	if removed.Outcome != "completed" {
		t.Fatalf("uninstall without package: %+v", removed)
	}
	for _, next := range removed.NextActions {
		if next.Kind == "test-notification" || next.Kind == "request-permission" {
			t.Fatalf("uninstall offered setup action: %+v", removed.NextActions)
		}
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after uninstall: %d %s", code, out.String())
	}
	if notifyInstalled(decodeWizardJSON(t, out)) {
		t.Fatalf("notify survived uninstall without package: %s", out.String())
	}
}

func TestSetupWizardCombinedUninstallRetiresManagedHelperLastE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	envHome := t.TempDir()
	testenv.Set(t, envHome)
	canonical := filepath.Join(envHome, "fixture-config.json")
	if err := os.WriteFile(canonical, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENT_NOTIFICATIONS_CONFIG", canonical)
	env := newWizardCLIEnv(t, ctx, false)
	// Match the real Codex runtime layout: the signed bundle and portable
	// primary live under the same managed runtime root.
	env.control = filepath.Join(env.root, "retained-control")
	env.runtime = filepath.Join(env.codexHome, "claude-notifications-go")
	bundle := writeWizardPluginBundle(t)
	helper := filepath.Join(env.codexHome, "claude-notifications-go", "bin", "claude-notifications")
	body, err := os.ReadFile(env.probe)
	if err != nil {
		t.Fatal(err)
	}
	platformPrimary := filepath.Join(env.runtime, filepath.FromSlash(portable.PlatformPrimary()))
	if _, err := installruntime.Commit(ctx, installruntime.Request{
		ControlRoot: env.control, RuntimeRoot: env.runtime, Owner: "existing-installer", ConsumerID: "existing",
		Files: []installruntime.File{
			{Path: helper, Data: append(append([]byte(nil), body...), []byte(installruntime.WriterProtocolMarker)...), Mode: 0700},
			{Path: platformPrimary, Data: append(append([]byte(nil), body...), []byte(installruntime.WriterProtocolMarker)...), Mode: 0700},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "bin", "claude-notifications"), append(body, []byte(installruntime.WriterProtocolMarker)...), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, filepath.FromSlash(portable.PlatformPrimary())), append(body, []byte(installruntime.WriterProtocolMarker)...), 0700); err != nil {
		t.Fatal(err)
	}
	shared := []string{
		"--agents", "codex", "--plugin-root", bundle, "--package", env.pkg,
		"--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome,
		"--client-executable", env.probe, "--helper", helper, "--scope-root", env.scope,
	}
	var out, stderr bytes.Buffer
	install := append([]string{"--action", "install", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, &stderr, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install: %d %s %s", code, out.String(), stderr.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("install result: %+v", got)
	}
	snap, err := installruntime.ReadInstalledSnapshot(env.control)
	if err != nil {
		t.Fatal(err)
	}
	gen := snap.Ledger.Generation
	if _, err := installruntime.Commit(ctx, installruntime.Request{
		ControlRoot: env.control, RuntimeRoot: env.runtime, Owner: "existing-installer",
		ConsumerID: "existing", RemoveConsumer: true, ExpectedGeneration: &gen,
	}); err != nil {
		t.Fatalf("remove fixture consumer: %v", err)
	}
	out.Reset()
	stderr.Reset()
	uninstall := append([]string{"--action", "uninstall", "--yes", "--json", "--external-uninstalled"}, shared...)
	if code := executeSetupWizardWith(ctx, uninstall, &out, &stderr, strings.NewReader(""), false); code != 0 {
		t.Fatalf("uninstall: %d %s %s", code, out.String(), stderr.String())
	}
	removed := decodeWizardJSON(t, out)
	if removed.Outcome != "completed" {
		t.Fatalf("uninstall result: %+v", removed)
	}
	if i, j := strings.Index(stderr.String(), "phase agent-notify"), strings.Index(stderr.String(), "phase hooks"); i < 0 || j < 0 || i > j {
		t.Fatalf("portable removal must precede hooks: %s", stderr.String())
	}
	snap, err = installruntime.ReadInstalledSnapshot(env.control)
	if err != nil || snap.Ledger.PendingMutation != nil {
		t.Fatalf("uninstall left pending intent: %+v %v", snap.Ledger.PendingMutation, err)
	}
	if _, err := os.Stat(helper); !os.IsNotExist(err) {
		t.Fatalf("final consumer removal retained helper: %v", err)
	}
	if len(snap.Ledger.Consumers) != 0 || !removed.DataRetained {
		t.Fatalf("uninstall did not leave a retained-only installation: %+v", removed)
	}
	out.Reset()
	stderr.Reset()
	if code := executeSetupWizardWith(ctx, install, &out, &stderr, strings.NewReader(""), false); code != 0 {
		t.Fatalf("retained-only reinstall: %d %s %s", code, out.String(), stderr.String())
	}
	reinstalled := decodeWizardJSON(t, out)
	if reinstalled.Outcome != "completed" || reinstalled.InstallationID != removed.InstallationID {
		t.Fatalf("retained-only reinstall lost installation: %+v", reinstalled)
	}
	snap, err = installruntime.ReadInstalledSnapshot(env.control)
	if err != nil || len(snap.Ledger.Consumers) == 0 || snap.Ledger.PendingMutation != nil {
		t.Fatalf("retained-only reinstall left invalid ledger: %+v %v", snap.Ledger, err)
	}
}

func TestSetupWizardTTYExistingOmitsActionE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	shared := []string{
		"--agents", "codex", "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome,
		"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	var out bytes.Buffer
	install := append([]string{"--action", "install", "--hooks", "false", "--package", env.pkg, "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("install result: %+v", got)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, shared, &out, io.Discard, strings.NewReader("1\n"), true); code != 0 {
		t.Fatalf("existing inspect: %d %s", code, out.String())
	}
	if !strings.Contains(out.String(), "Existing agent-notify") {
		t.Fatalf("existing action not offered: %s", out.String())
	}
	if !strings.Contains(out.String(), "Codex - notification tool and skill: installed") {
		t.Fatalf("existing inspect missed notify: %s", out.String())
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, shared, &out, io.Discard, strings.NewReader("3\n2\nn\n"), true); code != 0 || !strings.Contains(out.String(), "cancelled") {
		t.Fatalf("existing uninstall cancel: %d %s", code, out.String())
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, shared, &out, io.Discard, strings.NewReader("4\nn\n"), true); code != 0 || !strings.Contains(out.String(), "cancelled") {
		t.Fatalf("existing update cancel: %d %s", code, out.String())
	}
	out.Reset()
	inspect := append([]string{"--action", "inspect", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after cancels: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	found := false
	for _, target := range view.Targets {
		if target.Unit == "agent-notify" && target.Outcome == "installed" {
			found = true
		}
	}
	if view.Outcome != "completed" || !found {
		t.Fatalf("cancels mutated install: %+v", view)
	}
}

func TestSetupWizardPendingIntentConflictE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	shared := []string{
		"--agents", "codex", "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome,
		"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	var out bytes.Buffer
	install := append([]string{"--action", "install", "--hooks", "false", "--package", env.pkg, "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install: %d %s", code, out.String())
	}
	installed := decodeWizardJSON(t, out)
	if installed.Outcome != "completed" {
		t.Fatalf("install result: %+v", installed)
	}
	plantWizardCLIPendingInstall(t, ctx, env.control, env.runtime, installed.Generation)
	out.Reset()
	uninstall := append([]string{"--action", "uninstall", "--yes", "--json", "--external-uninstalled"}, shared...)
	if code := executeSetupWizardWith(ctx, uninstall, &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("pending uninstall exit: %d %s", code, out.String())
	}
	conflict := decodeWizardJSON(t, out)
	if conflict.Outcome != "conflict" || conflict.Reason != "pending_intent_conflict" {
		t.Fatalf("pending uninstall: %+v", conflict)
	}
	joined := strings.Join(conflict.Command, " ")
	if !strings.Contains(joined, "--action install") || !strings.Contains(joined, "--agents codex") {
		t.Fatalf("retry dropped pending install: %v", conflict.Command)
	}
	if strings.Contains(joined, "--action uninstall") {
		t.Fatalf("repair-style mutation replaced pending install: %v", conflict.Command)
	}
	out.Reset()
	repair := append([]string{"--action", "repair", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, repair, &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("pending repair exit: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "conflict" || got.Reason != "pending_intent_conflict" {
		t.Fatalf("repair replaced pending install: %+v", got)
	}
	out.Reset()
	inspect := append([]string{"--action", "inspect", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect during pending: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	found, resume := false, false
	for _, target := range view.Targets {
		if target.Unit == "agent-notify" && target.Outcome == "installed" {
			found = true
		}
	}
	for _, next := range view.NextActions {
		if next.Kind == "resume" {
			resume = true
			if !strings.Contains(strings.Join(next.Command, " "), "--action install") {
				t.Fatalf("inspect resume dropped install: %+v", next)
			}
		}
	}
	if !found || !resume {
		t.Fatalf("inspect during pending: %+v", view)
	}
}

func TestSetupWizardSecondClientDifferentDigestE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	shared := []string{
		"--hooks", "false", "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome, "--claude-config", env.claudeConfig,
		"--claude-executable", env.probe, "--codex-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	notify := func(result setupwizard.Result) map[string]string {
		out := map[string]string{}
		for _, target := range result.Targets {
			if target.Unit == "agent-notify" {
				out[target.Client] = target.Outcome
			}
		}
		return out
	}
	binding := func(result setupwizard.Result, client string) string {
		for _, target := range result.Targets {
			if target.Unit == "agent-notify" && target.Client == client {
				return target.Reason
			}
		}
		return ""
	}
	var out bytes.Buffer
	claudeFlags := append([]string{"--action", "install", "--agents", "claude", "--package", env.pkg, "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, claudeFlags, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install claude: %d %s", code, out.String())
	}
	claude := decodeWizardJSON(t, out)
	if claude.Outcome != "completed" {
		t.Fatalf("install claude result: %+v", claude)
	}
	claudeBinding := binding(claude, "claude")
	if claudeBinding == "" {
		t.Fatalf("missing claude binding: %+v", claude.Targets)
	}
	other := filepath.Join(env.root, "other-package")
	writeWizardPackage(t, other, env.probe)
	if err := os.WriteFile(filepath.Join(other, "skills", "agent-notifications", "SKILL.md"), []byte("---\nname: agent-notifications\ndescription: Revised\n---\n"), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	ttyMismatch := append([]string{"--action", "install", "--agents", "codex", "--package", other}, shared...)
	if code := executeSetupWizardWith(ctx, ttyMismatch, &out, io.Discard, strings.NewReader(""), true); code != 1 {
		t.Fatalf("tty mismatch exit: %d %s", code, out.String())
	}
	if !strings.Contains(out.String(), "required-update=claude") || !strings.Contains(out.String(), "phases=1-update:claude;2-add:codex") {
		t.Fatalf("tty mismatch hid two phases: %s", out.String())
	}
	if !strings.Contains(out.String(), "Setup incomplete:") || !strings.Contains(out.String(), "Inspect setup status before retrying") {
		t.Fatalf("tty mismatch hid inspection guidance: %s", out.String())
	}
	out.Reset()
	mismatch := append([]string{"--action", "install", "--agents", "codex", "--package", other, "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, mismatch, &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("mismatch exit: %d %s", code, out.String())
	}
	blocked := decodeWizardJSON(t, out)
	if blocked.Outcome != "incomplete" || blocked.Reason != "update_required" {
		t.Fatalf("mismatch: %+v", blocked)
	}
	if len(blocked.NextActions) != 2 || blocked.NextActions[0].Kind != "update" || blocked.NextActions[1].Kind != "install" {
		t.Fatalf("mismatch next: %+v", blocked.NextActions)
	}
	if !strings.Contains(strings.Join(blocked.NextActions[0].Command, " "), "--agents claude") {
		t.Fatalf("update command missed live client: %v", blocked.NextActions[0].Command)
	}
	if !strings.Contains(strings.Join(blocked.NextActions[1].Command, " "), "--agents codex") {
		t.Fatalf("add command missed new client: %v", blocked.NextActions[1].Command)
	}
	out.Reset()
	inspect := append([]string{"--action", "inspect", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after mismatch: %d %s", code, out.String())
	}
	afterMismatch := notify(decodeWizardJSON(t, out))
	if afterMismatch["claude"] != "installed" || afterMismatch["codex"] == "installed" {
		t.Fatalf("mismatch mutated bindings: %+v", afterMismatch)
	}
	out.Reset()
	add := append([]string{"--action", "install", "--agents", "codex", "--package", env.pkg, "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, add, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("add same digest: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" || got.InstallationID != claude.InstallationID {
		t.Fatalf("add same digest: %+v", got)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after add: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	both := notify(view)
	if both["claude"] != "installed" || both["codex"] != "installed" {
		t.Fatalf("inspect after add: %+v", view.Targets)
	}
	if binding(view, "claude") != claudeBinding {
		t.Fatalf("claude binding revised: %s vs %s", claudeBinding, binding(view, "claude"))
	}
}

func TestSetupWizardTwoPhaseUpdateThenAddE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	shared := []string{
		"--hooks", "false", "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome, "--claude-config", env.claudeConfig,
		"--claude-executable", env.probe, "--codex-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	notify := func(result setupwizard.Result) map[string]string {
		out := map[string]string{}
		for _, target := range result.Targets {
			if target.Unit == "agent-notify" {
				out[target.Client] = target.Outcome
			}
		}
		return out
	}
	binding := func(result setupwizard.Result, client string) string {
		for _, target := range result.Targets {
			if target.Unit == "agent-notify" && target.Client == client {
				return target.Reason
			}
		}
		return ""
	}
	var out bytes.Buffer
	claudeFlags := append([]string{"--action", "install", "--agents", "claude", "--package", env.pkg, "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, claudeFlags, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install claude: %d %s", code, out.String())
	}
	claude := decodeWizardJSON(t, out)
	if claude.Outcome != "completed" {
		t.Fatalf("install claude result: %+v", claude)
	}
	claudeBinding := binding(claude, "claude")
	if claudeBinding == "" {
		t.Fatalf("missing claude binding: %+v", claude.Targets)
	}
	other := filepath.Join(env.root, "other-package")
	writeWizardPackage(t, other, env.probe)
	if err := os.WriteFile(filepath.Join(other, "skills", "agent-notifications", "SKILL.md"), []byte("---\nname: agent-notifications\ndescription: Revised\n---\n"), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	mismatch := append([]string{"--action", "install", "--agents", "codex", "--package", other, "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, mismatch, &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("mismatch exit: %d %s", code, out.String())
	}
	blocked := decodeWizardJSON(t, out)
	if blocked.Outcome != "incomplete" || blocked.Reason != "update_required" {
		t.Fatalf("mismatch: %+v", blocked)
	}
	if len(blocked.NextActions) != 2 || blocked.NextActions[0].Kind != "update" || blocked.NextActions[1].Kind != "install" {
		t.Fatalf("mismatch next: %+v", blocked.NextActions)
	}
	out.Reset()
	updateArgs := wizardCommandArgs(t, blocked.NextActions[0].Command)
	if code := executeSetupWizardWith(ctx, updateArgs, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("phase 1 update: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("phase 1 update result: %+v", got)
	}
	out.Reset()
	addArgs := wizardCommandArgs(t, blocked.NextActions[1].Command)
	if code := executeSetupWizardWith(ctx, addArgs, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("phase 2 add: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" || got.InstallationID != claude.InstallationID {
		t.Fatalf("phase 2 add result: %+v", got)
	}
	out.Reset()
	inspect := append([]string{"--action", "inspect", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after two-phase: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	both := notify(view)
	if both["claude"] != "installed" || both["codex"] != "installed" {
		t.Fatalf("inspect after two-phase: %+v", view.Targets)
	}
	if binding(view, "claude") != claudeBinding {
		t.Fatalf("claude binding revised: %s vs %s", claudeBinding, binding(view, "claude"))
	}
}

func TestSetupWizardMixedUninstallHoldsClaudeE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	shared := []string{
		"--hooks", "false", "--package", env.pkg, "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome, "--claude-config", env.claudeConfig,
		"--claude-executable", env.probe, "--codex-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	notify := func(result setupwizard.Result) map[string]string {
		out := map[string]string{}
		for _, target := range result.Targets {
			if target.Unit == "agent-notify" {
				out[target.Client] = target.Outcome
			}
		}
		return out
	}
	var out bytes.Buffer
	install := append([]string{"--action", "install", "--agents", "claude,codex", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install both: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("install both: %+v", got)
	}
	externalRemove := testenv.BlockCodexFixtureRemoval(t, env.codexHome)
	out.Reset()
	hold := append([]string{"--action", "uninstall", "--agents", "claude,codex", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, hold, &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("hold exit: %d %s", code, out.String())
	}
	held := decodeWizardJSON(t, out)
	if held.Outcome != "incomplete" || held.Reason != "external_uninstall_required" {
		t.Fatalf("hold: %+v", held)
	}
	for _, target := range held.Targets {
		if target.Client == "claude" && target.Unit == "agent-notify" && target.Outcome == "completed" {
			t.Fatalf("Claude removed before Codex attestation: %+v", held.Targets)
		}
	}
	joined := strings.Join(held.Command, " ")
	if !strings.Contains(joined, "claude") || !strings.Contains(joined, "codex") || !strings.Contains(joined, "--external-uninstalled") {
		t.Fatalf("retry omitted mixed uninstall: %v", held.Command)
	}
	out.Reset()
	inspect := append([]string{"--action", "inspect", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect hold: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	both := notify(view)
	if both["claude"] != "installed" || both["codex"] != "installed" {
		t.Fatalf("hold revoked a sibling: %+v", view.Targets)
	}
	found := false
	for _, next := range view.NextActions {
		if next.Kind == "test-notification" {
			t.Fatalf("inspect offered delivery while uninstall is pending: %+v", view.NextActions)
		}
		if next.Kind != "external-uninstall" {
			continue
		}
		found = true
		cmd := strings.Join(next.Command, " ")
		if !strings.Contains(cmd, "claude") || !strings.Contains(cmd, "codex") || !strings.Contains(cmd, "--external-uninstalled") {
			t.Fatalf("inspect resume omitted mixed uninstall: %v", next.Command)
		}
	}
	if !found {
		t.Fatalf("inspect omitted pending uninstall: %+v", view.NextActions)
	}
	externalRemove(ctx, env.probe)
	out.Reset()
	resume := []string{
		"--action", "uninstall", "--json", "--external-uninstalled",
		"--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--helper", env.probe,
		"--claude-executable", env.probe, "--codex-executable", env.probe,
	}
	if code := executeSetupWizardWith(ctx, resume, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("attested resume: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("attested resume: %+v", got)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after attested uninstall: %d %s", code, out.String())
	}
	after := notify(decodeWizardJSON(t, out))
	if after["claude"] == "installed" || after["codex"] == "installed" {
		t.Fatalf("attested uninstall left bindings: %+v", after)
	}
}

func TestSetupWizardResumeOmitsAgentsFromPendingE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	snap, err := installruntime.ReadInstalledSnapshot(env.control)
	if err != nil {
		t.Fatal(err)
	}
	plantWizardCLIPendingIntent(t, ctx, env.control, env.runtime, snap.Ledger.Generation, portablesetup.Intent{
		Version: 1, SetupIntentID: "pending-install-intent", Action: "install", Stage: "retire-direct",
		ExpectedGeneration: snap.Ledger.Generation, SourceRevision: "1.42.0",
		Targets: []portablesetup.IntentTarget{{
			Client: "codex", Profile: env.codexHome, Units: []string{"direct-mcp"},
		}},
	})
	t.Setenv("CODEX_HOME", filepath.Join(env.root, "later-env-codex"))
	var out bytes.Buffer
	resume := []string{
		"--action", "install", "--package", env.pkg, "--json",
		"--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--client-executable", env.probe,
		"--helper", env.probe, "--scope-root", env.scope,
	}
	if code := executeSetupWizardWith(ctx, resume, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("resume omitted agents: %d %s", code, out.String())
	}
	installed := decodeWizardJSON(t, out)
	if installed.Outcome == "cancelled" || installed.Reason == "empty_selection" {
		t.Fatalf("did not restore pending agents: %+v", installed)
	}
	if installed.Reason == "noninteractive_requires_yes" {
		t.Fatalf("matching pending intent still required --yes: %+v", installed)
	}
	if installed.Reason == "pending_intent_conflict" {
		t.Fatalf("compiled consumer version treated as explicit: %+v", installed)
	}
	if installed.Outcome != "completed" {
		t.Fatalf("resume omitted agents: %+v", installed)
	}
	out.Reset()
	inspect := []string{"--action", "inspect", "--json", "--control-root", env.control, "--runtime-root", env.runtime, "--helper", env.probe}
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after resume: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	found := false
	for _, target := range view.Targets {
		if target.Client == "codex" && target.Unit == "agent-notify" && target.Outcome == "installed" && target.Profile == env.codexHome {
			found = true
		}
	}
	if !found {
		t.Fatalf("resume missed restored profile: %+v", view.Targets)
	}
}

func TestSetupWizardUninstallExplicitFalsePreservesNotifyE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	envHome := t.TempDir()
	testenv.Set(t, envHome)
	canonical := filepath.Join(envHome, "fixture-config.json")
	if err := os.WriteFile(canonical, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENT_NOTIFICATIONS_CONFIG", canonical)
	env := newWizardCLIEnv(t, ctx, false)
	bundle := writeWizardPluginBundle(t)
	shared := []string{
		"--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome,
		"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	var out bytes.Buffer
	install := append([]string{
		"--action", "install", "--agents", "codex", "--hooks", "true", "--agent-notify", "true",
		"--package", env.pkg, "--plugin-root", bundle, "--yes", "--json",
	}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install both units: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("install both units: %+v", got)
	}
	out.Reset()
	uninstall := append([]string{"--action", "uninstall", "--agents", "codex", "--agent-notify", "false", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, uninstall, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("uninstall hooks only: %d %s", code, out.String())
	}
	removed := decodeWizardJSON(t, out)
	if removed.Outcome != "completed" {
		t.Fatalf("uninstall hooks only: %+v", removed)
	}
	out.Reset()
	inspect := append([]string{"--action", "inspect", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after hooks-only uninstall: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	var hooksInstalled, notifyInstalled bool
	for _, target := range view.Targets {
		if target.Unit == "hooks" && target.Outcome == "installed" {
			hooksInstalled = true
		}
		if target.Unit == "agent-notify" && target.Outcome == "installed" {
			notifyInstalled = true
		}
	}
	if hooksInstalled || !notifyInstalled {
		t.Fatalf("explicit false did not keep notify: %+v", view.Targets)
	}
}

func TestSetupWizardUninstallNotifyOnlyKeepsHooksE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	envHome := t.TempDir()
	testenv.Set(t, envHome)
	canonical := filepath.Join(envHome, "fixture-config.json")
	if err := os.WriteFile(canonical, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENT_NOTIFICATIONS_CONFIG", canonical)
	env := newWizardCLIEnv(t, ctx, false)
	bundle := writeWizardPluginBundle(t)
	shared := []string{
		"--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome,
		"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	var out, stderr bytes.Buffer
	install := append([]string{
		"--action", "install", "--agents", "codex", "--hooks", "true", "--agent-notify", "true",
		"--package", env.pkg, "--plugin-root", bundle, "--yes", "--json",
	}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install both units: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("install both units: %+v", got)
	}
	out.Reset()
	uninstall := append([]string{
		"--action", "uninstall", "--agents", "codex", "--hooks", "false", "--agent-notify", "true",
		"--yes", "--json", "--external-uninstalled",
	}, shared...)
	if code := executeSetupWizardWith(ctx, uninstall, &out, &stderr, strings.NewReader(""), false); code != 0 {
		t.Fatalf("uninstall notify-only: %d %s", code, out.String())
	}
	removed := decodeWizardJSON(t, out)
	if removed.Outcome != "completed" {
		t.Fatalf("uninstall notify-only: %+v", removed)
	}
	if strings.Contains(stderr.String(), "phase prepare") {
		t.Fatalf("notify-only uninstall acquired a package: %s", stderr.String())
	}
	for _, next := range removed.NextActions {
		if next.Kind == "test-notification" || next.Kind == "request-permission" {
			t.Fatalf("uninstall offered setup action: %+v", removed.NextActions)
		}
	}
	out.Reset()
	inspect := append([]string{"--action", "inspect", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after notify-only uninstall: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	var hooksInstalled, notifyInstalled bool
	for _, target := range view.Targets {
		if target.Unit == "hooks" && target.Outcome == "installed" {
			hooksInstalled = true
		}
		if target.Unit == "agent-notify" && target.Outcome == "installed" {
			notifyInstalled = true
		}
	}
	if !hooksInstalled || notifyInstalled {
		t.Fatalf("notify-only uninstall dropped hooks or kept notify: %+v", view.Targets)
	}
}

func TestSetupWizardUpdateOneClientKeepsSiblingE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	shared := []string{
		"--hooks", "false", "--package", env.pkg, "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome, "--claude-config", env.claudeConfig,
		"--claude-executable", env.probe, "--codex-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	notify := func(result setupwizard.Result) map[string]string {
		out := map[string]string{}
		for _, target := range result.Targets {
			if target.Unit == "agent-notify" {
				out[target.Client] = target.Outcome
			}
		}
		return out
	}
	var out bytes.Buffer
	install := append([]string{"--action", "install", "--agents", "claude,codex", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install both: %d %s", code, out.String())
	}
	installed := decodeWizardJSON(t, out)
	if installed.Outcome != "completed" {
		t.Fatalf("install both: %+v", installed)
	}
	if err := os.WriteFile(filepath.Join(env.pkg, "plugin.json"), []byte(`{"$schema":"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json","name":"agent-notify","version":"1.0.1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	update := append([]string{"--action", "update", "--agents", "codex", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, update, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("update codex: %d %s", code, out.String())
	}
	updated := decodeWizardJSON(t, out)
	if updated.Outcome != "completed" || updated.InstallationID != installed.InstallationID {
		t.Fatalf("update codex: %+v", updated)
	}
	out.Reset()
	inspect := append([]string{"--action", "inspect", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after update: %d %s", code, out.String())
	}
	both := notify(decodeWizardJSON(t, out))
	if both["claude"] != "installed" || both["codex"] != "installed" {
		t.Fatalf("sibling lost after one-client update: %+v", both)
	}
}

func TestSetupWizardUpdateOneClientMissingSiblingProfileE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	shared := []string{
		"--hooks", "false", "--package", env.pkg, "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome, "--claude-config", env.claudeConfig,
		"--claude-executable", env.probe, "--codex-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	var out bytes.Buffer
	install := append([]string{"--action", "install", "--agents", "claude,codex", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install both: %d %s", code, out.String())
	}
	installed := decodeWizardJSON(t, out)
	if installed.Outcome != "completed" {
		t.Fatalf("install both: %+v", installed)
	}
	removed := 0
	if err := filepath.Walk(filepath.Join(env.root, "uap", "plugin-data"), func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() || info.Name() != uapinstaller.LiveProfilesFile {
			return err
		}
		if rmErr := os.Remove(path); rmErr != nil {
			return rmErr
		}
		removed++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if removed == 0 {
		t.Fatal("live-profiles.json was not written")
	}
	if err := os.WriteFile(filepath.Join(env.pkg, "plugin.json"), []byte(`{"$schema":"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json","name":"agent-notify","version":"1.0.1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	update := append([]string{"--action", "update", "--agents", "codex", "--yes", "--json"}, shared...)
	code := executeSetupWizardWith(ctx, update, &out, io.Discard, strings.NewReader(""), false)
	got := decodeWizardJSON(t, out)
	if code == 0 || got.Reason != "sibling_compatibility_unavailable" {
		t.Fatalf("missing sibling profile: code=%d %+v %s", code, got, out.String())
	}
	if len(got.NextActions) != 1 || got.NextActions[0].Kind != "update" || strings.Join(got.NextActions[0].Agents, ",") != "claude,codex" {
		t.Fatalf("retry: %+v", got.NextActions)
	}
	out.Reset()
	inspect := append([]string{"--action", "inspect", "--json"}, shared...)
	if inspectCode := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); inspectCode != 0 {
		t.Fatalf("inspect: %d %s", inspectCode, out.String())
	}
	both := map[string]string{}
	for _, target := range decodeWizardJSON(t, out).Targets {
		if target.Unit == "agent-notify" {
			both[target.Client] = target.Outcome
		}
	}
	if both["claude"] != "installed" || both["codex"] != "installed" {
		t.Fatalf("refused update dropped a client: %+v", both)
	}
}

func TestSetupWizardUpdateRepairRemoveBothLiveClientsE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	shared := []string{
		"--hooks", "false", "--package", env.pkg, "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome, "--claude-config", env.claudeConfig,
		"--claude-executable", env.probe, "--codex-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	notify := func(result setupwizard.Result) map[string]string {
		out := map[string]string{}
		for _, target := range result.Targets {
			if target.Unit == "agent-notify" {
				out[target.Client] = target.Outcome
			}
		}
		return out
	}
	run := func(t *testing.T, name string, args []string) setupwizard.Result {
		t.Helper()
		var out bytes.Buffer
		if code := executeSetupWizardWith(ctx, args, &out, io.Discard, strings.NewReader(""), false); code != 0 {
			t.Fatalf("%s: %d %s", name, code, out.String())
		}
		got := decodeWizardJSON(t, out)
		if got.Outcome != "completed" {
			t.Fatalf("%s: %+v", name, got)
		}
		return got
	}
	installed := run(t, "install both", append([]string{"--action", "install", "--agents", "claude,codex", "--yes", "--json"}, shared...))
	repeat := run(t, "repeat install both", append([]string{"--action", "install", "--agents", "claude,codex", "--yes", "--json"}, shared...))
	if repeat.InstallationID != installed.InstallationID {
		t.Fatalf("repeat install changed installation: install=%s repeat=%s", installed.InstallationID, repeat.InstallationID)
	}
	if err := os.WriteFile(filepath.Join(env.pkg, "plugin.json"), []byte(`{"$schema":"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json","name":"agent-notify","version":"1.0.1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	updated := run(t, "update both", append([]string{"--action", "update", "--agents", "claude,codex", "--yes", "--json"}, shared...))
	if updated.InstallationID != installed.InstallationID {
		t.Fatalf("update changed installation: install=%s update=%s", installed.InstallationID, updated.InstallationID)
	}
	repaired := run(t, "repair both", append([]string{"--action", "repair", "--agents", "claude,codex", "--yes", "--json"}, shared...))
	if repaired.InstallationID != installed.InstallationID {
		t.Fatalf("repair changed installation: install=%s repair=%s", installed.InstallationID, repaired.InstallationID)
	}
	var out bytes.Buffer
	inspect := append([]string{"--action", "inspect", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect: %d %s", code, out.String())
	}
	both := notify(decodeWizardJSON(t, out))
	if both["claude"] != "installed" || both["codex"] != "installed" {
		t.Fatalf("group update/repair lost a client: %+v", both)
	}
	removed := run(t, "remove both", append([]string{"--action", "uninstall", "--agents", "claude,codex", "--yes", "--json", "--external-uninstalled"}, shared...))
	if removed.InstallationID != "" && removed.InstallationID != installed.InstallationID {
		t.Fatalf("remove changed installation: %+v", removed)
	}
	absent := notify(removed)
	if absent["claude"] != "completed" || absent["codex"] != "completed" {
		t.Fatalf("group remove targets: %+v", removed.Targets)
	}
}

func TestSetupWizardInspectAfterGroupInstallE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	shared := []string{
		"--hooks", "false", "--package", env.pkg, "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome, "--claude-config", env.claudeConfig,
		"--claude-executable", env.probe, "--codex-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	var out bytes.Buffer
	install := append([]string{"--action", "install", "--agents", "claude,codex", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install both: %d %s", code, out.String())
	}
	installed := decodeWizardJSON(t, out)
	if installed.Outcome != "completed" {
		t.Fatalf("install both: %+v", installed)
	}
	statePath := filepath.Join(env.root, "uap", "state", "state-v2.json")
	before, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	inspect := append([]string{"--action", "inspect", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect: %d %s", code, out.String())
	}
	after, err := os.ReadFile(statePath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("inspect mutated UAP state")
	}
	view := decodeWizardJSON(t, out)
	if view.Outcome != "completed" {
		t.Fatalf("inspect: %+v", view)
	}
	saw := map[string]setupwizard.TargetResult{}
	for _, target := range view.Targets {
		if target.Unit == "agent-notify" {
			saw[target.Client] = target
		}
	}
	if saw["claude"].Outcome != "installed" || saw["claude"].Profile != env.claudeConfig || saw["claude"].TreeDigest == "" {
		t.Fatalf("claude inspect: %+v", saw["claude"])
	}
	if saw["codex"].Outcome != "installed" || saw["codex"].Profile != env.codexHome || saw["codex"].TreeDigest == "" {
		t.Fatalf("codex inspect: %+v", saw["codex"])
	}
}

func TestSetupWizardInspectPendingJournalE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	plantWizardCLIPendingJournal(t, env.control)
	var out bytes.Buffer
	inspect := []string{
		"--action", "inspect", "--json", "--control-root", env.control,
		"--runtime-root", env.runtime, "--helper", env.probe,
	}
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("pending journal inspect exit: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	if view.Outcome != "incomplete" || view.Reason != "recovery_required" {
		t.Fatalf("pending journal inspect: %+v", view)
	}
	found := false
	for _, next := range view.NextActions {
		if next.Kind == "recover" && strings.Contains(next.Reason, "wizard-pending-op") {
			found = true
		}
	}
	if !found {
		t.Fatalf("inspect omitted recover action: %+v", view.NextActions)
	}
}

// An unreadable journal is a failed inspection, distinct from a successfully
// reported recovery requirement. The JSON report remains available either way.
func TestSetupWizardInspectMalformedJournalE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	plantWizardCLIPendingJournal(t, env.control)
	path := filepath.Join(filepath.Dir(env.control), "uap", "state", "operations", "wizard-pending-op.json")
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	args := []string{"--action", "inspect", "--agents", "codex", "--codex-home", env.codexHome, "--json", "--control-root", env.control, "--runtime-root", env.runtime, "--helper", env.probe}
	if code := executeSetupWizardWith(ctx, args, &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("unreadable state reported command success: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	if view.Action != "inspect" || view.Outcome != "incomplete" || view.Reason != "recovery_required" || len(view.NextActions) == 0 || view.NextActions[0].Kind != "recover" {
		t.Fatalf("inspection failure lost its report: %+v", view)
	}
	if body, err := os.ReadFile(path); err != nil || string(body) != "{" {
		t.Fatalf("inspection changed unreadable journal: %q %v", body, err)
	}
}

func TestSetupWizardInspectPendingKernelJournalE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	plantWizardCLIKernelJournal(t, ctx, env.control, env.runtime)
	var out bytes.Buffer
	inspect := []string{
		"--action", "inspect", "--json", "--control-root", env.control,
		"--runtime-root", env.runtime, "--helper", env.probe,
	}
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("pending kernel inspect exit: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	if view.Outcome != "incomplete" || view.Reason != "recovery_required" {
		t.Fatalf("pending kernel inspect: %+v", view)
	}
	found := false
	for _, next := range view.NextActions {
		if next.Kind == "recover" && next.Reason == "kernel-journal" {
			found = true
		}
	}
	if !found {
		t.Fatalf("inspect omitted kernel recover action: %+v", view.NextActions)
	}
	if _, err := os.Lstat(filepath.Join(env.control, "transaction.json")); err != nil {
		t.Fatalf("inspect recovered kernel journal: %v", err)
	}
}

func TestSetupWizardInstallRecoversPendingJournalE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	plantWizardCLIPendingJournal(t, env.control)
	var out bytes.Buffer
	install := []string{
		"--action", "install", "--agents", "codex", "--hooks", "false", "--yes", "--json",
		"--package", env.pkg, "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome,
		"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install recover: %d %s", code, out.String())
	}
	installed := decodeWizardJSON(t, out)
	if installed.Outcome != "completed" {
		t.Fatalf("install recover: %+v", installed)
	}
	journal := filepath.Join(filepath.Dir(env.control), "uap", "state", "operations", "wizard-pending-op.json")
	if _, err := os.Lstat(journal); !os.IsNotExist(err) {
		t.Fatalf("install left pending journal: %v", err)
	}
	out.Reset()
	inspect := []string{
		"--action", "inspect", "--json", "--control-root", env.control,
		"--runtime-root", env.runtime, "--helper", env.probe,
	}
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after recover: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	if view.Outcome == "incomplete" && view.Reason == "recovery_required" {
		t.Fatalf("inspect still recovery_required: %+v", view)
	}
	found := false
	for _, target := range view.Targets {
		if target.Unit == "agent-notify" && target.Client == "codex" && target.Outcome == "installed" {
			found = true
		}
	}
	if !found {
		t.Fatalf("inspect after recover missed install: %+v", view.Targets)
	}
}

func TestSetupWizardUninstallRecoversPendingJournalE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	flags := func(action string, extra ...string) []string {
		args := []string{
			"--action", action, "--agents", "codex", "--hooks", "false",
			"--package", env.pkg, "--control-root", env.control, "--runtime-root", env.runtime,
			"--global-config", env.global, "--codex-home", env.codexHome,
			"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
		}
		return append(args, extra...)
	}
	var out bytes.Buffer
	if code := executeSetupWizardWith(ctx, flags("install", "--yes", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("install: %+v", got)
	}
	plantWizardCLIPendingJournal(t, env.control)
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags("uninstall", "--yes", "--json", "--external-uninstalled"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("uninstall recover: %d %s", code, out.String())
	}
	removed := decodeWizardJSON(t, out)
	if removed.Outcome != "completed" {
		t.Fatalf("uninstall recover: %+v", removed)
	}
	journal := filepath.Join(filepath.Dir(env.control), "uap", "state", "operations", "wizard-pending-op.json")
	if _, err := os.Lstat(journal); !os.IsNotExist(err) {
		t.Fatalf("uninstall left pending journal: %v", err)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags("inspect", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after uninstall recover: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	if view.Outcome == "incomplete" && view.Reason == "recovery_required" {
		t.Fatalf("inspect still recovery_required: %+v", view)
	}
	for _, target := range view.Targets {
		if target.Unit == "agent-notify" && target.Outcome == "installed" {
			t.Fatalf("portable binding survived uninstall recover: %+v", view.Targets)
		}
	}
}

func TestSetupWizardUninstallPlanPendingJournalE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	flags := func(action string, extra ...string) []string {
		args := []string{
			"--action", action, "--agents", "codex", "--hooks", "false",
			"--package", env.pkg, "--control-root", env.control, "--runtime-root", env.runtime,
			"--global-config", env.global, "--codex-home", env.codexHome,
			"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
		}
		return append(args, extra...)
	}
	var out bytes.Buffer
	if code := executeSetupWizardWith(ctx, flags("install", "--yes", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("install: %+v", got)
	}
	plantWizardCLIPendingJournal(t, env.control)
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags("uninstall"), &out, io.Discard, strings.NewReader("n\n"), true); code != 0 || !strings.Contains(out.String(), "cancelled") {
		t.Fatalf("uninstall plan cancel: %d %s", code, out.String())
	}
	if !strings.Contains(out.String(), "recovery-pending=wizard-pending-op") {
		t.Fatalf("uninstall plan omitted recovery: %s", out.String())
	}
	journal := filepath.Join(filepath.Dir(env.control), "uap", "state", "operations", "wizard-pending-op.json")
	if _, err := os.Lstat(journal); err != nil {
		t.Fatalf("uninstall plan recovered journal: %v", err)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags("inspect", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after uninstall plan: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	found := false
	for _, target := range view.Targets {
		if target.Unit == "agent-notify" && target.Outcome == "installed" {
			found = true
		}
	}
	if !found {
		t.Fatalf("uninstall plan dropped binding: %+v", view.Targets)
	}
}

func TestSetupWizardRepairDifferentDigestRequiresUpdateE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	flags := func(action string, extra ...string) []string {
		args := []string{
			"--action", action, "--agents", "codex", "--hooks", "false",
			"--package", env.pkg, "--control-root", env.control, "--runtime-root", env.runtime,
			"--global-config", env.global, "--codex-home", env.codexHome,
			"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
		}
		return append(args, extra...)
	}
	var out bytes.Buffer
	if code := executeSetupWizardWith(ctx, flags("install", "--yes", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("install: %+v", got)
	}
	if err := os.WriteFile(filepath.Join(env.pkg, "plugin.json"), []byte(`{"$schema":"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json","name":"agent-notify","version":"1.0.1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags("repair", "--yes", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("repair exit: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "incomplete" || got.Reason != "update_required" {
		t.Fatalf("repair rewrote revision: %+v", got)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags("inspect", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after refused repair: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	found := false
	for _, target := range view.Targets {
		if target.Unit == "agent-notify" && target.Outcome == "installed" {
			found = true
		}
	}
	if !found {
		t.Fatalf("refused repair dropped binding: %+v", view.Targets)
	}
}

func TestSetupWizardRepairMixedRevisionsKeepsSiblingE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env, _, shared := prepareMixedRevisionWizardCLI(t, ctx)
	claudeBefore := wizardCLIBinding(t, ctx, env.root, "claude")
	codexBefore := wizardCLIBinding(t, ctx, env.root, "codex")
	before := inspectWizardCLI(t, ctx, shared)
	claudeDigest := wizardCLINotifyDigest(before, "claude")
	codexDigest := wizardCLINotifyDigest(before, "codex")
	if claudeDigest == "" || claudeDigest == codexDigest {
		t.Fatalf("inspect collapsed mixed revisions: %+v", before.Targets)
	}
	var out bytes.Buffer
	repair := append([]string{"--action", "repair", "--agents", "claude,codex", "--package", env.pkg, "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, repair, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("mixed repair: %d %s", code, out.String())
	}
	got := decodeWizardJSON(t, out)
	if got.Outcome != "completed" && got.Outcome != "unchanged" {
		t.Fatalf("mixed repair: %+v", got)
	}
	if wizardCLINotifyDigest(got, "claude") != claudeDigest || wizardCLINotifyDigest(got, "codex") != codexDigest {
		t.Fatalf("mixed repair result collapsed digests: %+v inspect claude=%s codex=%s", got.Targets, claudeDigest, codexDigest)
	}
	claudeAfter := wizardCLIBinding(t, ctx, env.root, "claude")
	codexAfter := wizardCLIBinding(t, ctx, env.root, "codex")
	if claudeAfter.BindingID != claudeBefore.BindingID || claudeAfter.TargetPath != claudeBefore.TargetPath {
		t.Fatalf("mixed repair rewrote claude: before=%+v after=%+v", claudeBefore, claudeAfter)
	}
	if codexAfter.BindingID != codexBefore.BindingID || codexAfter.TargetPath != codexBefore.TargetPath {
		t.Fatalf("mixed repair rewrote codex: before=%+v after=%+v", codexBefore, codexAfter)
	}
	view := inspectWizardCLI(t, ctx, shared)
	if wizardCLINotifyDigest(view, "claude") != claudeDigest || wizardCLINotifyDigest(view, "codex") != codexDigest {
		t.Fatalf("mixed repair rewrote digests: before claude=%s codex=%s after %+v", claudeDigest, codexDigest, view.Targets)
	}
}

func TestSetupWizardRepairMixedRematerializesDeletedSiblingE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env, _, shared := prepareMixedRevisionWizardCLI(t, ctx)
	claudeBefore := wizardCLIBinding(t, ctx, env.root, "claude")
	codexBefore := wizardCLIBinding(t, ctx, env.root, "codex")
	before := inspectWizardCLI(t, ctx, shared)
	claudeDigest := wizardCLINotifyDigest(before, "claude")
	codexDigest := wizardCLINotifyDigest(before, "codex")
	if claudeDigest == "" || claudeDigest == codexDigest {
		t.Fatalf("inspect collapsed mixed revisions: %+v", before.Targets)
	}
	if err := os.RemoveAll(claudeBefore.TargetPath); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	repair := append([]string{"--action", "repair", "--agents", "claude,codex", "--package", env.pkg, "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, repair, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("mixed rematerialize: %d %s", code, out.String())
	}
	got := decodeWizardJSON(t, out)
	if got.Outcome != "completed" && got.Outcome != "unchanged" {
		t.Fatalf("mixed rematerialize: %+v", got)
	}
	if wizardCLINotifyDigest(got, "claude") != claudeDigest || wizardCLINotifyDigest(got, "codex") != codexDigest {
		t.Fatalf("mixed rematerialize result collapsed digests: %+v inspect claude=%s codex=%s", got.Targets, claudeDigest, codexDigest)
	}
	if _, err := os.Stat(claudeBefore.TargetPath); err != nil {
		t.Fatalf("mixed rematerialize did not restore claude: %v", err)
	}
	claudeAfter := wizardCLIBinding(t, ctx, env.root, "claude")
	codexAfter := wizardCLIBinding(t, ctx, env.root, "codex")
	if claudeAfter.BindingID != claudeBefore.BindingID || claudeAfter.TargetPath != claudeBefore.TargetPath {
		t.Fatalf("mixed rematerialize rewrote claude: before=%+v after=%+v", claudeBefore, claudeAfter)
	}
	if codexAfter.BindingID != codexBefore.BindingID || codexAfter.TargetPath != codexBefore.TargetPath {
		t.Fatalf("mixed rematerialize rewrote codex sibling: before=%+v after=%+v", codexBefore, codexAfter)
	}
	view := inspectWizardCLI(t, ctx, shared)
	if wizardCLINotifyDigest(view, "claude") != claudeDigest {
		t.Fatalf("claude rematerialized from newer package: before=%s after=%s", claudeDigest, wizardCLINotifyDigest(view, "claude"))
	}
	if wizardCLINotifyDigest(view, "codex") != codexDigest {
		t.Fatalf("codex sibling revision lost: before=%s after=%s", codexDigest, wizardCLINotifyDigest(view, "codex"))
	}
}

func TestSetupWizardRepairMixedMissingOlderPackageE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env, r1, shared := prepareMixedRevisionWizardCLI(t, ctx)
	codexBefore := wizardCLIBinding(t, ctx, env.root, "codex")
	before := inspectWizardCLI(t, ctx, shared)
	codexDigest := wizardCLINotifyDigest(before, "codex")
	if err := os.RemoveAll(r1); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	repair := append([]string{"--action", "repair", "--agents", "claude,codex", "--package", env.pkg, "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, repair, &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("mixed repair without r1 exit: %d %s", code, out.String())
	}
	got := decodeWizardJSON(t, out)
	if got.Outcome != "incomplete" || got.Reason != "exact_revision_required" {
		t.Fatalf("mixed repair without r1: %+v", got)
	}
	saw := map[string]setupwizard.TargetResult{}
	for _, target := range got.Targets {
		if target.Unit == "agent-notify" {
			saw[target.Client] = target
		}
	}
	if saw["codex"].Outcome != "completed" {
		t.Fatalf("codex r2 repair: %+v", saw["codex"])
	}
	if saw["claude"].Outcome != "incomplete" || saw["claude"].Reason != "exact_revision_required" {
		t.Fatalf("claude r1 mismatch: %+v", saw["claude"])
	}
	if saw["codex"].TreeDigest == "" || saw["claude"].TreeDigest == "" || saw["codex"].TreeDigest == saw["claude"].TreeDigest {
		t.Fatalf("mixed missing-package result collapsed digests: %+v", got.Targets)
	}
	codexAfter := wizardCLIBinding(t, ctx, env.root, "codex")
	if codexAfter.BindingID != codexBefore.BindingID {
		t.Fatalf("missing older package rewrote codex: before=%s after=%s", codexBefore.BindingID, codexAfter.BindingID)
	}
	view := inspectWizardCLI(t, ctx, shared)
	if wizardCLINotifyDigest(view, "codex") != codexDigest {
		t.Fatalf("codex revision lost: before=%s after=%s", codexDigest, wizardCLINotifyDigest(view, "codex"))
	}
}

func TestSetupWizardTTYMixedRepairPlanShowsPerBindingDigestsE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env, _, shared := prepareMixedRevisionWizardCLI(t, ctx)
	before := inspectWizardCLI(t, ctx, shared)
	claudeDigest := wizardCLINotifyDigest(before, "claude")
	codexDigest := wizardCLINotifyDigest(before, "codex")
	if claudeDigest == "" || claudeDigest == codexDigest {
		t.Fatalf("inspect collapsed mixed revisions: %+v", before.Targets)
	}
	var out bytes.Buffer
	repair := append([]string{"--action", "repair", "--agents", "claude,codex", "--package", env.pkg}, shared...)
	if code := executeSetupWizardWith(ctx, repair, &out, io.Discard, strings.NewReader("n\n"), true); code != 0 || !strings.Contains(out.String(), "cancelled") {
		t.Fatalf("tty mixed repair cancel: %d %s", code, out.String())
	}
	text := out.String()
	if !strings.Contains(text, "claude-source-digest="+claudeDigest) || !strings.Contains(text, "codex-source-digest="+codexDigest) {
		t.Fatalf("tty mixed repair plan omitted digests: %s", text)
	}
	view := inspectWizardCLI(t, ctx, shared)
	if wizardCLINotifyDigest(view, "claude") != claudeDigest || wizardCLINotifyDigest(view, "codex") != codexDigest {
		t.Fatalf("tty cancel mutated mixed digests: %+v", view.Targets)
	}
}

func TestSetupWizardMixedUninstallHoldsCodexHooksE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	envHome := t.TempDir()
	testenv.Set(t, envHome)
	canonical := filepath.Join(envHome, "fixture-config.json")
	if err := os.WriteFile(canonical, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENT_NOTIFICATIONS_CONFIG", canonical)
	env := newWizardCLIEnv(t, ctx, false)
	bundle := writeWizardPluginBundle(t)
	shared := []string{
		"--package", env.pkg, "--plugin-root", bundle, "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome, "--claude-config", env.claudeConfig,
		"--claude-executable", env.probe, "--codex-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	var out bytes.Buffer
	install := append([]string{"--action", "install", "--agents", "claude,codex", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install both: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("install both: %+v", got)
	}
	hooks := filepath.Join(env.codexHome, "hooks.json")
	data, err := os.ReadFile(hooks)
	if err != nil || !strings.Contains(string(data), "codex-hook-wrapper") {
		t.Fatalf("hooks.json after install: %s %v", data, err)
	}
	testenv.BlockCodexFixtureRemoval(t, env.codexHome)
	out.Reset()
	hold := append([]string{"--action", "uninstall", "--agents", "claude,codex", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, hold, &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("hold exit: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "incomplete" || got.Reason != "external_uninstall_required" {
		t.Fatalf("hold: %+v", got)
	}
	data, err = os.ReadFile(hooks)
	if err != nil || !strings.Contains(string(data), "codex-hook-wrapper") {
		t.Fatalf("Codex hooks removed before attestation: %s %v", data, err)
	}
}

func TestSetupWizardRetainedDifferentDigestRequiresUpdateE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	flags := func(pkg, action string, extra ...string) []string {
		args := []string{
			"--action", action, "--agents", "codex", "--hooks", "false",
			"--package", pkg, "--control-root", env.control, "--runtime-root", env.runtime,
			"--global-config", env.global, "--codex-home", env.codexHome,
			"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
		}
		return append(args, extra...)
	}
	var out bytes.Buffer
	if code := executeSetupWizardWith(ctx, flags(env.pkg, "install", "--yes", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install: %d %s", code, out.String())
	}
	installed := decodeWizardJSON(t, out)
	if installed.Outcome != "completed" {
		t.Fatalf("install: %+v", installed)
	}
	eng, err := uapinstaller.New(uapinstaller.Config{StateRoot: filepath.Join(env.root, "uap", "state")})
	if err != nil {
		t.Fatal(err)
	}
	uapView, err := eng.Inspect(ctx)
	if err != nil || len(uapView.Installations) != 1 || len(uapView.Installations[0].Bindings) == 0 {
		t.Fatalf("uap inspect: %+v %v", uapView, err)
	}
	dataRoot := uapView.Installations[0].Bindings[0].DataRoot
	if dataRoot == "" {
		t.Fatal("missing plugin data root")
	}
	sentinel := filepath.Join(dataRoot, "keep.txt")
	if err := os.WriteFile(sentinel, []byte("retain\n"), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags(env.pkg, "uninstall", "--yes", "--json", "--external-uninstalled"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("uninstall: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("uninstall: %+v", got)
	}
	other := filepath.Join(env.root, "other-package")
	writeWizardPackage(t, other, env.probe)
	if err := os.WriteFile(filepath.Join(other, "plugin.json"), []byte(`{"$schema":"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json","name":"agent-notify","version":"1.0.1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags(other, "install", "--yes", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("retained digest exit: %d %s", code, out.String())
	}
	got := decodeWizardJSON(t, out)
	if got.Outcome != "incomplete" || got.Reason != "update_required" {
		t.Fatalf("retained digest mismatch: %+v", got)
	}
	if len(got.NextActions) != 2 || got.NextActions[0].Kind != "update" || got.NextActions[1].Kind != "install" {
		t.Fatalf("retained update phases: %+v", got.NextActions)
	}
	if !strings.Contains(strings.Join(got.NextActions[0].Command, " "), "--agents codex") {
		t.Fatalf("retained update missed agents: %v", got.NextActions[0].Command)
	}
	out.Reset()
	updateArgs := wizardCommandArgs(t, got.NextActions[0].Command)
	if code := executeSetupWizardWith(ctx, updateArgs, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("phase 1 retained update: %d %s", code, out.String())
	}
	updated := decodeWizardJSON(t, out)
	if updated.Outcome != "completed" || updated.Reason != "retained_source_updated" {
		t.Fatalf("phase 1 retained update result: %+v", updated)
	}
	for _, next := range updated.NextActions {
		if next.Kind == "test-notification" || next.Kind == "request-permission" {
			t.Fatalf("metadata update offered delivery: %+v", updated.NextActions)
		}
	}
	out.Reset()
	inspect := []string{
		"--action", "inspect", "--json", "--control-root", env.control,
		"--runtime-root", env.runtime, "--helper", env.probe,
	}
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect after retained metadata: %d %s", code, out.String())
	}
	for _, target := range decodeWizardJSON(t, out).Targets {
		if target.Unit == "agent-notify" && target.Outcome == "installed" {
			t.Fatalf("metadata update installed a client: %+v", target)
		}
	}
	out.Reset()
	addArgs := wizardCommandArgs(t, got.NextActions[1].Command)
	if code := executeSetupWizardWith(ctx, addArgs, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("phase 2 retained add: %d %s", code, out.String())
	}
	if added := decodeWizardJSON(t, out); added.Outcome != "completed" || added.InstallationID != installed.InstallationID {
		t.Fatalf("phase 2 retained add result: %+v", added)
	}
	body, err := os.ReadFile(sentinel)
	if err != nil || string(body) != "retain\n" {
		t.Fatalf("PLUGIN_DATA sentinel: %s %v", body, err)
	}
}

func TestSetupWizardRepairOmittedUnitsPreservesNotifyE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	shared := []string{
		"--agents", "codex", "--package", env.pkg, "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome,
		"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	var out bytes.Buffer
	install := append([]string{"--action", "install", "--hooks", "false", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("install: %+v", got)
	}
	eng, err := uapinstaller.New(uapinstaller.Config{StateRoot: filepath.Join(env.root, "uap", "state")})
	if err != nil {
		t.Fatal(err)
	}
	uapView, err := eng.Inspect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	target := ""
	for _, installation := range uapView.Installations {
		for _, binding := range installation.Bindings {
			if binding.ClientID == "codex" && binding.TargetPath != "" {
				target = binding.TargetPath
			}
		}
	}
	if target == "" {
		t.Fatal("missing live target")
	}
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	repair := append([]string{"--action", "repair", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, repair, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("omitted-unit repair: %d %s", code, out.String())
	}
	repaired := decodeWizardJSON(t, out)
	if repaired.Outcome != "completed" {
		t.Fatalf("omitted-unit repair: %+v", repaired)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("repair did not restore target: %v", err)
	}
	for _, item := range repaired.Targets {
		if item.Unit == "hooks" && item.Outcome != "absent" && item.Outcome != "" {
			t.Fatalf("omitted repair added hooks: %+v", repaired.Targets)
		}
	}
}

func TestSetupWizardInstallFromReleaseZipE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	pkg := filepath.Join(env.root, "release-pkg")
	archive := filepath.Join(env.root, portableasset.AssetName(runtime.GOOS, runtime.GOARCH))
	if _, err := portableasset.Build(portableasset.BuildRequest{
		Version: "1.43.0", GOOS: runtime.GOOS, GOARCH: runtime.GOARCH,
		Executable: env.probe, OutputRoot: pkg, Archive: archive,
	}); err != nil {
		t.Fatal(err)
	}
	args := []string{
		"--action", "install", "--agents", "codex", "--hooks", "false",
		"--package", archive, "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome,
		"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
		"--yes", "--json",
	}
	var out bytes.Buffer
	if code := executeSetupWizardWith(ctx, args, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("zip install: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("zip install: %+v", got)
	}
}

func TestSetupWizardRefusesSymlinkPackageE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	link := filepath.Join(env.root, "package-link")
	if err := os.Symlink(env.pkg, link); err != nil {
		t.Fatal(err)
	}
	args := []string{
		"--action", "install", "--agents", "codex", "--hooks", "false",
		"--package", link, "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome,
		"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
		"--yes", "--json",
	}
	var out bytes.Buffer
	if code := executeSetupWizardWith(ctx, args, &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("symlink package exit: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Reason != "package_acquisition_failed" {
		t.Fatalf("symlink package: %+v", got)
	}
}

func TestSetupWizardRefusesUnsafeZipE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	archive := filepath.Join(env.root, "escape.zip")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("../escape.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("no")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	args := []string{
		"--action", "install", "--agents", "codex", "--hooks", "false",
		"--package", archive, "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome,
		"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
		"--yes", "--json",
	}
	var out bytes.Buffer
	if code := executeSetupWizardWith(ctx, args, &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("unsafe zip exit: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Reason != "package_acquisition_failed" {
		t.Fatalf("unsafe zip: %+v", got)
	}
	if _, err := os.Lstat(filepath.Join(env.root, "escape.txt")); !os.IsNotExist(err) {
		t.Fatal("zip slip wrote outside dest")
	}
}

func TestSetupWizardAmbiguousInstallationsConflictE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	shared := []string{
		"--hooks", "false", "--package", env.pkg, "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome, "--claude-config", env.claudeConfig,
		"--claude-executable", env.probe, "--codex-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	var out bytes.Buffer
	first := append([]string{"--action", "install", "--agents", "codex", "--installation-id", "00000000-0000-4000-8000-000000000080", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, first, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("first: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("first: %+v", got)
	}
	other := filepath.Join(env.root, "other-package")
	writeWizardPackage(t, other, env.probe)
	if err := os.WriteFile(filepath.Join(other, "skills", "agent-notifications", "SKILL.md"), []byte("---\nname: agent-notifications\ndescription: Other installation\n---\n"), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	secondShared := append([]string{}, shared...)
	secondShared[3] = other
	second := append([]string{"--action", "install", "--agents", "claude", "--installation-id", "00000000-0000-4000-8000-000000000081", "--yes", "--json"}, secondShared...)
	if code := executeSetupWizardWith(ctx, second, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("second: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("second: %+v", got)
	}
	out.Reset()
	omitted := append([]string{"--action", "install", "--agents", "codex", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, omitted, &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("omitted install exit: %d %s", code, out.String())
	}
	got := decodeWizardJSON(t, out)
	if got.Outcome != "conflict" || got.Reason != "ambiguous_installation" {
		t.Fatalf("omitted install: %+v", got)
	}
	if len(got.NextActions) == 0 || got.NextActions[0].Kind != "inspect" {
		t.Fatalf("inspect action: %+v", got.NextActions)
	}
	out.Reset()
	inspect := append([]string{"--action", "inspect", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect: %d %s", code, out.String())
	}
	if view := decodeWizardJSON(t, out); view.Outcome != "completed" {
		t.Fatalf("inspect: %+v", view)
	}
	out.Reset()
	uninstall := append([]string{"--action", "uninstall", "--agents", "codex", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, uninstall, &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("omitted uninstall exit: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "conflict" || got.Reason != "ambiguous_installation" {
		t.Fatalf("omitted uninstall: %+v", got)
	}
	out.Reset()
	explicit := append([]string{"--action", "uninstall", "--agents", "codex", "--installation-id", "00000000-0000-4000-8000-000000000080", "--yes", "--json", "--external-uninstalled"}, shared...)
	if code := executeSetupWizardWith(ctx, explicit, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("explicit uninstall: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("explicit uninstall: %+v", got)
	}
}

func TestSetupWizardCodexLiveProfileConflictE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	other := filepath.Join(env.root, "codex-other")
	if err := os.MkdirAll(other, 0700); err != nil {
		t.Fatal(err)
	}
	flags := func(home, action string, extra ...string) []string {
		args := []string{
			"--action", action, "--agents", "codex", "--hooks", "false",
			"--package", env.pkg, "--control-root", env.control, "--runtime-root", env.runtime,
			"--global-config", env.global, "--codex-home", home,
			"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
		}
		return append(args, extra...)
	}
	var out bytes.Buffer
	if code := executeSetupWizardWith(ctx, flags(env.codexHome, "install", "--yes", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("install: %+v", got)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags(other, "install", "--yes", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("mismatch install exit: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "conflict" || got.Reason != "live_profile_conflict" {
		t.Fatalf("install mismatch: %+v", got)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags(other, "uninstall", "--yes", "--json", "--external-uninstalled"), &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("mismatch uninstall exit: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "conflict" || got.Reason != "live_profile_conflict" {
		t.Fatalf("uninstall mismatch: %+v", got)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags(env.codexHome, "uninstall", "--yes", "--json", "--external-uninstalled"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("matching uninstall: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("matching uninstall: %+v", got)
	}
	out.Reset()
	if code := executeSetupWizardWith(ctx, flags(other, "install", "--yes", "--json"), &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("reinstall other profile: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("reinstall other profile: %+v", got)
	}
}

func TestSetupWizardRepairOmittedZipUsesDurableSourceE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	pkg := filepath.Join(env.root, "release-pkg")
	archive := filepath.Join(env.root, portableasset.AssetName(runtime.GOOS, runtime.GOARCH))
	if _, err := portableasset.Build(portableasset.BuildRequest{
		Version: "1.43.0", GOOS: runtime.GOOS, GOARCH: runtime.GOARCH,
		Executable: env.probe, OutputRoot: pkg, Archive: archive,
	}); err != nil {
		t.Fatal(err)
	}
	shared := []string{
		"--agents", "codex", "--hooks", "false", "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome,
		"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	var out bytes.Buffer
	install := append([]string{"--action", "install", "--package", archive, "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("zip install: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("zip install: %+v", got)
	}
	if err := os.Remove(archive); err != nil {
		t.Fatal(err)
	}
	eng, err := uapinstaller.New(uapinstaller.Config{StateRoot: filepath.Join(env.root, "uap", "state")})
	if err != nil {
		t.Fatal(err)
	}
	uapView, err := eng.Inspect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	target := ""
	for _, installation := range uapView.Installations {
		for _, binding := range installation.Bindings {
			if binding.ClientID == "codex" && binding.TargetPath != "" {
				target = binding.TargetPath
			}
		}
	}
	if target == "" {
		t.Fatal("missing live target")
	}
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	repair := append([]string{"--action", "repair", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, repair, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("omitted zip repair: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("omitted zip repair: %+v", got)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("repair did not use durable acquired source: %v", err)
	}
}

func TestSetupWizardRepairMissingDurableZipIsUnavailableE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	pkg := filepath.Join(env.root, "release-pkg")
	archive := filepath.Join(env.root, portableasset.AssetName(runtime.GOOS, runtime.GOARCH))
	if _, err := portableasset.Build(portableasset.BuildRequest{
		Version: "1.43.0", GOOS: runtime.GOOS, GOARCH: runtime.GOARCH,
		Executable: env.probe, OutputRoot: pkg, Archive: archive,
	}); err != nil {
		t.Fatal(err)
	}
	shared := []string{
		"--agents", "codex", "--hooks", "false", "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome,
		"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	var out bytes.Buffer
	install := append([]string{"--action", "install", "--package", archive, "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("zip install: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("zip install: %+v", got)
	}
	if err := os.Remove(archive); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(env.root, "uap", "acquired-source")); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	repair := append([]string{"--action", "repair", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, repair, &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("missing durable zip exit: %d %s", code, out.String())
	}
	got := decodeWizardJSON(t, out)
	if got.Outcome != "incomplete" || got.Reason != "package_acquisition_failed" {
		t.Fatalf("missing durable zip: %+v", got)
	}
}

func TestSetupWizardRepairExplicitNewHooksRequiresInstallE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	shared := []string{
		"--agents", "codex", "--package", env.pkg, "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome,
		"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	var out bytes.Buffer
	install := append([]string{"--action", "install", "--hooks", "false", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install: %d %s", code, out.String())
	}
	out.Reset()
	repair := append([]string{"--action", "repair", "--hooks", "true", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, repair, &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("repair added hooks exit: %d %s", code, out.String())
	}
	got := decodeWizardJSON(t, out)
	if got.Reason != "install_required" {
		t.Fatalf("repair added hooks: %+v", got)
	}
	if len(got.NextActions) != 1 || got.NextActions[0].Kind != "install" {
		t.Fatalf("repair missing install next action: %+v", got.NextActions)
	}
}

func TestSetupWizardRepairMissingSiblingDoesNotMutateLiveE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	shared := []string{
		"--hooks", "false", "--package", env.pkg, "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome, "--claude-config", env.claudeConfig,
		"--claude-executable", env.probe, "--codex-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	var out bytes.Buffer
	install := append([]string{"--action", "install", "--agents", "claude,codex", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install both: %d %s", code, out.String())
	}
	out.Reset()
	dropClaude := append([]string{"--action", "uninstall", "--agents", "claude", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, dropClaude, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("uninstall claude: %d %s", code, out.String())
	}
	out.Reset()
	repair := append([]string{"--action", "repair", "--agents", "claude,codex", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, repair, &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("repair missing sibling exit: %d %s", code, out.String())
	}
	got := decodeWizardJSON(t, out)
	if got.Reason != "not_installed" {
		t.Fatalf("repair missing sibling: %+v", got)
	}
	if len(got.NextActions) != 2 || got.NextActions[0].Kind != "install" || got.NextActions[1].Kind != "repair" {
		t.Fatalf("repair missing sibling next actions: %+v", got.NextActions)
	}
	out.Reset()
	inspect := append([]string{"--action", "inspect", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect: %d %s", code, out.String())
	}
	both := map[string]string{}
	for _, target := range decodeWizardJSON(t, out).Targets {
		if target.Unit == "agent-notify" {
			both[target.Client] = target.Outcome
		}
	}
	if both["codex"] != "installed" || both["claude"] == "installed" {
		t.Fatalf("repair mutated live sibling: %+v", both)
	}
}

func TestSetupWizardUpdateOmittedUnitsPreservesNotifyE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	shared := []string{
		"--agents", "codex", "--package", env.pkg, "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome,
		"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	var out bytes.Buffer
	install := append([]string{"--action", "install", "--hooks", "false", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install: %d %s", code, out.String())
	}
	if err := os.WriteFile(filepath.Join(env.pkg, "plugin.json"), []byte(`{"$schema":"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json","name":"agent-notify","version":"1.0.1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	update := append([]string{"--action", "update", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, update, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("omitted-unit update: %d %s", code, out.String())
	}
	got := decodeWizardJSON(t, out)
	if got.Outcome != "completed" {
		t.Fatalf("omitted-unit update: %+v", got)
	}
	for _, target := range got.Targets {
		if target.Unit == "hooks" && target.Outcome != "absent" && target.Outcome != "" {
			t.Fatalf("omitted update added hooks: %+v", got.Targets)
		}
	}
	out.Reset()
	inspect := append([]string{"--action", "inspect", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect: %d %s", code, out.String())
	}
	for _, target := range decodeWizardJSON(t, out).Targets {
		if target.Unit == "hooks" && target.Outcome == "installed" {
			t.Fatalf("omitted update installed hooks: %+v", target)
		}
	}
}

func TestSetupWizardUninstallBothWhenOneMissingE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	shared := []string{
		"--hooks", "false", "--package", env.pkg, "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome, "--claude-config", env.claudeConfig,
		"--claude-executable", env.probe, "--codex-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	var out bytes.Buffer
	install := append([]string{"--action", "install", "--agents", "claude,codex", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install both: %d %s", code, out.String())
	}
	out.Reset()
	dropClaude := append([]string{"--action", "uninstall", "--agents", "claude", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, dropClaude, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("remove claude: %d %s", code, out.String())
	}
	out.Reset()
	both := append([]string{"--action", "uninstall", "--agents", "claude,codex", "--yes", "--json", "--external-uninstalled"}, shared...)
	if code := executeSetupWizardWith(ctx, both, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("remove both after one missing: %d %s", code, out.String())
	}
	got := decodeWizardJSON(t, out)
	if got.Outcome != "completed" {
		t.Fatalf("remove both after one missing: %+v", got)
	}
	var claudeAbsent, codexRemoved bool
	for _, target := range got.Targets {
		if target.Unit != "agent-notify" {
			continue
		}
		if target.Client == "claude" && target.Outcome == "unchanged" && target.Reason == "already_absent" {
			claudeAbsent = true
		}
		if target.Client == "codex" && target.Outcome == "completed" {
			codexRemoved = true
		}
	}
	if !claudeAbsent || !codexRemoved {
		t.Fatalf("mixed remove targets: %+v", got.Targets)
	}
}

func TestSetupWizardCodexUninstallAttestsFromEmptyPluginListE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	stub := writeWizardCodexListStub(t, env.root, `{"installed":[]}`)
	shared := []string{
		"--agents", "codex", "--hooks", "false", "--package", env.pkg, "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome,
		"--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	var out bytes.Buffer
	install := append([]string{"--action", "install", "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install: %d %s", code, out.String())
	}
	out.Reset()
	uninstall := []string{
		"--action", "uninstall", "--agents", "codex", "--hooks", "false", "--yes", "--json",
		"--control-root", env.control, "--runtime-root", env.runtime, "--global-config", env.global,
		"--codex-home", env.codexHome, "--client-executable", stub, "--helper", env.probe, "--scope-root", env.scope,
	}
	if code := executeSetupWizardWith(ctx, uninstall, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("observed uninstall: %d %s", code, out.String())
	}
	removed := decodeWizardJSON(t, out)
	if removed.Outcome != "completed" {
		t.Fatalf("observed uninstall: %+v", removed)
	}
	if strings.Contains(strings.Join(removed.Command, " "), "--external-uninstalled") {
		t.Fatalf("empty list still required flag: %v", removed.Command)
	}
}

func TestSetupWizardFailedHooksKeepsPendingIntentE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	args := []string{
		"--action", "install", "--agents", "codex", "--package", env.pkg, "--yes", "--json",
		"--control-root", env.control, "--runtime-root", env.runtime, "--global-config", env.global,
		"--codex-home", env.codexHome, "--client-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	var out bytes.Buffer
	if code := executeSetupWizardWith(ctx, args, &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("hooks preflight exit: %d %s", code, out.String())
	}
	got := decodeWizardJSON(t, out)
	if got.Outcome != "incomplete" || got.Reason != "plugin_root_required" {
		t.Fatalf("hooks preflight: %+v", got)
	}
	out.Reset()
	inspect := []string{
		"--action", "inspect", "--json", "--control-root", env.control,
		"--runtime-root", env.runtime, "--helper", env.probe,
	}
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect pending install: %d %s", code, out.String())
	}
	view := decodeWizardJSON(t, out)
	foundResume := false
	for _, next := range view.NextActions {
		if next.Kind == "test-notification" {
			t.Fatalf("inspect offered delivery while install is pending: %+v", view.NextActions)
		}
		if next.Kind != "resume" {
			continue
		}
		foundResume = true
		cmd := strings.Join(next.Command, " ")
		if !strings.Contains(cmd, "install") || !strings.Contains(cmd, "codex") {
			t.Fatalf("inspect omitted pending install resume: %v", next.Command)
		}
	}
	if !foundResume {
		t.Fatalf("inspect omitted pending install: %+v", view.NextActions)
	}
}

func TestSetupWizardResumeRejectsDifferentAgentsE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	snap, err := installruntime.ReadInstalledSnapshot(env.control)
	if err != nil {
		t.Fatal(err)
	}
	plantWizardCLIPendingIntent(t, ctx, env.control, env.runtime, snap.Ledger.Generation, portablesetup.Intent{
		Version: 1, SetupIntentID: "pending-install-intent", Action: "install", Stage: "retire-direct",
		ExpectedGeneration: snap.Ledger.Generation,
		Targets:            []portablesetup.IntentTarget{{Client: "codex", Units: []string{"direct-mcp"}}},
	})
	var out bytes.Buffer
	args := []string{
		"--action", "install", "--agents", "claude", "--yes", "--json",
		"--control-root", env.control, "--runtime-root", env.runtime, "--helper", env.probe,
	}
	if code := executeSetupWizardWith(ctx, args, &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("different agents exit: %d %s", code, out.String())
	}
	got := decodeWizardJSON(t, out)
	if got.Outcome != "conflict" || got.Reason != "pending_intent_conflict" {
		t.Fatalf("different agents: %+v", got)
	}
	joined := strings.Join(got.Command, " ")
	if !strings.Contains(joined, "--action install") || !strings.Contains(joined, "--agents codex") {
		t.Fatalf("retry dropped pending codex install: %v", got.Command)
	}
}

func TestSetupWizardResumeRejectsDifferentProfileE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	other := filepath.Join(env.root, "other-codex")
	if err := os.MkdirAll(other, 0700); err != nil {
		t.Fatal(err)
	}
	snap, err := installruntime.ReadInstalledSnapshot(env.control)
	if err != nil {
		t.Fatal(err)
	}
	plantWizardCLIPendingIntent(t, ctx, env.control, env.runtime, snap.Ledger.Generation, portablesetup.Intent{
		Version: 1, SetupIntentID: "pending-install-intent", Action: "install", Stage: "retire-direct",
		ExpectedGeneration: snap.Ledger.Generation,
		Targets:            []portablesetup.IntentTarget{{Client: "codex", Profile: env.codexHome, Units: []string{"direct-mcp"}}},
	})
	var out bytes.Buffer
	args := []string{
		"--action", "install", "--agents", "codex", "--yes", "--json",
		"--control-root", env.control, "--runtime-root", env.runtime,
		"--codex-home", other, "--helper", env.probe,
	}
	if code := executeSetupWizardWith(ctx, args, &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("different profile exit: %d %s", code, out.String())
	}
	got := decodeWizardJSON(t, out)
	if got.Outcome != "conflict" || got.Reason != "pending_intent_conflict" {
		t.Fatalf("different profile: %+v", got)
	}
}

func TestSetupWizardResumeRestoresMixedPerClientUnitsE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	snap, err := installruntime.ReadInstalledSnapshot(env.control)
	if err != nil {
		t.Fatal(err)
	}
	plantWizardCLIPendingIntent(t, ctx, env.control, env.runtime, snap.Ledger.Generation, portablesetup.Intent{
		Version: 1, SetupIntentID: "pending-install-intent", Action: "install", Stage: "retire-direct",
		ExpectedGeneration: snap.Ledger.Generation,
		Targets: []portablesetup.IntentTarget{
			{Client: "claude", Profile: env.claudeConfig, Units: []string{"hooks"}},
			{Client: "codex", Profile: env.codexHome, Units: []string{"agent-notify"}},
		},
	})
	t.Setenv("CODEX_HOME", filepath.Join(env.root, "later-env-codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(env.root, "later-env-claude"))
	var out bytes.Buffer
	conflict := []string{
		"--action", "install", "--agents", "claude,codex", "--hooks", "true", "--agent-notify", "true",
		"--yes", "--json", "--control-root", env.control, "--runtime-root", env.runtime,
	}
	if code := executeSetupWizardWith(ctx, conflict, &out, io.Discard, strings.NewReader(""), false); code != 1 {
		t.Fatalf("global units exit: %d %s", code, out.String())
	}
	conflicted := decodeWizardJSON(t, out)
	if conflicted.Outcome != "conflict" || conflicted.Reason != "pending_intent_conflict" {
		t.Fatalf("global units matched mixed intent: %+v", conflicted)
	}
	joined := strings.Join(conflicted.Command, " ")
	for _, want := range []string{
		"--agents claude,codex",
		"--claude-hooks true",
		"--codex-hooks false",
		"--claude-agent-notify false",
		"--codex-agent-notify true",
		"--claude-config " + env.claudeConfig,
		"--codex-home " + env.codexHome,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("retry omitted %q: %v", want, conflicted.Command)
		}
	}
	if strings.Contains(joined, "--hooks ") || strings.Contains(joined, "--agent-notify ") {
		t.Fatalf("mixed units collapsed to global flags: %v", conflicted.Command)
	}

	out.Reset()
	resume := []string{
		"--action", "install", "--json",
		"--package", env.pkg,
		"--control-root", env.control, "--runtime-root", env.runtime, "--global-config", env.global,
		"--claude-executable", env.probe, "--codex-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	if code := executeSetupWizardWith(ctx, resume, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("mixed resume failed: %d %s", code, out.String())
	}
	got := decodeWizardJSON(t, out)
	if got.Outcome != "completed" {
		t.Fatalf("mixed resume did not complete: %+v", got)
	}
}

func TestSetupWizardResumeOmittedUninstallFromPendingE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	env := newWizardCLIEnv(t, ctx, false)
	snap, err := installruntime.ReadInstalledSnapshot(env.control)
	if err != nil {
		t.Fatal(err)
	}
	plantWizardCLIPendingIntent(t, ctx, env.control, env.runtime, snap.Ledger.Generation, portablesetup.Intent{
		Version: 1, SetupIntentID: "pending-uninstall-intent", Action: "uninstall", Stage: "revoke-locator",
		ExpectedGeneration: snap.Ledger.Generation,
		Targets:            []portablesetup.IntentTarget{{Client: "codex", Profile: env.codexHome, Units: []string{"direct-mcp"}}},
	})
	var out bytes.Buffer
	resume := []string{"--action", "uninstall", "--json", "--control-root", env.control, "--runtime-root", env.runtime}
	if code := executeSetupWizardWith(ctx, resume, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("resume omitted uninstall: %d %s", code, out.String())
	}
	got := decodeWizardJSON(t, out)
	if got.Reason == "empty_selection" || got.Reason == "noninteractive_requires_yes" {
		t.Fatalf("did not restore pending uninstall: %+v", got)
	}
	if got.Outcome != "unchanged" || got.Reason != "portable_absent" {
		t.Fatalf("resume uninstall: %+v", got)
	}
}

// Cache only immutable fixture bytes; every test still owns a distinct executable.
type wizardProbeImage struct {
	data   string
	sha256 [32]byte
}

func compileWizardProbe(t *testing.T) (image wizardProbeImage, err error) {
	dir, err := os.MkdirTemp("", "TEST-wizard-probe-build-")
	if err != nil {
		return image, err
	}
	defer func() {
		if cleanupErr := os.RemoveAll(dir); err == nil && cleanupErr != nil {
			image, err = wizardProbeImage{}, cleanupErr
		}
	}()
	src := filepath.Join(dir, "probe.go")
	if err := os.WriteFile(src, []byte(`package main
import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
)
// Inert fixture discovery; only a registered local source and its actual
// delivered files can produce positive inventory. No native client is started.
func codexDiscovery(profile string, entries map[string]map[string]any) {
	cwd, err := os.Getwd()
	if err != nil { os.Exit(98) }
	var selected map[string]any
	for _, entry := range entries {
		source, ok := entry["source"].(map[string]any)
		if !ok || source["source"] != "local" || source["path"] != cwd || entry["enabled"] != true { continue }
		if selected != nil { os.Exit(98) }
		selected = entry
	}
	if selected == nil { os.Exit(98) }
	name, nameOK := selected["name"].(string)
	market, marketOK := selected["marketplaceName"].(string)
	version, versionOK := selected["version"].(string)
	id, idOK := selected["pluginId"].(string)
	if !nameOK || !marketOK || !versionOK || !idOK || name == "" || market == "" || version == "" || id != name+"@"+market { os.Exit(98) }
	body, err := os.ReadFile(filepath.Join(cwd, "plugin.json"))
	var manifest struct { Name, Version string }
	if err != nil || json.Unmarshal(body, &manifest) != nil || manifest.Name != name || manifest.Version != version { os.Exit(98) }
	skills := []any{}
	dirs, err := os.ReadDir(filepath.Join(cwd, "skills"))
	if err != nil && !os.IsNotExist(err) { os.Exit(98) }
	for _, dir := range dirs {
		if !dir.IsDir() { continue }
		skill := filepath.Join(cwd, "skills", dir.Name(), "SKILL.md")
		info, err := os.Stat(skill)
		if err != nil || !info.Mode().IsRegular() { os.Exit(98) }
		skills = append(skills, map[string]any{"name": name+":"+dir.Name(), "scope":"user", "enabled":true, "pluginId":id, "path":filepath.Join(profile,"plugins","cache",market,name,version,"skills",dir.Name(),"SKILL.md")})
	}
	var mcp struct { MCPServers map[string]map[string]any }
	body, err = os.ReadFile(filepath.Join(cwd, ".mcp.json"))
	if err == nil {
		if json.Unmarshal(body, &mcp) != nil { os.Exit(98) }
	} else if !os.IsNotExist(err) { os.Exit(98) }
	decoder := json.NewDecoder(os.Stdin)
	encoder := json.NewEncoder(os.Stdout)
	phase := 0
	for {
		var request struct {
			ID int
			Method string
			Params struct { Cwds []string; ForceReload bool; ServerName, Detail string }
		}
		if err := decoder.Decode(&request); err != nil {
			if err == io.EOF && phase == 2 { return }
			os.Exit(98)
		}
		var result any
		switch request.Method {
		case "initialize":
			if phase != 0 || request.ID != 1 { os.Exit(98) }
			phase = 1
			result = map[string]any{"userAgent":"agentplugins/0.162.0","codexHome":profile}
		case "initialized":
			if phase != 1 || request.ID != 0 { os.Exit(98) }
			phase = 2
			continue
		case "skills/list":
			if phase != 2 || request.ID != 3 || len(request.Params.Cwds) != 1 || request.Params.Cwds[0] != cwd || !request.Params.ForceReload { os.Exit(98) }
			result = map[string]any{"data":[]any{map[string]any{"cwd":cwd,"errors":[]any{},"skills":skills}}}
		case "mcpServerStatus/list":
			server, ok := mcp.MCPServers[request.Params.ServerName]
			command, local := server["command"].(string)
			_, remote := server["url"]
			if phase != 2 || request.ID < 4 || request.Params.Detail != "toolsAndAuthOnly" || !ok || !local || strings.TrimSpace(command) == "" || remote || server["enabled"] == false || (server["type"] != nil && server["type"] != "stdio") { os.Exit(98) }
			result = map[string]any{"data":[]any{map[string]any{"name":request.Params.ServerName,"pluginId":id,"authStatus":"unsupported","runtimeStatus":"connected","serverInfo":map[string]any{"name":"inert-"+request.Params.ServerName,"version":"1"},"tools":map[string]any{}}},"nextCursor":nil}
		default:
			os.Exit(98)
		}
		if encoder.Encode(map[string]any{"id":request.ID,"result":result}) != nil { os.Exit(98) }
	}
}
func codex() {
	root := os.Getenv("CODEX_HOME")
	if root == "" { os.Exit(97) }
	state := filepath.Join(root, "TEST-wizard-codex-installed.json")
	registry := struct {
		Marketplaces map[string]string
		Installed map[string]map[string]any
	}{map[string]string{}, map[string]map[string]any{}}
	body, err := os.ReadFile(state)
	if err == nil {
		if json.Unmarshal(body, &registry) != nil || registry.Marketplaces == nil || registry.Installed == nil { os.Exit(98) }
	} else if !os.IsNotExist(err) { os.Exit(98) }
	save := func() {
		body, err := json.Marshal(registry)
		if err != nil || os.WriteFile(state, body, 0600) != nil { os.Exit(98) }
		json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true})
	}
	absent := func() {
		os.Stderr.WriteString("not configured or installed\n")
		os.Exit(1)
	}
	args := os.Args[1:]
	if len(args) == 1 && args[0] == "app-server" { codexDiscovery(root, registry.Installed); return }
	switch {
	case len(args) == 5 && strings.Join(args[:3], " ") == "plugin marketplace add" && args[4] == "--json":
		body, err := os.ReadFile(filepath.Join(args[3], ".agents", "plugins", "marketplace.json"))
		var market struct { Name string }
		if err != nil || json.Unmarshal(body, &market) != nil || market.Name == "" { os.Exit(98) }
		registry.Marketplaces[market.Name] = args[3]
		save()
	case len(args) == 5 && strings.Join(args[:3], " ") == "plugin marketplace update" && args[4] == "--json":
		if registry.Marketplaces[args[3]] == "" { absent() }
		save()
	case len(args) == 4 && args[0] == "plugin" && args[1] == "add" && args[3] == "--json":
		name, marketplace, ok := strings.Cut(args[2], "@")
		source := registry.Marketplaces[marketplace]
		if !ok || name == "" || marketplace == "" || source == "" { os.Exit(98) }
		body, err := os.ReadFile(filepath.Join(source, ".codex-plugin", "plugin.json"))
		var manifest struct { Name, Version string }
		if err != nil || json.Unmarshal(body, &manifest) != nil || manifest.Name != name { os.Exit(98) }
		version := manifest.Version
		if version == "" { version = "local" }
		registry.Installed[args[2]] = map[string]any{"pluginId": args[2], "name": name, "marketplaceName": marketplace, "installed": true, "enabled": true, "version": version, "source": map[string]any{"source": "local", "path": source}}
		save()
	case len(args) == 4 && args[0] == "plugin" && args[1] == "remove" && args[3] == "--json":
		if _, ok := registry.Installed[args[2]]; !ok { absent() }
		if _, err := os.Stat(filepath.Join(root, "TEST-refuse-native-remove")); err == nil { os.Exit(96) } else if !os.IsNotExist(err) { os.Exit(98) }
		delete(registry.Installed, args[2])
		save()
	case len(args) == 5 && strings.Join(args[:3], " ") == "plugin marketplace remove" && args[4] == "--json":
		if registry.Marketplaces[args[3]] == "" { absent() }
		for _, entry := range registry.Installed {
			if entry["marketplaceName"] == args[3] { os.Exit(98) }
		}
		delete(registry.Marketplaces, args[3])
		save()
	case len(args) == 3 && strings.Join(args, " ") == "plugin list --json":
		entries := []map[string]any{}
		for _, entry := range registry.Installed { entries = append(entries, entry) }
		json.NewEncoder(os.Stdout).Encode(map[string]any{"installed": entries})
	default:
		os.Exit(99)
	}
}
func main() {
	// The Codex runner admits only CODEX_HOME and an explicit profile, while
	// Claude uses CLAUDE_CONFIG_DIR. Distinguish the actual native protocol by
	// the sanitized child environment, even when tests share the probe binary.
	// Do not let a generic {ok:true} response attest installed/absent plugins.
	if filepath.Base(os.Args[0]) == "TEST-wizard-codex" || os.Getenv("CODEX_HOME") != "" { codex(); return }
	// The synthetic Claude client only attests the two known local fixture
	// selectors after finding exactly one installed matching manifest and
	// its projected stdio server. This is not native CLI evidence.
	if len(os.Args) == 4 && os.Args[1] == "mcp" && os.Args[2] == "get" {
		selector := os.Args[3]
		server, ok := strings.CutPrefix(selector, "plugin:agent-notify:")
		if !ok || (server != "agent-notify" && server != "agent-notifications") { os.Exit(99) }
		root := os.Getenv("CLAUDE_CONFIG_DIR")
		if root == "" { os.Exit(98) }
		paths, err := filepath.Glob(filepath.Join(root, "skills", "*", ".claude-plugin", "plugin.json"))
		if err != nil { os.Exit(98) }
		matches := []string{}
		for _, path := range paths {
			body, err := os.ReadFile(path)
			var manifest map[string]any
			if err != nil || json.Unmarshal(body, &manifest) != nil { os.Exit(98) }
			if manifest["name"] == "agent-notify" { matches = append(matches, filepath.Dir(filepath.Dir(path))) }
		}
		if len(matches) != 1 { os.Exit(98) }
		body, err := os.ReadFile(filepath.Join(matches[0], ".mcp.json"))
		var servers map[string]map[string]any
		if err != nil || json.Unmarshal(body, &servers) != nil { os.Exit(98) }
		entry := servers[server]
		command, ok := entry["command"].(string)
		if _, remote := entry["url"]; remote || !ok || strings.TrimSpace(command) == "" || (entry["type"] != nil && entry["type"] != "stdio") { os.Exit(98) }
		os.Stdout.WriteString(selector + ":\n  Scope: Dynamic config (from command line)\n  Status: ✔ Connected\n  Type: stdio\n")
		return
	}
	if strings.Join(os.Args[1:], " ") == "plugin list --json" {
		root := os.Getenv("CLAUDE_CONFIG_DIR")
		listed := []map[string]any{}
		if root != "" {
			entries, err := os.ReadDir(filepath.Join(root, "skills"))
			if err == nil {
				for _, entry := range entries {
					if !entry.IsDir() || entry.Name()[0] == '.' {
						continue
					}
					path := filepath.Join(root, "skills", entry.Name())
					body, readErr := os.ReadFile(filepath.Join(path, ".claude-plugin", "plugin.json"))
					if readErr != nil {
						continue
					}
					var manifest map[string]any
					if json.Unmarshal(body, &manifest) != nil {
						continue
					}
					name, _ := manifest["name"].(string)
					listed = append(listed, map[string]any{
						"id": name + "@skills-dir", "version": manifest["version"], "scope": "user",
						"enabled": true, "installPath": path,
					})
				}
			}
		}
		json.NewEncoder(os.Stdout).Encode(listed)
		return
	}
	json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true})
}
`), 0600); err != nil {
		return image, err
	}
	out := filepath.Join(dir, "probe")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "build", "-p", "2", "-buildvcs=false", "-o", out, src)
	cmd.Env = append(testenv.FixtureBuild(t, filepath.Join(dir, "build-home")), "GOTOOLCHAIN=local")
	if body, err := cmd.CombinedOutput(); err != nil {
		return image, fmt.Errorf("build probe: %s: %w", body, err)
	}
	body, err := os.ReadFile(out)
	if err != nil {
		return image, err
	}
	return wizardProbeImage{data: string(body), sha256: sha256.Sum256(body)}, nil
}

var wizardProbeBuild struct {
	once  sync.Once
	image wizardProbeImage
	err   error
}

func buildWizardProbe(t *testing.T) string {
	t.Helper()
	wizardProbeBuild.once.Do(func() {
		wizardProbeBuild.image, wizardProbeBuild.err = compileWizardProbe(t)
	})
	image, err := wizardProbeBuild.image, wizardProbeBuild.err
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "probe")
	if err := os.WriteFile(out, []byte(image.data), 0700); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(out)
	if err != nil || sha256.Sum256(body) != image.sha256 {
		t.Fatal("materialized wizard probe differs from immutable fixture", err)
	}
	return out
}

// The inert probe must discover only the selected installed fixture.
func TestWizardProbeCodexDiscoveryContract(t *testing.T) {
	probe := buildWizardProbe(t)
	profile := t.TempDir()
	source := t.TempDir()
	t.Setenv("CODEX_HOME", profile)
	const market = "agentplugins-discovery"
	for rel, body := range map[string]string{
		".agents/plugins/marketplace.json": `{"name":"agentplugins-discovery"}`,
		".codex-plugin/plugin.json":        `{"name":"agent-notify","version":"1.2.3"}`,
		"plugin.json":                      `{"name":"agent-notify","version":"1.2.3"}`,
		"skills/notify/SKILL.md":           "fixture skill",
		".mcp.json":                        `{"mcpServers":{"notify":{"command":"inert","type":"stdio"}}}`,
	} {
		path := filepath.Join(source, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(dir, stdin string, args ...string) ([]byte, error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, probe, args...)
		cmd.Dir = dir
		cmd.Stdin = strings.NewReader(stdin)
		return cmd.CombinedOutput()
	}
	must := func(args ...string) {
		t.Helper()
		if body, err := run(source, "", args...); err != nil {
			t.Fatalf("%v: %s: %v", args, body, err)
		}
	}
	must("plugin", "marketplace", "add", source, "--json")
	must("plugin", "add", "agent-notify@"+market, "--json")
	cwd, err := filepath.EvalSymlinks(source)
	if err != nil {
		t.Fatal(err)
	}
	// The SDK uses canonical paths. Match the registered source as it would.
	if cwd != source {
		must("plugin", "marketplace", "add", cwd, "--json")
		must("plugin", "add", "agent-notify@"+market, "--json")
	}
	cwdJSON, err := json.Marshal(cwd)
	if err != nil {
		t.Fatal(err)
	}
	init := "{\"id\":1,\"method\":\"initialize\"}\n{\"method\":\"initialized\"}\n"
	skills := "{\"id\":3,\"method\":\"skills/list\",\"params\":{\"cwds\":[" + string(cwdJSON) + "],\"forceReload\":true}}\n"
	mcp := "{\"id\":4,\"method\":\"mcpServerStatus/list\",\"params\":{\"serverName\":\"notify\",\"detail\":\"toolsAndAuthOnly\"}}\n"
	body, err := run(cwd, init+skills+mcp, "app-server")
	if err != nil || !strings.Contains(string(body), "agent-notify:notify") ||
		!strings.Contains(string(body), "agent-notify@"+market) || !strings.Contains(string(body), "connected") {
		t.Fatalf("selected fixture discovery: %s: %v", body, err)
	}
	for _, input := range []string{
		init + strings.Replace(mcp, "\"notify\"", "\"foreign\"", 1),
		init + strings.Replace(skills, string(cwdJSON), "\"foreign\"", 1),
		init + "{\"id\":7,\"method\":\"thread/start\"}\n",
	} {
		if body, err := run(cwd, input, "app-server"); err == nil {
			t.Fatalf("foreign discovery accepted: %s", body)
		}
	}
	must("plugin", "remove", "agent-notify@"+market, "--json")
	if body, err := run(cwd, init+skills+mcp, "app-server"); err == nil {
		t.Fatalf("removed plugin still discovered: %s", body)
	}
}

// The probe models only the fixture registry, never native Codex evidence.
// In particular, a missing exact ID must not delete or attest a sibling.
func TestWizardProbeCodexRegistryIsolation(t *testing.T) {
	probe := buildWizardProbe(t)
	profile := t.TempDir()
	t.Setenv("CODEX_HOME", profile)
	run := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(context.Background(), probe, args...)
		return cmd.CombinedOutput()
	}
	mustRun := func(args ...string) []byte {
		t.Helper()
		body, err := run(args...)
		if err != nil {
			t.Fatalf("%v: %s: %v", args, body, err)
		}
		return body
	}
	for _, market := range []string{"agentplugins-one", "agentplugins-two"} {
		root := t.TempDir()
		for rel, body := range map[string]string{
			".agents/plugins/marketplace.json": "{\"name\":\"" + market + "\"}",
			".codex-plugin/plugin.json":        "{\"name\":\"agent-notify\",\"version\":\"1.2.3\"}",
		} {
			path := filepath.Join(root, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
		mustRun("plugin", "marketplace", "add", root, "--json")
		mustRun("plugin", "add", "agent-notify@"+market, "--json")
	}
	check := func(want ...string) {
		t.Helper()
		var listed struct {
			Installed []struct {
				PluginID string
				Version  string
			}
		}
		if err := json.Unmarshal(mustRun("plugin", "list", "--json"), &listed); err != nil {
			t.Fatal(err)
		}
		if len(listed.Installed) != len(want) {
			t.Fatalf("unexpected registry: %+v", listed)
		}
		for _, id := range want {
			found := false
			for _, entry := range listed.Installed {
				if entry.PluginID == id && entry.Version == "1.2.3" {
					found = true
				}
			}
			if !found {
				t.Fatalf("missing %s: %+v", id, listed)
			}
		}
	}
	check("agent-notify@agentplugins-one", "agent-notify@agentplugins-two")
	mustRun("plugin", "remove", "agent-notify@agentplugins-one", "--json")
	mustRun("plugin", "marketplace", "remove", "agentplugins-one", "--json")
	body, err := run("plugin", "remove", "agent-notify@agentplugins-one", "--json")
	if err == nil || !strings.Contains(string(body), "not configured or installed") {
		t.Fatalf("missing exact absence diagnostic: %s: %v", body, err)
	}
	check("agent-notify@agentplugins-two")
}

func writeWizardPackage(t *testing.T, root, probe string) {
	t.Helper()
	body, err := os.ReadFile(probe)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		"plugin.json":                         []byte(`{"$schema":"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json","name":"agent-notify","version":"1.0.0"}`),
		"mcp.json":                            []byte(`{"$schema":"https://agent-plugins.org/schemas/1.0.0/mcp.schema.json","mcpServers":{"agent-notify":{"type":"stdio","command":"./bin/probe","args":[],"env":{}}}}`),
		"skills/agent-notifications/SKILL.md": []byte("---\nname: agent-notifications\ndescription: Wizard CLI e2e\n---\n"),
		"bin/probe":                           body,
	}
	for rel, data := range files {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0600)
		if rel == "bin/probe" {
			mode = 0700
		}
		if err := os.WriteFile(path, data, mode); err != nil {
			t.Fatal(err)
		}
	}
}

func writeWizardPluginBundle(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"bin/codex-hook-wrapper.sh":  "#!/bin/sh\nexit 0\n",
		"bin/codex-hook-wrapper.cmd": "@echo off\r\nexit /b 0\r\n",
		"bin/hook-wrapper.sh":        "#!/bin/sh\nexit 0\n",
		"sounds/task-complete.mp3":   "not-really-audio",
		"config/config.json":         `{"notifications":{}}`,
	}
	for rel, content := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func decodeWizardJSON(t *testing.T, out bytes.Buffer) setupwizard.Result {
	t.Helper()
	var result setupwizard.Result
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("json: %v %s", err, out.String())
	}
	return result
}

func wizardCommandArgs(t *testing.T, cmd []string) []string {
	t.Helper()
	if len(cmd) < 2 || cmd[0] != "setup-notifications" || cmd[1] != "wizard" {
		t.Fatalf("next command: %v", cmd)
	}
	args := append([]string{}, cmd[2:]...)
	for _, arg := range args {
		if arg == "--json" {
			return args
		}
	}
	return append(args, "--json")
}

func plantWizardCLIPendingInstall(t *testing.T, ctx context.Context, control, runtime string, generation uint64) {
	t.Helper()
	plantWizardCLIPendingIntent(t, ctx, control, runtime, generation, portablesetup.Intent{
		Version: 1, SetupIntentID: "pending-install-intent", Action: "install", Stage: "retire-direct",
		ExpectedGeneration: generation,
		Targets:            []portablesetup.IntentTarget{{Client: "codex", Units: []string{"direct-mcp"}}},
	})
}

func plantWizardCLIPendingIntent(t *testing.T, ctx context.Context, control, runtime string, generation uint64, intent portablesetup.Intent) {
	t.Helper()
	if intent.SetupIntentID == "" {
		intent.SetupIntentID = "pending-install-intent"
	}
	payload, err := json.Marshal(intent)
	if err != nil {
		t.Fatal(err)
	}
	path := portablesetup.IntentPath(control)
	res := installruntime.PendingMutation{ID: intent.SetupIntentID, Owner: "existing-installer", IntentRef: path}
	if _, err := installruntime.Commit(ctx, installruntime.Request{
		ControlRoot: control, Owner: "existing-installer", RuntimeRoot: runtime, ConsumerID: "existing",
		RefreshOnly: true, ExpectedGeneration: &generation, Reservation: &res,
		Files: []installruntime.File{{Path: path, Data: append(payload, '\n'), Mode: 0600}},
	}); err != nil {
		t.Fatal(err)
	}
}

func plantWizardCLIPendingJournal(t *testing.T, controlRoot string) {
	t.Helper()
	owned := filepath.Join(filepath.Dir(controlRoot), "uap", "managed")
	opID := "wizard-pending-op"
	staging := filepath.Join(owned, ".agentplugins-staging-"+opID)
	if err := os.MkdirAll(staging, 0700); err != nil {
		t.Fatal(err)
	}
	ops := filepath.Join(filepath.Dir(controlRoot), "uap", "state", "operations")
	manager := dirswap.Manager{JournalDir: ops, Fault: func(phase string) error {
		if phase == dirswap.PhaseBackupPending {
			return errors.New("fixture: leave pending journal")
		}
		return nil
	}}
	receipt, err := manager.Apply(context.Background(), dirswap.Input{
		OperationID: opID, ClientBindingID: "client-binding-1", Sequence: 1,
		OwnedBase: owned, ActivePath: filepath.Join(owned, "plugin"), StagingPath: staging,
		RequireAbsent: true,
	})
	if err == nil || receipt.OperationID != opID {
		t.Fatalf("create pending journal: %+v %v", receipt, err)
	}
}

func plantWizardCLIKernelJournal(t *testing.T, ctx context.Context, control, runtime string) {
	t.Helper()
	hook := filepath.Join(runtime, "kernel-pending-hook")
	if _, err := installruntime.Commit(ctx, installruntime.Request{
		ControlRoot: control, RuntimeRoot: runtime,
		Owner: "existing-installer", ConsumerID: "existing",
		Files: []installruntime.File{{Path: hook, Data: []byte("new"), Mode: 0700}},
		Fault: func(phase string) error {
			if phase == "transaction" {
				return errors.New("crash")
			}
			return nil
		},
	}); err == nil {
		t.Fatal("kernel fault not reached")
	}
	if _, err := os.Lstat(filepath.Join(control, "transaction.json")); err != nil {
		t.Fatal("missing kernel journal")
	}
}

func writeWizardCodexListStub(t *testing.T, dir, listJSON string) string {
	t.Helper()
	path := filepath.Join(dir, "codex-stub")
	script := "#!/bin/sh\ncase \"$*\" in\n  \"plugin list --json\") printf '%s\\n' '" + listJSON + "';;\n  \"plugin remove \"*) echo '{\"ok\":true}';;\n  *) exit 1;;\nesac\n"
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

type wizardCLIEnv struct {
	root, control, runtime, global, probe, pkg, codexHome, claudeConfig, scope string
}

func newWizardCLIEnv(t *testing.T, ctx context.Context, spaced bool) wizardCLIEnv {
	t.Helper()
	root := setupCommandRoot(t)
	if spaced {
		root = filepath.Join(root, "install root")
	}
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	codexName, claudeName := "codex-profile", "claude-profile"
	if spaced {
		codexName, claudeName = "codex home", "claude config"
	}
	env := wizardCLIEnv{
		root:         root,
		control:      filepath.Join(root, "control"),
		runtime:      filepath.Join(root, "runtime"),
		global:       filepath.Join(root, "global", "config.json"),
		probe:        buildWizardProbe(t),
		pkg:          filepath.Join(root, "package"),
		codexHome:    filepath.Join(root, codexName),
		claudeConfig: filepath.Join(root, claudeName),
		scope:        filepath.Join(root, "scope"),
	}
	writeWizardPackage(t, env.pkg, env.probe)
	for _, dir := range []string{filepath.Dir(env.global), env.codexHome, env.claudeConfig, env.scope} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	body, err := os.ReadFile(env.probe)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := installruntime.Commit(ctx, installruntime.Request{
		ControlRoot: env.control, RuntimeRoot: env.runtime, Owner: "existing-installer", ConsumerID: "existing",
		Files: []installruntime.File{
			{Path: filepath.Join(env.runtime, "bin", "claude-notifications"), Data: append(body, []byte(installruntime.WriterProtocolMarker)...), Mode: 0700},
			{Path: filepath.Join(env.runtime, filepath.FromSlash(portable.PlatformPrimary())), Data: append(body, []byte(installruntime.WriterProtocolMarker)...), Mode: 0700},
		},
	}); err != nil {
		t.Fatal(err)
	}
	return env
}

func copyWizardPackage(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode())
	})
	if err != nil {
		t.Fatal(err)
	}
}

func prepareMixedRevisionWizardCLI(t *testing.T, ctx context.Context) (wizardCLIEnv, string, []string) {
	t.Helper()
	env := newWizardCLIEnv(t, ctx, false)
	r1 := filepath.Join(env.root, "package-r1")
	copyWizardPackage(t, env.pkg, r1)
	shared := []string{
		"--hooks", "false", "--control-root", env.control, "--runtime-root", env.runtime,
		"--global-config", env.global, "--codex-home", env.codexHome, "--claude-config", env.claudeConfig,
		"--claude-executable", env.probe, "--codex-executable", env.probe, "--helper", env.probe, "--scope-root", env.scope,
	}
	var out bytes.Buffer
	install := append([]string{"--action", "install", "--agents", "claude,codex", "--package", r1, "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, install, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("install both: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("install both: %+v", got)
	}
	if err := os.WriteFile(filepath.Join(env.pkg, "plugin.json"), []byte(`{"$schema":"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json","name":"agent-notify","version":"1.0.1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	update := append([]string{"--action", "update", "--agents", "codex", "--package", env.pkg, "--yes", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, update, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("update codex: %d %s", code, out.String())
	}
	if got := decodeWizardJSON(t, out); got.Outcome != "completed" {
		t.Fatalf("update codex: %+v", got)
	}
	return env, r1, shared
}

func wizardCLIBinding(t *testing.T, ctx context.Context, root, clientID string) uapinstaller.InspectedBinding {
	t.Helper()
	eng, err := uapinstaller.New(uapinstaller.Config{StateRoot: filepath.Join(root, "uap", "state")})
	if err != nil {
		t.Fatal(err)
	}
	view, err := eng.Inspect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, installation := range view.Installations {
		for _, binding := range installation.Bindings {
			if binding.ClientID == clientID && binding.TargetPath != "" {
				return binding
			}
		}
	}
	t.Fatalf("no live binding for %s under %s", clientID, root)
	return uapinstaller.InspectedBinding{}
}

func inspectWizardCLI(t *testing.T, ctx context.Context, shared []string) setupwizard.Result {
	t.Helper()
	var out bytes.Buffer
	inspect := append([]string{"--action", "inspect", "--json"}, shared...)
	if code := executeSetupWizardWith(ctx, inspect, &out, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("inspect: %d %s", code, out.String())
	}
	return decodeWizardJSON(t, out)
}

func wizardCLINotifyDigest(got setupwizard.Result, client string) string {
	for _, target := range got.Targets {
		if target.Unit == "agent-notify" && target.Client == client {
			return target.TreeDigest
		}
	}
	return ""
}

func TestCursorQualifiedMountsRefusesStackedAncestors(t *testing.T) {
	root := "10 1 8:1 / / rw - ext4 /dev/TEST rw\n"
	profile := "20 10 8:2 / /TEST/profile rw - ext4 /dev/TEST2 rw\n"
	for _, tc := range []struct {
		name, mounts string
		refuse       bool
	}{
		{"unique-ext4", root + profile, false},
		{"non-ext4", root + strings.Replace(profile, "ext4", "tmpfs", 1), true},
		{"profile-ext4-first", root + profile + "21 20 0:1 / /TEST/profile rw - tmpfs tmpfs rw\n", true},
		{"profile-tmpfs-first", root + "21 20 0:1 / /TEST/profile rw - tmpfs tmpfs rw\n" + profile, true},
		{"root-ext4-first", root + "11 10 0:1 / / rw - tmpfs tmpfs rw\n" + profile, true},
		{"root-tmpfs-first", "11 10 0:1 / / rw - tmpfs tmpfs rw\n" + root + profile, true},
		{"same-kind-stacked", root + profile + "21 20 8:3 / /TEST/profile rw - ext4 /dev/TEST3 rw\n", true},
		{"ambiguous-parent-with-unique-deeper", root + "30 10 8:2 / /TEST rw - ext4 /dev/TEST2 rw\n31 30 0:1 / /TEST rw - tmpfs tmpfs rw\n" + profile, true},
		{"unrelated-stacked", root + profile + "30 10 8:2 / /other rw - ext4 /dev/TEST2 rw\n31 30 0:1 / /other rw - tmpfs tmpfs rw\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := cursorQualifiedMounts("/TEST/profile/child", tc.mounts)
			if tc.refuse && !errors.Is(err, setupwizard.ErrRefused) || !tc.refuse && err != nil {
				t.Fatalf("mount metadata decision: %v; refuse=%v", err, tc.refuse)
			}
		})
	}
}
