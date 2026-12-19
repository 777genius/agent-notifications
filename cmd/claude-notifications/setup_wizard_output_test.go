package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/777genius/agent-notifications/internal/agentnotify/setupwizard"
)

// Regression: a completed registration used to look ready despite unobserved
// permission/delivery, and restart printed an empty shell command.
func TestSetupWizardHumanInstallationSummary(t *testing.T) {
	result := setupwizard.Result{Action: "install", Outcome: "completed", Generation: 12, InstallationID: "private-id",
		Targets:     []setupwizard.TargetResult{{Client: "codex", Unit: "agent-notify", Outcome: "completed", Profile: "profile-secret", TreeDigest: "digest-secret", Reason: "client-private-id"}},
		Readiness:   []setupwizard.ReadinessFact{{Client: "codex", Runtime: "installed", Hooks: "not_checked", MCP: "installed", Permission: "not_checked", Restart: "pending", Delivery: "not_verified"}},
		NextActions: []setupwizard.NextAction{{Kind: "restart-client", Agents: []string{"codex"}}, {Kind: "request-permission", Agents: []string{"codex"}, Command: []string{"setup-notifications", "request-permission", "--control-root", "/tmp/path with spaces"}}, {Kind: "test-notification", Agents: []string{"codex"}, Command: []string{"notify"}}},
	}
	var out bytes.Buffer
	if code := writeSetupWizardResult(&out, false, result, nil); code != 0 {
		t.Fatalf("exit %d", code)
	}
	for _, want := range []string{"Installation complete", "Codex", "Permission: not checked", "Restart: required", "Delivery: not verified", "Restart Codex (exit and reopen)", "grant it if needed", "Ask Codex to send a test notification using the notify tool."} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q: %s", want, out.String())
		}
	}
	for _, forbidden := range []string{"generation=", "private-id", "profile-secret", "digest-secret", "client-private-id", "Ready to use", "next restart-client:", "'notify'", "/hooks"} {
		if strings.Contains(out.String(), forbidden) {
			t.Errorf("misleading/technical %q: %s", forbidden, out.String())
		}
	}
	// JSON still preserves the operator contract including exact argv and identities.
	out.Reset()
	if code := writeSetupWizardResult(&out, true, result, nil); code != 0 {
		t.Fatalf("json exit %d", code)
	}
	var got setupwizard.Result
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Generation != 12 || got.InstallationID != "private-id" || got.Targets[0].TreeDigest != "digest-secret" || got.NextActions[1].Command[3] != "/tmp/path with spaces" {
		t.Fatalf("lost diagnostics: %+v", got)
	}
}

// Regression: known permission must not trigger repeated grant instructions;
// hook trust applies to hooks installation, never an MCP-only registration.
func TestSetupWizardHumanPermissionAndHookTrust(t *testing.T) {
	for _, permission := range []string{"allowed", "granted", "not_checked", "denied"} {
		t.Run(permission, func(t *testing.T) {
			result := setupwizard.Result{Action: "install", Outcome: "completed", Targets: []setupwizard.TargetResult{{Client: "codex", Unit: "hooks", Outcome: "completed", Warnings: []string{setupwizard.CodexTrustManualWarning}}}, Readiness: []setupwizard.ReadinessFact{{Client: "codex", Permission: permission}}, NextActions: []setupwizard.NextAction{{Kind: "request-permission", Command: []string{"grant-command"}}}}
			var out bytes.Buffer
			writeSetupWizardResult(&out, false, result, nil)
			known := permission == "allowed" || permission == "granted"
			if strings.Contains(out.String(), "grant-command") == known {
				t.Fatalf("grant instruction: %s", out.String())
			}
			if !strings.Contains(out.String(), "run /hooks") {
				t.Fatalf("missing trust: %s", out.String())
			}
		})
	}
}

