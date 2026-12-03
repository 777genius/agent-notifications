//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/777genius/agent-notifications/internal/agentnotify/portable"
	"github.com/777genius/agent-notifications/internal/agentnotify/setupwizard"
	"github.com/777genius/agent-notifications/internal/installruntime"
)

func TestSetupWizardCLIClaudeSymlinkSkillsInstallOrUpdate(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	root := setupCommandRoot(t)
	control := filepath.Join(root, "control")
	runtimeRoot := filepath.Join(root, "runtime")
	global := filepath.Join(root, "global", "config.json")
	pluginRoot := filepath.Join(root, "plugin")
	claudeConfig := filepath.Join(root, "claude-profile")
	sharedSkills := filepath.Join(root, "shared-skills")
	for _, dir := range []string{filepath.Dir(global), pluginRoot, claudeConfig, sharedSkills} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	skillsLink := filepath.Join(claudeConfig, "skills")
	if err := os.Symlink(sharedSkills, skillsLink); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	mcpConfig := filepath.Join(claudeConfig, ".claude.json")
	primary := filepath.Join(runtimeRoot, "bin", "claude-notifications")
	if _, err := installruntime.Commit(ctx, installruntime.Request{
		ControlRoot: control,
		RuntimeRoot: runtimeRoot,
		Owner:       "existing-installer",
		ConsumerID:  "existing",
		Files: []installruntime.File{
			{Path: primary, Data: []byte(installruntime.WriterProtocolMarker), Mode: 0700},
			{Path: filepath.Join(runtimeRoot, filepath.FromSlash(portable.PlatformPrimary())), Data: []byte(installruntime.WriterProtocolMarker), Mode: 0700},
		},
	}); err != nil {
		t.Fatal(err)
	}

	args := []string{
		"--action", "install", "--install-or-update",
		"--agents", "claude", "--hooks", "false", "--agent-notify", "true", "--yes",
		"--plugin-root", pluginRoot, "--helper", primary,
		"--control-root", control, "--runtime-root", runtimeRoot, "--global-config", global,
		"--claude-config", claudeConfig, "--claude-mcp-config", mcpConfig,
	}

	// JSON output matches the issue #697 reproduction command.
	var jsonBuf bytes.Buffer
	if code := executeSetupWizardWith(ctx, append(append([]string{}, args...), "--json"), &jsonBuf, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("wizard --json failed (exit %d): %s", code, jsonBuf.String())
	}
	var got setupwizard.Result
	if err := json.Unmarshal(jsonBuf.Bytes(), &got); err != nil {
		t.Fatalf("parse JSON result: %v\n%s", err, jsonBuf.String())
	}
	if got.Outcome != "completed" {
		t.Fatalf("outcome = %q reason = %q, want completed", got.Outcome, got.Reason)
	}
	if len(got.Readiness) != 1 || got.Readiness[0].MCP != "installed" {
		t.Fatalf("readiness = %+v, want MCP=installed", got.Readiness)
	}

	// Human-readable output reports MCP registration and the skipped-skill warning.
	var textBuf bytes.Buffer
	if code := executeSetupWizardWith(ctx, args, &textBuf, io.Discard, strings.NewReader(""), false); code != 0 {
		t.Fatalf("wizard human output failed (exit %d): %s", code, textBuf.String())
	}
	for _, want := range []string{
		"Installation complete",
		"Claude - MCP registration: installed",
		"MCP config: " + mcpConfig,
		"Warning: Claude portable skill projection skipped because the Claude skills directory is a symlink",
	} {
		if !strings.Contains(textBuf.String(), want) {
			t.Fatalf("human output missing %q:\n%s", want, textBuf.String())
		}
	}

	// Symlink target directory remains untouched.
	entries, err := os.ReadDir(sharedSkills)
	if err != nil || len(entries) != 0 {
		t.Fatalf("shared skills target was unexpectedly modified: %+v err=%v", entries, err)
	}
}
