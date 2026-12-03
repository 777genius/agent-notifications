//go:build linux || darwin

package setupwizard

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/777genius/agent-notifications/internal/agentnotify/portable"
	"github.com/777genius/agent-notifications/internal/agentnotify/portablesetup"
	"github.com/777genius/agent-notifications/internal/installruntime"
)

func TestWizardClaudeSymlinkSkillsRegistersDirectMCP(t *testing.T) {
	ctx := testCtx(t)
	control, runtime, global, primary, _ := managedRuntime(t)
	root := filepath.Dir(control)
	claudeConfig := filepath.Join(root, "claude-profile")
	sharedSkills := filepath.Join(root, "shared-skills")
	for _, dir := range []string{claudeConfig, sharedSkills} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	sentinelSkill := filepath.Join(sharedSkills, "existing-skill.md")
	if err := os.WriteFile(sentinelSkill, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	skillsLink := filepath.Join(claudeConfig, "skills")
	if err := os.Symlink(sharedSkills, skillsLink); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	mcpConfig := filepath.Join(claudeConfig, ".claude.json")

	off, on := false, true
	req := Request{
		Action:       ActionInstall,
		Agents:       []string{"claude"},
		Hooks:        &off,
		AgentNotify:  &on,
		Yes:          true,
		ControlRoot:  control,
		RuntimeRoot:  runtime,
		GlobalConfig: global,
		ClaudeConfig: claudeConfig,
		MCPConfig:    map[string]string{"claude": mcpConfig},
	}

	// Plan succeeds without writing through the symlink.
	plan, err := Plan(ctx, req)
	if err != nil || !plan.Ready {
		t.Fatalf("Plan failed on symlinked Claude skills/: ready=%t outcome=%q reason=%q err=%v", plan.Ready, plan.Result.Outcome, plan.Result.Reason, err)
	}
	if !strings.Contains(plan.Text, "claude-direct-mcp="+mcpConfig) || !strings.Contains(plan.Text, "claude-skill=skipped-symlink") {
		t.Fatalf("Plan text missing direct-mcp annotation: %q", plan.Text)
	}

	// InstallOrUpdate (the /claude-notifications-go:init path) installs and verifies cleanly.
	got, err := InstallOrUpdate(ctx, req, true)
	if err != nil || got.Outcome != "completed" {
		t.Fatalf("InstallOrUpdate failed on symlinked Claude skills/: outcome=%q reason=%q targets=%+v err=%v", got.Outcome, got.Reason, got.Targets, err)
	}
	if len(got.Readiness) != 1 || got.Readiness[0].MCP != "installed" || got.Readiness[0].Restart != "pending" {
		t.Fatalf("unexpected readiness: %+v", got.Readiness)
	}
	foundDirect := false
	for _, target := range got.Targets {
		if target.Client == "claude" && target.Unit == "direct-mcp" && target.Outcome == "completed" {
			foundDirect = true
			if target.ConfigPath != mcpConfig {
				t.Fatalf("direct-mcp ConfigPath = %q, want %q", target.ConfigPath, mcpConfig)
			}
			if len(target.Warnings) == 0 || !strings.Contains(target.Warnings[0], "symlink") {
				t.Fatalf("expected symlink skip warning on target: %+v", target)
			}
		}
	}
	if !foundDirect {
		t.Fatalf("missing completed direct-mcp target: %+v", got.Targets)
	}

	// Verify .claude.json contains the managed MCP server entry.
	raw, err := os.ReadFile(mcpConfig)
	if err != nil {
		t.Fatalf("expected .claude.json to be written: %v", err)
	}
	var doc struct {
		MCPServers map[string]struct {
			Type    string   `json:"type"`
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse .claude.json: %v", err)
	}
	server, ok := doc.MCPServers["agent-notifications"]
	if !ok {
		t.Fatalf("agent-notifications missing from .claude.json: %s", string(raw))
	}
	if server.Type != "stdio" || server.Command != primary || strings.Join(server.Args, " ") != "mcp-server --integration claude" {
		t.Fatalf("unexpected MCP server entry: %+v", server)
	}

	// Verify nothing was written into or through the symlinked skills/ directory.
	linkInfo, err := os.Lstat(skillsLink)
	if err != nil || linkInfo.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("skills symlink was altered: info=%v err=%v", linkInfo, err)
	}
	entries, err := os.ReadDir(sharedSkills)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "existing-skill.md" {
		t.Fatalf("shared skills target was unexpectedly modified: %+v", entries)
	}

	// Re-running InstallOrUpdate with preserveExistingUnits is idempotent.
	second, err := InstallOrUpdate(ctx, req, true)
	if err != nil || second.Outcome != "completed" {
		t.Fatalf("second InstallOrUpdate failed: outcome=%q reason=%q err=%v", second.Outcome, second.Reason, err)
	}

	// Inspect reports MCP installed via direct-mcp.
	inspectReq := req
	inspectReq.Action = ActionInspect
	inspectReq.Yes = false
	view, err := Run(ctx, inspectReq)
	if err != nil || view.Outcome != "completed" {
		t.Fatalf("inspect failed: outcome=%q reason=%q err=%v", view.Outcome, view.Reason, err)
	}
	if len(view.Readiness) != 1 || view.Readiness[0].MCP != "installed" {
		t.Fatalf("inspect readiness = %+v, want MCP=installed", view.Readiness)
	}

	// Update with omitted --agent-notify preserves the direct-mcp unit and succeeds.
	updateReq := req
	updateReq.Action = ActionUpdate
	updateReq.AgentNotify = nil
	updated, err := Run(ctx, updateReq)
	if err != nil || updated.Outcome != "completed" {
		t.Fatalf("update failed: outcome=%q reason=%q err=%v", updated.Outcome, updated.Reason, err)
	}

	// Uninstall removes the direct-mcp registration cleanly without touching skills/.
	uninstallReq := req
	uninstallReq.Action = ActionUninstall
	removed, err := Run(ctx, uninstallReq)
	if err != nil || removed.Outcome != "completed" {
		t.Fatalf("uninstall failed: outcome=%q reason=%q targets=%+v err=%v", removed.Outcome, removed.Reason, removed.Targets, err)
	}
	afterRaw, err := os.ReadFile(mcpConfig)
	if err != nil {
		t.Fatalf("read .claude.json after uninstall: %v", err)
	}
	var afterDoc struct {
		MCPServers map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal(afterRaw, &afterDoc); err != nil {
		t.Fatalf("parse .claude.json after uninstall: %v", err)
	}
	if _, stillPresent := afterDoc.MCPServers["agent-notifications"]; stillPresent {
		t.Fatalf("agent-notifications still present after uninstall: %s", string(afterRaw))
	}
	entries, err = os.ReadDir(sharedSkills)
	if err != nil || len(entries) != 1 || entries[0].Name() != "existing-skill.md" {
		t.Fatalf("shared skills target changed during uninstall: %+v err=%v", entries, err)
	}
}

func TestWizardClaudeSymlinkSafetyStillProtectsManagedPaths(t *testing.T) {
	t.Run("symlinked .claude.json is rejected even when skills/ is a symlink", func(t *testing.T) {
		ctx := testCtx(t)
		control, runtime, global, _, _ := managedRuntime(t)
		root := filepath.Dir(control)
		claudeConfig := filepath.Join(root, "claude-profile")
		sharedSkills := filepath.Join(root, "shared-skills")
		foreignTarget := filepath.Join(root, "foreign.json")
		for _, dir := range []string{claudeConfig, sharedSkills} {
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(foreignTarget, []byte(`{"keep":true}`), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(sharedSkills, filepath.Join(claudeConfig, "skills")); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		mcpLink := filepath.Join(claudeConfig, ".claude.json")
		if err := os.Symlink(foreignTarget, mcpLink); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}

		off, on := false, true
		req := Request{
			Action:       ActionInstall,
			Agents:       []string{"claude"},
			Hooks:        &off,
			AgentNotify:  &on,
			Yes:          true,
			ControlRoot:  control,
			RuntimeRoot:  runtime,
			GlobalConfig: global,
			ClaudeConfig: claudeConfig,
			MCPConfig:    map[string]string{"claude": mcpLink},
		}
		got, err := Run(ctx, req)
		if err == nil || got.Outcome != "incomplete" || got.Reason != "direct_mcp_failed" {
			t.Fatalf("symlinked .claude.json was accepted: outcome=%q reason=%q err=%v", got.Outcome, got.Reason, err)
		}
		raw, err := os.ReadFile(foreignTarget)
		if err != nil || string(raw) != `{"keep":true}` {
			t.Fatalf("symlinked .claude.json target was modified: %q err=%v", string(raw), err)
		}
	})

	t.Run("symlinked claude-config root does not bypass symlink guards", func(t *testing.T) {
		ctx := testCtx(t)
		control, runtime, global, _, _ := managedRuntime(t)
		probe := buildProbe(t)
		root := filepath.Dir(control)
		pkg := filepath.Join(root, "package")
		writePackage(t, pkg, probe)
		realConfig := filepath.Join(root, "real-claude-profile")
		sharedSkills := filepath.Join(root, "shared-skills")
		for _, dir := range []string{realConfig, sharedSkills} {
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(sharedSkills, filepath.Join(realConfig, "skills")); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		configLink := filepath.Join(root, "claude-profile-link")
		if err := os.Symlink(realConfig, configLink); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}

		off, on := false, true
		req := Request{
			Action:           ActionInstall,
			Agents:           []string{"claude"},
			Hooks:            &off,
			AgentNotify:      &on,
			Yes:              true,
			PackageRoot:      pkg,
			ControlRoot:      control,
			RuntimeRoot:      runtime,
			GlobalConfig:     global,
			ClaudeConfig:     configLink,
			ClientExecutable: probe,
			Helper:           probe,
			ClaudeRunner:     listingRunner{configRoot: realConfig},
		}
		got, err := Run(ctx, req)
		if err == nil || got.Outcome == "completed" {
			t.Fatalf("symlinked claude-config root was accepted: outcome=%q reason=%q err=%v", got.Outcome, got.Reason, err)
		}
		if _, statErr := os.Lstat(filepath.Join(realConfig, ".claude.json")); !os.IsNotExist(statErr) {
			t.Fatalf("unexpected .claude.json created through symlinked config root: %v", statErr)
		}
	})

	t.Run("unowned conflicting agent-notify entry in .claude.json fails closed", func(t *testing.T) {
		ctx := testCtx(t)
		control, runtime, global, _, _ := managedRuntime(t)
		root := filepath.Dir(control)
		claudeConfig := filepath.Join(root, "claude-profile")
		sharedSkills := filepath.Join(root, "shared-skills")
		for _, dir := range []string{claudeConfig, sharedSkills} {
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(sharedSkills, filepath.Join(claudeConfig, "skills")); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		mcpConfig := filepath.Join(claudeConfig, ".claude.json")
		existing := `{"mcpServers":{"agent-notifications":{"type":"stdio","command":"/usr/local/bin/custom","args":[]}}}`
		if err := os.WriteFile(mcpConfig, []byte(existing), 0600); err != nil {
			t.Fatal(err)
		}

		off, on := false, true
		req := Request{
			Action:       ActionInstall,
			Agents:       []string{"claude"},
			Hooks:        &off,
			AgentNotify:  &on,
			Yes:          true,
			ControlRoot:  control,
			RuntimeRoot:  runtime,
			GlobalConfig: global,
			ClaudeConfig: claudeConfig,
			MCPConfig:    map[string]string{"claude": mcpConfig},
		}
		got, err := Run(ctx, req)
		if err == nil || got.Outcome != "incomplete" || got.Reason != "direct_mcp_failed" {
			t.Fatalf("unowned conflict was accepted: outcome=%q reason=%q err=%v", got.Outcome, got.Reason, err)
		}
		after, err := os.ReadFile(mcpConfig)
		if err != nil || string(after) != existing {
			t.Fatalf("conflicting .claude.json was overwritten: %q err=%v", string(after), err)
		}
	})
}

func TestWizardNormalClaudeProfileStillUsesUAPProjection(t *testing.T) {
	ctx := testCtx(t)
	control, runtime, global, _, _ := managedRuntime(t)
	probe := buildProbe(t)
	root := filepath.Dir(control)
	pkg := filepath.Join(root, "package")
	writePackage(t, pkg, probe)
	claudeConfig := filepath.Join(root, "claude-profile")
	if err := os.MkdirAll(filepath.Join(claudeConfig, "skills"), 0700); err != nil {
		t.Fatal(err)
	}
	mcpConfig := filepath.Join(claudeConfig, ".claude.json")

	off, on := false, true
	req := Request{
		Action:           ActionInstall,
		Agents:           []string{"claude"},
		Hooks:            &off,
		AgentNotify:      &on,
		Yes:              true,
		PackageRoot:      pkg,
		ControlRoot:      control,
		RuntimeRoot:      runtime,
		GlobalConfig:     global,
		ClaudeConfig:     claudeConfig,
		MCPConfig:        map[string]string{"claude": mcpConfig},
		ClientExecutable: probe,
		Helper:           probe,
		ClaudeRunner:     listingRunner{configRoot: claudeConfig},
	}
	got, err := Run(ctx, req)
	if err != nil || got.Outcome != "completed" {
		t.Fatalf("normal Claude profile install failed: outcome=%q reason=%q err=%v", got.Outcome, got.Reason, err)
	}
	foundUAP := false
	for _, target := range got.Targets {
		if target.Client == "claude" && target.Unit == "agent-notify" && target.Outcome == "completed" {
			foundUAP = true
		}
		if target.Unit == "direct-mcp" {
			t.Fatalf("normal non-symlink Claude profile unexpectedly fell back to direct-mcp: %+v", got.Targets)
		}
	}
	if !foundUAP {
		t.Fatalf("expected UAP agent-notify target on normal Claude profile: %+v", got.Targets)
	}
}

func TestWizardMixedClaudeSymlinkSkillsAndNormalCodex(t *testing.T) {
	ctx := testCtx(t)
	control, runtime, global, primary, _ := managedRuntime(t)
	probe := buildProbe(t)
	root := filepath.Dir(control)
	pkg := filepath.Join(root, "package")
	writePackage(t, pkg, probe)
	claudeConfig := filepath.Join(root, "claude-profile")
	sharedSkills := filepath.Join(root, "shared-skills")
	codexHome := filepath.Join(root, "codex-home")
	for _, dir := range []string{claudeConfig, sharedSkills, codexHome} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(sharedSkills, filepath.Join(claudeConfig, "skills")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	mcpConfig := filepath.Join(claudeConfig, ".claude.json")

	off, on := false, true
	req := Request{
		Action:           ActionInstall,
		Agents:           []string{"claude", "codex"},
		Hooks:            &off,
		AgentNotify:      &on,
		Yes:              true,
		PackageRoot:      pkg,
		ControlRoot:      control,
		RuntimeRoot:      runtime,
		GlobalConfig:     global,
		ClaudeConfig:     claudeConfig,
		CodexHome:        codexHome,
		MCPConfig:        map[string]string{"claude": mcpConfig},
		ClientExecutable: probe,
		Helper:           probe,
	}
	got, err := InstallOrUpdate(ctx, req, true)
	if err != nil || got.Outcome != "completed" {
		t.Fatalf("mixed claude(symlink)+codex InstallOrUpdate failed: outcome=%q reason=%q targets=%+v err=%v", got.Outcome, got.Reason, got.Targets, err)
	}
	var sawClaudeDirect, sawCodexUAP bool
	for _, target := range got.Targets {
		if target.Client == "claude" && target.Unit == "direct-mcp" && target.Outcome == "completed" {
			sawClaudeDirect = true
		}
		if target.Client == "codex" && target.Unit == "agent-notify" && target.Outcome == "completed" {
			sawCodexUAP = true
		}
	}
	if !sawClaudeDirect || !sawCodexUAP {
		t.Fatalf("expected claude direct-mcp and codex agent-notify targets, got: %+v", got.Targets)
	}
	raw, err := os.ReadFile(mcpConfig)
	if err != nil || !strings.Contains(string(raw), primary) {
		t.Fatalf("claude .claude.json missing managed command %q: %q err=%v", primary, string(raw), err)
	}
	entries, err := os.ReadDir(sharedSkills)
	if err != nil || len(entries) != 0 {
		t.Fatalf("claude symlinked skills target was modified: %+v err=%v", entries, err)
	}
}

func TestWizardClaudeSymlinkSkillsOtherProfileUAPDoesNotSuppressFallback(t *testing.T) {
	ctx := testCtx(t)
	control, runtime, global, primary, _ := managedRuntime(t)
	probe := buildProbe(t)
	root := filepath.Dir(control)
	pkg := filepath.Join(root, "package")
	writePackage(t, pkg, probe)

	// Profile A: healthy physical UAP binding in shared installer state.
	profileA := filepath.Join(root, "claude-profile-a")
	if err := os.MkdirAll(filepath.Join(profileA, "skills"), 0700); err != nil {
		t.Fatal(err)
	}
	mcpA := filepath.Join(profileA, ".claude.json")
	off, on := false, true
	reqA := Request{
		Action:           ActionInstall,
		Agents:           []string{"claude"},
		Hooks:            &off,
		AgentNotify:      &on,
		Yes:              true,
		PackageRoot:      pkg,
		ControlRoot:      control,
		RuntimeRoot:      runtime,
		GlobalConfig:     global,
		ClaudeConfig:     profileA,
		MCPConfig:        map[string]string{"claude": mcpA},
		ClientExecutable: probe,
		Helper:           probe,
		ClaudeRunner:     listingRunner{configRoot: profileA},
	}
	gotA, err := Run(ctx, reqA)
	if err != nil || gotA.Outcome != "completed" {
		t.Fatalf("profile A UAP install failed: outcome=%q reason=%q targets=%+v err=%v", gotA.Outcome, gotA.Reason, gotA.Targets, err)
	}
	foundUAP := false
	for _, target := range gotA.Targets {
		if target.Client == "claude" && target.Unit == "agent-notify" && target.Outcome == "completed" {
			foundUAP = true
		}
		if target.Unit == "direct-mcp" {
			t.Fatalf("physical profile A unexpectedly used direct-mcp: %+v", gotA.Targets)
		}
	}
	if !foundUAP {
		t.Fatalf("profile A missing UAP agent-notify target: %+v", gotA.Targets)
	}
	aMCPBefore, aMCPErr := os.ReadFile(mcpA)
	aSkillsBefore, err := os.ReadDir(filepath.Join(profileA, "skills"))
	if err != nil {
		t.Fatal(err)
	}
	var aSkillNames []string
	for _, entry := range aSkillsBefore {
		aSkillNames = append(aSkillNames, entry.Name())
	}

	// Profile B: symlinked skills/ sharing the same installer state.
	profileB := filepath.Join(profileA, "work")
	sharedSkills := filepath.Join(root, "shared-skills-b")
	for _, dir := range []string{profileB, sharedSkills} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(sharedSkills, "existing-skill.md"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sharedSkills, filepath.Join(profileB, "skills")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	mcpB := filepath.Join(profileB, ".claude.json")
	reqB := Request{
		Action:       ActionInstall,
		Agents:       []string{"claude"},
		Hooks:        &off,
		AgentNotify:  &on,
		Yes:          true,
		ControlRoot:  control,
		RuntimeRoot:  runtime,
		GlobalConfig: global,
		ClaudeConfig: profileB,
		MCPConfig:    map[string]string{"claude": mcpB},
	}

	// The live UAP binding is scoped to profile A, never to profile B.
	liveA, err := hasLiveUAPClaudeBinding(ctx, reqA)
	if err != nil || !liveA {
		t.Fatalf("hasLiveUAPClaudeBinding(profile A) = %t err=%v, want true", liveA, err)
	}
	liveB, err := hasLiveUAPClaudeBinding(ctx, reqB)
	if err != nil || liveB {
		t.Fatalf("hasLiveUAPClaudeBinding(profile B) = %t err=%v, want false (profile A must not suppress fallback)", liveB, err)
	}

	planB, err := Plan(ctx, reqB)
	if err != nil || !planB.Ready {
		t.Fatalf("Plan for profile B failed: ready=%t outcome=%q reason=%q err=%v", planB.Ready, planB.Result.Outcome, planB.Result.Reason, err)
	}
	if !strings.Contains(planB.Text, "claude-direct-mcp="+mcpB) {
		t.Fatalf("Plan for profile B missing direct-mcp route: %q", planB.Text)
	}

	gotB, err := InstallOrUpdate(ctx, reqB, true)
	if err != nil || gotB.Outcome != "completed" {
		t.Fatalf("InstallOrUpdate for profile B failed: outcome=%q reason=%q targets=%+v err=%v", gotB.Outcome, gotB.Reason, gotB.Targets, err)
	}
	foundDirect := false
	for _, target := range gotB.Targets {
		if target.Client == "claude" && target.Unit == "direct-mcp" && target.Outcome == "completed" {
			foundDirect = true
			if target.ConfigPath != mcpB {
				t.Fatalf("profile B direct-mcp ConfigPath = %q, want %q", target.ConfigPath, mcpB)
			}
		}
	}
	if !foundDirect {
		t.Fatalf("profile B missing completed direct-mcp target: %+v", gotB.Targets)
	}
	if len(gotB.Readiness) != 1 || gotB.Readiness[0].MCP != "installed" {
		t.Fatalf("profile B readiness = %+v, want MCP=installed", gotB.Readiness)
	}
	rawB, err := os.ReadFile(mcpB)
	if err != nil {
		t.Fatalf("expected profile B .claude.json: %v", err)
	}
	var docB struct {
		MCPServers map[string]struct {
			Type    string   `json:"type"`
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(rawB, &docB); err != nil {
		t.Fatalf("parse profile B .claude.json: %v", err)
	}
	serverB, ok := docB.MCPServers["agent-notifications"]
	if !ok || serverB.Type != "stdio" || serverB.Command != primary || strings.Join(serverB.Args, " ") != "mcp-server --integration claude" {
		t.Fatalf("profile B MCP entry = %+v ok=%t raw=%s", serverB, ok, string(rawB))
	}

	// Profile B's symlinked target and profile A remain untouched.
	sharedEntries, err := os.ReadDir(sharedSkills)
	if err != nil || len(sharedEntries) != 1 || sharedEntries[0].Name() != "existing-skill.md" {
		t.Fatalf("profile B shared skills modified: %+v err=%v", sharedEntries, err)
	}
	aMCPAfter, aMCPErrAfter := os.ReadFile(mcpA)
	if (aMCPErr == nil) != (aMCPErrAfter == nil) || string(aMCPBefore) != string(aMCPAfter) {
		t.Fatalf("profile A .claude.json changed by profile B install: before=%q err=%v after=%q err=%v", string(aMCPBefore), aMCPErr, string(aMCPAfter), aMCPErrAfter)
	}
	aSkillsAfter, err := os.ReadDir(filepath.Join(profileA, "skills"))
	if err != nil || len(aSkillsAfter) != len(aSkillNames) {
		t.Fatalf("profile A skills changed by profile B install: before=%v after=%+v err=%v", aSkillNames, aSkillsAfter, err)
	}
	for i, entry := range aSkillsAfter {
		if entry.Name() != aSkillNames[i] {
			t.Fatalf("profile A skills changed by profile B install: before=%v after=%+v", aSkillNames, aSkillsAfter)
		}
	}
}

func TestWizardClaudeDirectMCPResumeUsesConfirmedRouteWithoutReceipt(t *testing.T) {
	profile := t.TempDir()
	if err := os.Mkdir(filepath.Join(profile, "skills"), 0700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(profile, ".claude.json")
	agents := []portable.Integration{portable.Claude}
	intent := portablesetup.Intent{Stage: "confirmed", Targets: []portablesetup.IntentTarget{{
		Client: "claude", Profile: profile, Units: []string{"direct-mcp"}, MCPConfig: config,
	}}}
	req := Request{Action: ActionInstall, Agents: []string{"claude"}}
	restored, _, err := restoreOmittedFromIntent(req, agents, intent)
	if err != nil {
		t.Fatal(err)
	}
	uap, direct, err := splitClaudeDirectMCP(testCtx(t), restored, agents)
	if err != nil || !direct || len(uap) != 0 || claudeDirectMCPConfigPath(restored) != config {
		t.Fatalf("resume must use the confirmed direct MCP target, got uap=%v direct=%t err=%v", uap, direct, err)
	}
}

func TestWizardClaudeDirectMCPSurvivesSkillsSymlinkToPhysical(t *testing.T) {
	ctx := testCtx(t)
	control, runtime, global, primary, _ := managedRuntime(t)
	root := filepath.Dir(control)
	claudeConfig := filepath.Join(root, "claude-profile")
	sharedSkills := filepath.Join(root, "shared-skills")
	for _, dir := range []string{claudeConfig, sharedSkills} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(sharedSkills, "existing-skill.md"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	skillsLink := filepath.Join(claudeConfig, "skills")
	if err := os.Symlink(sharedSkills, skillsLink); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	mcpConfig := filepath.Join(claudeConfig, ".claude.json")
	off, on := false, true
	req := Request{
		Action:       ActionInstall,
		Agents:       []string{"claude"},
		Hooks:        &off,
		AgentNotify:  &on,
		Yes:          true,
		ControlRoot:  control,
		RuntimeRoot:  runtime,
		GlobalConfig: global,
		ClaudeConfig: claudeConfig,
		MCPConfig:    map[string]string{"claude": mcpConfig},
	}
	got, err := InstallOrUpdate(ctx, req, true)
	if err != nil || got.Outcome != "completed" {
		t.Fatalf("initial direct InstallOrUpdate failed: outcome=%q reason=%q targets=%+v err=%v", got.Outcome, got.Reason, got.Targets, err)
	}
	assertDirectRegistered := func(stage string) {
		t.Helper()
		raw, err := os.ReadFile(mcpConfig)
		if err != nil {
			t.Fatalf("%s: read .claude.json: %v", stage, err)
		}
		var doc struct {
			MCPServers map[string]struct {
				Command string `json:"command"`
			} `json:"mcpServers"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("%s: parse .claude.json: %v", stage, err)
		}
		server, ok := doc.MCPServers["agent-notifications"]
		if !ok || server.Command != primary {
			t.Fatalf("%s: agent-notifications entry = %+v ok=%t raw=%s", stage, server, ok, string(raw))
		}
	}
	assertDirectRegistered("initial install")
	if !hasInstalledClaudeDirectMCP(ctx, req) {
		t.Fatal("expected owned direct MCP while skills/ is a symlink")
	}

	// Replace the skills/ symlink with a physical directory.
	if err := os.Remove(skillsLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(skillsLink, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillsLink, "keep.txt"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if claudeSkillsDirIsSymlink(claudeConfig) {
		t.Fatal("skills/ still reported as symlink after physical replacement")
	}
	if !hasInstalledClaudeDirectMCP(ctx, req) {
		t.Fatal("owned direct MCP no longer recognized after skills/ became physical")
	}

	// Inspect still recognizes the owned direct registration.
	inspectReq := req
	inspectReq.Action = ActionInspect
	inspectReq.Yes = false
	view, err := Run(ctx, inspectReq)
	if err != nil || view.Outcome != "completed" {
		t.Fatalf("inspect after physical transition failed: outcome=%q reason=%q err=%v", view.Outcome, view.Reason, err)
	}
	if len(view.Readiness) != 1 || view.Readiness[0].MCP != "installed" {
		t.Fatalf("inspect readiness after physical transition = %+v, want MCP=installed", view.Readiness)
	}
	foundInspectDirect := false
	for _, target := range view.Targets {
		if target.Client == "claude" && target.Unit == "direct-mcp" && target.Outcome == "installed" {
			foundInspectDirect = true
		}
	}
	if !foundInspectDirect {
		t.Fatalf("inspect missing installed direct-mcp target after physical transition: %+v", view.Targets)
	}

	// Plan + Update with omitted --agent-notify still route to direct MCP.
	updateReq := req
	updateReq.Action = ActionUpdate
	updateReq.AgentNotify = nil
	plan, err := Plan(ctx, updateReq)
	if err != nil || !plan.Ready {
		t.Fatalf("update Plan after physical transition failed: ready=%t outcome=%q reason=%q err=%v", plan.Ready, plan.Result.Outcome, plan.Result.Reason, err)
	}
	if !strings.Contains(plan.Text, "claude-direct-mcp="+mcpConfig) {
		t.Fatalf("update Plan missing direct-mcp route after physical transition: %q", plan.Text)
	}
	updated, err := Run(ctx, updateReq)
	if err != nil || updated.Outcome != "completed" {
		t.Fatalf("update after physical transition failed: outcome=%q reason=%q targets=%+v err=%v", updated.Outcome, updated.Reason, updated.Targets, err)
	}
	foundUpdateDirect := false
	for _, target := range updated.Targets {
		if target.Client == "claude" && target.Unit == "direct-mcp" && target.Outcome == "completed" {
			foundUpdateDirect = true
		}
		if target.Unit == "agent-notify" && target.Outcome == "completed" {
			t.Fatalf("update after physical transition unexpectedly used UAP route: %+v", updated.Targets)
		}
	}
	if !foundUpdateDirect {
		t.Fatalf("update missing completed direct-mcp target after physical transition: %+v", updated.Targets)
	}
	assertDirectRegistered("update")

	// Repair still recognizes the owned direct registration.
	repairReq := req
	repairReq.Action = ActionRepair
	repaired, err := Run(ctx, repairReq)
	if err != nil || repaired.Outcome != "completed" {
		t.Fatalf("repair after physical transition failed: outcome=%q reason=%q targets=%+v err=%v", repaired.Outcome, repaired.Reason, repaired.Targets, err)
	}
	assertDirectRegistered("repair")

	// InstallOrUpdate verification still passes after the transition.
	again, err := InstallOrUpdate(ctx, req, true)
	if err != nil || again.Outcome != "completed" {
		t.Fatalf("InstallOrUpdate after physical transition failed: outcome=%q reason=%q targets=%+v err=%v", again.Outcome, again.Reason, again.Targets, err)
	}
	if len(again.Readiness) != 1 || again.Readiness[0].MCP != "installed" {
		t.Fatalf("InstallOrUpdate readiness after physical transition = %+v, want MCP=installed", again.Readiness)
	}
	assertDirectRegistered("InstallOrUpdate")

	// Uninstall still removes the owned direct registration cleanly.
	uninstallReq := req
	uninstallReq.Action = ActionUninstall
	removed, err := Run(ctx, uninstallReq)
	if err != nil || removed.Outcome != "completed" {
		t.Fatalf("uninstall after physical transition failed: outcome=%q reason=%q targets=%+v err=%v", removed.Outcome, removed.Reason, removed.Targets, err)
	}
	afterRaw, err := os.ReadFile(mcpConfig)
	if err != nil {
		t.Fatalf("read .claude.json after uninstall: %v", err)
	}
	var afterDoc struct {
		MCPServers map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal(afterRaw, &afterDoc); err != nil {
		t.Fatalf("parse .claude.json after uninstall: %v", err)
	}
	if _, stillPresent := afterDoc.MCPServers["agent-notifications"]; stillPresent {
		t.Fatalf("agent-notifications still present after uninstall: %s", string(afterRaw))
	}
	if hasInstalledClaudeDirectMCP(ctx, req) {
		t.Fatal("owned direct MCP still reported after uninstall")
	}
	keep, err := os.ReadFile(filepath.Join(skillsLink, "keep.txt"))
	if err != nil || string(keep) != "keep" {
		t.Fatalf("physical skills/ marker changed: %q err=%v", string(keep), err)
	}
	sharedEntries, err := os.ReadDir(sharedSkills)
	if err != nil || len(sharedEntries) != 1 || sharedEntries[0].Name() != "existing-skill.md" {
		t.Fatalf("former shared skills target changed: %+v err=%v", sharedEntries, err)
	}
}

func claudeRouteTestRequest(t *testing.T, symlinkSkills bool) Request {
	t.Helper()
	control, runtime, global, _, _ := managedRuntime(t)
	profile := t.TempDir()
	skills := filepath.Join(profile, "skills")
	if symlinkSkills {
		if err := os.Symlink(t.TempDir(), skills); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
	} else if err := os.Mkdir(skills, 0700); err != nil {
		t.Fatal(err)
	}
	return Request{
		Action: ActionInstall, Agents: []string{"claude"}, Hooks: boolPtr(false),
		ControlRoot: control, RuntimeRoot: runtime, GlobalConfig: global, ClaudeConfig: profile,
	}
}

func TestWizardClaudePlanFreezesRouteAcrossSkillsChanges(t *testing.T) {
	t.Run("confirmed direct MCP with physical skills", func(t *testing.T) {
		ctx := testCtx(t)
		req := claudeRouteTestRequest(t, true)
		plan, err := Plan(ctx, req)
		if err != nil || !plan.Ready || !strings.Contains(plan.Text, "claude-direct-mcp=") {
			t.Fatalf("direct plan: %+v %v", plan, err)
		}
		skills := filepath.Join(req.ClaudeConfig, "skills")
		if err := os.Remove(skills); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(skills, 0700); err != nil {
			t.Fatal(err)
		}
		plan.Request.Yes = true
		got, err := Run(ctx, plan.Request)
		if err != nil || got.Outcome != "completed" || !hasInstalledClaudeDirectMCP(ctx, req) {
			t.Fatalf("confirmed direct MCP: %+v %v", got, err)
		}
	})

	t.Run("confirmed UAP with symlinked skills", func(t *testing.T) {
		ctx := testCtx(t)
		req := claudeRouteTestRequest(t, false)
		req.PackageRoot = filepath.Join(filepath.Dir(req.ControlRoot), "package")
		req.Helper = buildProbe(t)
		req.ClientExecutable = req.Helper
		req.ClaudeRunner = listingRunner{configRoot: req.ClaudeConfig}
		writePackage(t, req.PackageRoot, req.Helper)
		plan, err := Plan(ctx, req)
		if err != nil || !plan.Ready || strings.Contains(plan.Text, "claude-direct-mcp=") {
			t.Fatalf("UAP plan: %+v %v", plan, err)
		}
		skills := filepath.Join(req.ClaudeConfig, "skills")
		if err := os.Remove(skills); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(t.TempDir(), skills); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		plan.Request.Yes = true
		got, err := Run(ctx, plan.Request)
		if err == nil || got.Outcome == "completed" || hasInstalledClaudeDirectMCP(ctx, req) {
			t.Fatalf("confirmed UAP switched routes after skills changed: %+v %v", got, err)
		}
	})
}

func TestInstallOrUpdateClaudeConfigSnapshotSkipsPackageFetch(t *testing.T) {
	req := claudeRouteTestRequest(t, true)
	req.Yes = true
	req.EnvClaudeConfig, req.ClaudeConfig = req.ClaudeConfig, ""
	req.DefaultReleaseVersion = "1.43.0"
	called := false
	req.PackageFetcher = func(context.Context, string) ([]byte, error) {
		called = true
		return nil, errors.New("unexpected release package fetch")
	}
	got, err := InstallOrUpdate(testCtx(t), req, true)
	if err != nil || got.Outcome != "completed" || called {
		t.Fatalf("install with CLAUDE_CONFIG_DIR: outcome=%q reason=%q fetched=%t err=%v", got.Outcome, got.Reason, called, err)
	}
	if _, err := os.Stat(filepath.Join(req.EnvClaudeConfig, ".claude.json")); err != nil {
		t.Fatal(err)
	}
}

func TestInstallOrUpdateClaudeDirectWithoutContextDeadline(t *testing.T) {
	req := claudeRouteTestRequest(t, true)
	req.Yes = true
	for _, phase := range []string{"install", "reinstall"} {
		t.Run(phase, func(t *testing.T) {
			got, err := InstallOrUpdate(context.Background(), req, true)
			if err != nil || got.Outcome != "completed" {
				t.Fatalf("direct MCP with no caller deadline: %+v %v", got, err)
			}
			if verified, err := verifyInstallOrUpdate(context.Background(), req, got); err != nil || verified.Outcome != "completed" {
				t.Fatalf("verify direct MCP with no caller deadline: %+v %v", verified, err)
			}
		})
	}
}

func TestWizardClaudeFallbackReceiptPreservesConfigFailure(t *testing.T) {
	for _, problem := range []string{"invalid JSON", "directory", "symlink"} {
		t.Run(problem, func(t *testing.T) {
			ctx := testCtx(t)
			req := claudeRouteTestRequest(t, true)
			req.Yes = true
			if installed, err := Run(ctx, req); err != nil || installed.Outcome != "completed" {
				t.Fatalf("install fallback: %+v %v", installed, err)
			}
			skills := filepath.Join(req.ClaudeConfig, "skills")
			if err := os.Remove(skills); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(skills, 0700); err != nil {
				t.Fatal(err)
			}
			config := filepath.Join(req.ClaudeConfig, ".claude.json")
			switch problem {
			case "invalid JSON":
				if err := os.WriteFile(config, []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Remove(config); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(config, 0700); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				original := filepath.Join(req.ClaudeConfig, "original.json")
				if err := os.Rename(config, original); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(original, config); err != nil {
					t.Fatal(err)
				}
			}
			for _, action := range []Action{ActionUpdate, ActionRepair, ActionUninstall} {
				retry := req
				retry.Action, retry.Hooks = action, nil
				got, err := Run(ctx, retry)
				if err == nil || got.Outcome != "incomplete" || got.Reason != "direct_mcp_failed" ||
					!slices.ContainsFunc(got.Targets, func(target TargetResult) bool {
						return target.Unit == "direct-mcp" && target.ConfigPath == config && target.Outcome == "incomplete"
					}) {
					t.Fatalf("%s must report the fallback config failure: %+v %v", action, got, err)
				}
			}
		})
	}
}

func TestWizardRetainedUpdateAppliesSelectedClaudeDirectMCP(t *testing.T) {
	ctx := testCtx(t)
	req, statePath, sentinel, _ := prepareRetainedCodexWizard(t, ctx)
	claude := Request{
		Action: ActionInstall, Agents: []string{"claude"}, Yes: true, Hooks: boolPtr(false),
		ControlRoot: req.ControlRoot, RuntimeRoot: req.RuntimeRoot, ClaudeConfig: t.TempDir(),
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(claude.ClaudeConfig, "skills")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if got, err := Run(ctx, claude); err != nil || got.Outcome != "completed" {
		t.Fatalf("install fallback: %+v %v", got, err)
	}
	config := filepath.Join(claude.ClaudeConfig, ".claude.json")
	// Leave the receipt intact and remove the transport so applying Update is observable.
	if err := os.WriteFile(config, []byte(`{"keep":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	req.Action, req.Agents, req.ClaudeConfig = ActionUpdate, []string{"claude", "codex"}, claude.ClaudeConfig
	plan, err := Plan(ctx, req)
	if err != nil || !plan.Ready || !strings.Contains(plan.Text, "metadata-only") || !strings.Contains(plan.Text, "claude-direct-mcp=") {
		t.Fatalf("mixed update plan: %+v %v", plan, err)
	}
	plan.Request.Yes = true
	got, err := Run(ctx, plan.Request)
	if err != nil || got.Outcome != "completed" || got.Reason != "retained_source_updated" ||
		!slices.ContainsFunc(got.Targets, func(target TargetResult) bool {
			return target.Client == "claude" && target.Unit == "direct-mcp" && target.Outcome == "completed"
		}) {
		t.Fatalf("mixed retained update: %+v %v", got, err)
	}
	if body, err := os.ReadFile(config); err != nil || !strings.Contains(string(body), "agent-notifications") {
		t.Fatalf("Claude MCP transport was not restored: %q %v", body, err)
	}
	if got := installationIDFromState(t, statePath); got != req.InstallationID || len(LiveNotifyClients(req.ControlRoot, req.Agents)) != 0 {
		t.Fatalf("retained installation changed identity or gained a UAP binding: %s", got)
	}
	if body, err := os.ReadFile(sentinel); err != nil || string(body) != "retain\n" {
		t.Fatalf("retained data changed: %q %v", body, err)
	}
}

func TestWizardClaudeResumeKeepsUAPRemovalRoute(t *testing.T) {
	ctx := testCtx(t)
	req := claudeRouteTestRequest(t, false)
	req.Yes = true
	req.PackageRoot = filepath.Join(filepath.Dir(req.ControlRoot), "package")
	req.Helper = buildProbe(t)
	req.ClientExecutable = req.Helper
	req.ClaudeRunner = listingRunner{configRoot: req.ClaudeConfig}
	writePackage(t, req.PackageRoot, req.Helper)
	installed, err := Run(ctx, req)
	if err != nil || installed.Outcome != "completed" {
		t.Fatalf("install UAP Claude: %+v %v", installed, err)
	}
	req.Action, req.InstallationID = ActionUninstall, installed.InstallationID
	snap, err := installruntime.ReadInstalledSnapshot(req.ControlRoot)
	if err != nil {
		t.Fatal(err)
	}
	mat, err := materializer(req, snap, req.RuntimeRoot)
	if err != nil {
		t.Fatal(err)
	}
	id, err := identity(req, snap, req.RuntimeRoot, mat, false)
	if err != nil {
		t.Fatal(err)
	}
	agents := []portable.Integration{portable.Claude}
	if err := reserveClientBindings(&req, mat, agents); err != nil {
		t.Fatal(err)
	}
	if err := prepareUninstallBindings(&req, snap, mat, id, agents); err != nil {
		t.Fatal(err)
	}
	targets := attachKnownReceipts(req, snap, req.RuntimeRoot, wizardIntentTargets(req, nil, agents))
	targets[0].Units = []string{"direct-mcp"}
	plantPendingIntent(t, ctx, req.ControlRoot, req.RuntimeRoot, installed.Generation, portablesetup.Intent{
		Version: 1, Action: "uninstall", Stage: "revoke-locator", ExpectedGeneration: installed.Generation,
		Targets: targets,
	})
	retry := Request{Action: ActionUninstall, ControlRoot: req.ControlRoot, RuntimeRoot: req.RuntimeRoot,
		ClientExecutable: req.ClientExecutable, Helper: req.Helper, ClaudeRunner: req.ClaudeRunner}
	got, err := Run(ctx, retry)
	if err != nil || got.Outcome != "completed" || !got.DataRetained ||
		!slices.ContainsFunc(got.Targets, func(target TargetResult) bool {
			return target.Client == "claude" && target.Unit == "agent-notify" && target.Outcome == "completed"
		}) {
		t.Fatalf("resume UAP removal: %+v %v", got, err)
	}
	snap, err = installruntime.ReadInstalledSnapshot(req.ControlRoot)
	if err != nil || snap.Ledger.PendingMutation != nil || len(LiveNotifyClients(req.ControlRoot, []string{"claude"})) != 0 {
		t.Fatalf("resume did not finish UAP removal: pending=%+v err=%v", snap.Ledger.PendingMutation, err)
	}
}

// A profile that turns into a symlink (or disappears) after a fallback
// install must not make uninstall report success while the MCP entry stays.
func TestWizardClaudeSymlinkFallbackUninstallAfterProfileBecomesSymlink(t *testing.T) {
	ctx := testCtx(t)
	control, runtime, global, _, _ := managedRuntime(t)
	root := filepath.Dir(control)
	claudeConfig := filepath.Join(root, "claude-profile")
	sharedSkills := filepath.Join(root, "shared-skills")
	dotfiles := filepath.Join(root, "dotfiles-profile")
	mcpConfig := filepath.Join(root, "claude.json")
	for _, dir := range []string{claudeConfig, sharedSkills, dotfiles} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(sharedSkills, filepath.Join(claudeConfig, "skills")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	off, on := false, true
	req := Request{
		Action:       ActionInstall,
		Agents:       []string{"claude"},
		Hooks:        &off,
		AgentNotify:  &on,
		Yes:          true,
		ControlRoot:  control,
		RuntimeRoot:  runtime,
		GlobalConfig: global,
		ClaudeConfig: claudeConfig,
		MCPConfig:    map[string]string{"claude": mcpConfig},
	}
	if got, err := InstallOrUpdate(ctx, req, true); err != nil || got.Outcome != "completed" {
		t.Fatalf("install failed: outcome=%q reason=%q err=%v", got.Outcome, got.Reason, err)
	}

	if err := os.RemoveAll(claudeConfig); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dotfiles, claudeConfig); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	uninstall := req
	uninstall.Action = ActionUninstall
	got, err := Run(ctx, uninstall)
	raw, readErr := os.ReadFile(mcpConfig)
	if readErr != nil {
		t.Fatalf("read MCP config: %v", readErr)
	}
	stillRegistered := strings.Contains(string(raw), "agent-notifications")
	if stillRegistered && err == nil && got.Outcome == "completed" {
		t.Fatalf("uninstall reported success but the MCP entry is still registered: %s", raw)
	}
	if !stillRegistered && (err != nil || got.Outcome != "completed") {
		t.Fatalf("entry removed but uninstall failed: outcome=%q reason=%q err=%v", got.Outcome, got.Reason, err)
	}
	if stillRegistered && got.Outcome == "unchanged" {
		t.Fatalf("uninstall silently ignored the registration: reason=%q", got.Reason)
	}
}