// Regression: partial/conflicting installation or removal must not claim ready.
func TestSetupWizardHumanIncompleteAndRemoval(t *testing.T) {
	for _, outcome := range []string{"failed", "incomplete", "conflict", "invalid", "cancelled"} {
		t.Run(outcome, func(t *testing.T) {
			var out bytes.Buffer
			r := setupwizard.Result{Action: "install", Outcome: outcome, Reason: "fixture_reason", Command: []string{"setup-notifications", "wizard", "--action", "repair"}}
			code := writeSetupWizardResult(&out, false, r, nil)
			if code != r.ExitCode() {
				t.Fatalf("exit %d", code)
			}
			if strings.Contains(out.String(), "Installation complete") || (outcome != "cancelled" && (!strings.Contains(out.String(), "Setup incomplete:") || strings.Contains(out.String(), "fixture_reason") || strings.Contains(out.String(), "retry:"))) {
				t.Fatalf("lost failure: %s", out.String())
			}
		})
	}
	var out bytes.Buffer
	r := setupwizard.Result{Action: "uninstall", Outcome: "completed", DataRetained: true, Targets: []setupwizard.TargetResult{{Client: "codex", Unit: "hooks", Outcome: "completed"}}}
	writeSetupWizardResult(&out, false, r, nil)
	if !strings.Contains(out.String(), "Removal complete") || !strings.Contains(out.String(), "hooks: removed") || strings.Contains(out.String(), "/hooks") || strings.Contains(out.String(), "hooks: installed") {
		t.Fatal(out.String())
	}
	for _, row := range []struct {
		name, action, outcome, unit, targetOutcome string
		want                                       []string
	}{
		{"cursor install path", "install", "completed", "agent-notify", "completed", []string{"Cursor", "MCP config: /TEST/My  Project/ config .json", "Restart Cursor (exit and reopen)"}},
		{"cursor inspect path", "inspect", "completed", "agent-notify", "installed", []string{"Cursor", "MCP config: /TEST/My  Project/ config .json"}},
		{"cursor activation failure", "install", "incomplete", "agent-notify", "activation_failed", []string{"Cursor activation failed.", "Cursor  registration saved; activation failed"}},
		{"partial hooks removal", "uninstall", "incomplete", "hooks", "completed", []string{"Cursor  hooks removed", "Codex  needs inspection"}},
		{"partial tool removal", "uninstall", "incomplete", "agent-notify", "completed", []string{"Cursor  removed", "Codex  needs inspection"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			var out bytes.Buffer
			result := setupwizard.Result{Action: row.action, Outcome: row.outcome, Targets: []setupwizard.TargetResult{
				{Client: "cursor", Unit: row.unit, Outcome: row.targetOutcome, Materialization: "materialized", ConfigPath: "/TEST/My  Project/\nconfig\u009b.json"},
				{Client: "codex", Unit: "agent-notify", Outcome: "failed"},
			}}
			if row.outcome == "completed" && row.action == "install" {
				result.NextActions = []setupwizard.NextAction{{Kind: "restart-client", Agents: []string{"cursor"}}}
			}
			writeSetupWizardResult(&out, false, result, nil)
			for _, want := range row.want {
				if !strings.Contains(out.String(), want) {
					t.Fatalf("missing %q: %s", want, out.String())
				}
			}
			if strings.Contains(out.String(), "Selected client") || strings.ContainsRune(out.String(), '\u009b') || strings.ContainsRune(out.String(), '\x1b') {
				t.Fatalf("ambiguous client or terminal control: %q", out.String())
			}
			if row.action == "uninstall" && (strings.Contains(out.String(), "hooks installed") || strings.Contains(out.String(), "activation verified") || strings.Contains(out.String(), "registration saved")) {
				t.Fatalf("removal described installation: %s", out.String())
			}
		})
	}
}

// Maintenance failure stays visible in both CLI contracts without failing a
// committed installation or contaminating JSON with human summary lines.
func TestSetupWizardMaintenanceWarningOutput(t *testing.T) {
	warning := "runtime committed; native registration reconciliation incomplete: registration unavailable"
	var result setupwizard.Result
	if err := json.Unmarshal([]byte(`{"action":"install","outcome":"completed","targets":[{"client":"codex","unit":"hooks","outcome":"completed","warnings":["runtime committed; native registration reconciliation incomplete: registration unavailable"]}]}`), &result); err != nil {
		t.Fatal(err)
	}
	for _, jsonOut := range []bool{false, true} {
		var out bytes.Buffer
		if code := writeSetupWizardResult(&out, jsonOut, result, nil); code != 0 {
			t.Fatalf("maintenance warning failed setup: %d", code)
		}
		if jsonOut {
			var got struct {
				Targets []struct {
					Warnings []string `json:"warnings"`
				} `json:"targets"`
			}
			if err := json.Unmarshal(out.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if len(got.Targets) != 1 || len(got.Targets[0].Warnings) != 1 || got.Targets[0].Warnings[0] != warning {
				t.Fatalf("JSON lost warning: %s", out.String())
			}
		} else if !strings.Contains(out.String(), "Warning: "+warning) || !strings.Contains(out.String(), "Installation complete") {
			t.Fatalf("human output hid committed-setup warning: %s", out.String())
		}
	}
}

// A successful MCP notify does not rewrite UAP activation state or the setup
// read-only delivery fact. Human output must distinguish these two observations
// without manufacturing installation success or changing the JSON contract.
func TestSetupWizardClaudeActivationAndDeliveryAreIndependent(t *testing.T) {
	failed := setupwizard.Result{
		Action: "install", Outcome: "incomplete", Reason: "activation_incomplete",
		Targets: []setupwizard.TargetResult{{Client: "claude", Unit: "agent-notify", Outcome: "incomplete",
			Materialization: "materialized", Activation: "failed"}},
	}
	var out bytes.Buffer
	if code := writeSetupWizardResult(&out, false, failed, nil); code == 0 {
		t.Fatalf("activation failure returned success: %s", out.String())
	}
	for _, want := range []string{
		"registration was saved, but client activation is not verified",
		"registration saved; needs inspection",
		"Delivery  not tested by setup (separate from client activation)",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q: %s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "Installation complete") || strings.Contains(out.String(), "activation verified") {
		t.Fatalf("claimed success: %s", out.String())
	}
	out.Reset()
	if code := writeSetupWizardResult(&out, true, failed, nil); code == 0 {
		t.Fatal("incomplete JSON result returned success")
	}
	var decoded setupwizard.Result
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Reason != "activation_incomplete" || decoded.Targets[0].Activation != "failed" {
		t.Fatalf("failed UAP evidence lost: %+v", decoded)
	}

	inspect := setupwizard.Result{
		Action: "inspect", Outcome: "completed",
		Targets: []setupwizard.TargetResult{{Client: "claude", Unit: "agent-notify", Outcome: "installed"}},
		Readiness: []setupwizard.ReadinessFact{{Client: "claude", Runtime: "installed", MCP: "installed",
			Delivery: "not_tracked"}},
	}
	out.Reset()
	if code := writeSetupWizardResult(&out, false, inspect, nil); code != 0 {
		t.Fatalf("inspect exit %d", code)
	}
	if strings.Contains(out.String(), "Ask Claude to send a test notification") {
		t.Fatalf("inspect repeated an unverifiable notification test: %s", out.String())
	}
	for _, want := range []string{
		"Delivery: not tracked",
		"Delivery is not tracked by setup; check the notify receipt in the originating chat.",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q: %s", want, out.String())
		}
	}
}

// Generic portable failures must not collapse to the unhelpful "needs
// inspection" banner when UAP returned a typed setup stage.
func TestSetupWizardHumanInspectShowsUAPFailureSeparately(t *testing.T) {
	result := setupwizard.Result{
		Action: "inspect", Outcome: "completed",
		Targets: []setupwizard.TargetResult{{
			Client: "claude", Unit: "agent-notify", Outcome: "installed",
			Materialization: "materialized", Activation: "failed", Verification: "failed",
		}},
		Readiness: []setupwizard.ReadinessFact{{Client: "claude", Runtime: "installed", MCP: "installed", Delivery: "not_tracked"}},
	}
	var out bytes.Buffer
	if code := writeSetupWizardResult(&out, false, result, nil); code != 0 {
		t.Fatalf("read-only inspect should not fail: %d", code)
	}
	if !strings.Contains(out.String(), "UAP activation: failed. Verification: failed.\n") {
		t.Fatalf("lost actual UAP failure despite installed MCP: %s", out.String())
	}
	if strings.Contains(out.String(), "activation verified") || strings.Contains(out.String(), "Delivery: verified") {
		t.Fatalf("read-only inspection forged verification: %s", out.String())
	}
	out.Reset()
	if code := writeSetupWizardResult(&out, true, result, nil); code != 0 {
		t.Fatalf("JSON inspect: %d", code)
	}
	var decoded setupwizard.Result
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Targets[0].Verification != "failed" || decoded.Targets[0].Activation != "failed" ||
		decoded.Readiness[0].Delivery != "not_tracked" {
		t.Fatalf("JSON lost independent truth: %+v", decoded)
	}
}

func TestSetupWizardPortableFailureDescriptions(t *testing.T) {
	for _, tc := range []struct{ reason, want string }{
		{"portable_install_failed", "notification tool setup failed"},
		{"post_install_incomplete", "post-install inspection could not confirm"},
		{"activation_incomplete", "client activation is not verified"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			got := setupFailureDescription(setupwizard.Result{Outcome: "incomplete", Reason: tc.reason})
			if !strings.Contains(got, tc.want) {
				t.Fatalf("reason=%s description=%q", tc.reason, got)
			}
		})
	}
}

func TestSetupWizardActionableFailureDescriptions(t *testing.T) {
	for _, tc := range []struct {
		name, reason, want, forbid string
	}{
		{
			name:   "symlink_target_root",
			reason: `unsafe client target root: managed path "/Users/alice/.claude-work/skills" contains a symlink component`,
			want:   "managed target path contains a symlink component",
			forbid: "/Users/alice/.claude-work/skills",
		},
		{
			name:   "client_executable_required",
			reason: "client_executable_required",
			want:   "client executable path is required",
		},
		{
			name:   "client_config_required",
			reason: "client_config_required",
			want:   "client configuration directory is required",
		},
		{
			name:   "direct_mcp_failed",
			reason: "direct_mcp_failed",
			want:   "direct MCP registration failed",
		},
		{
			name:   "portable_preflight_failed",
			reason: "portable_preflight_failed",
			want:   "preflight checks for the notification tool failed",
		},
		{
			name:   "recovery_required",
			reason: "recovery_required",
			want:   "pending installer recovery",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			code := writeSetupWizardResult(&buf, false, setupwizard.Result{
				Action: "install", Outcome: "incomplete", Reason: tc.reason,
			}, nil)
			if code == 0 {
				t.Fatalf("incomplete result returned exit 0: %s", buf.String())
			}
			if !strings.Contains(buf.String(), tc.want) {
				t.Fatalf("reason=%q output=%q want substring %q", tc.reason, buf.String(), tc.want)
			}
			if tc.forbid != "" && strings.Contains(buf.String(), tc.forbid) {
				t.Fatalf("human output leaked raw path %q: %s", tc.forbid, buf.String())
			}
		})
	}
}

func TestSetupWizardHumanIncompleteReportsDirectMCPRegistration(t *testing.T) {
	for _, outcome := range []string{"completed", "installed"} {
		t.Run(outcome, func(t *testing.T) {
			var out bytes.Buffer
			result := setupwizard.Result{Action: "install", Outcome: "incomplete", Targets: []setupwizard.TargetResult{
				{Client: "claude", Unit: "direct-mcp", Outcome: outcome},
				{Client: "codex", Unit: "agent-notify", Outcome: "completed", Materialization: "materialized", Activation: "verified"},
			}}
			writeSetupWizardResult(&out, false, result, nil)
			for _, want := range []string{"Claude  MCP registration saved", "Codex  registration saved; activation verified"} {
				if !strings.Contains(out.String(), want) {
					t.Fatalf("missing %q in %s", want, out.String())
				}
			}
			if strings.Contains(out.String(), "Claude  activation verified") {
				t.Fatal(out.String())
			}
		})
	}
}

func TestSetupWizardAutoTrustedCodexHooksSkipManualReview(t *testing.T) {
	result := setupwizard.Result{Action: "install", Outcome: "completed", Targets: []setupwizard.TargetResult{{Client: "codex", Unit: "hooks", Outcome: "completed"}}}
	var out bytes.Buffer
	writeSetupWizardResult(&out, false, result, nil)
	if !strings.Contains(out.String(), "trusted automatically") || strings.Contains(out.String(), "run /hooks") {
		t.Fatalf("unexpected output: %s", out.String())
	}
}
