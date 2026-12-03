package setupwizard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/777genius/agent-notifications/install/uapinstaller"
	"github.com/777genius/agent-notifications/internal/agentnotify/clientsetup"
	"github.com/777genius/agent-notifications/internal/agentnotify/portable"
	"github.com/777genius/agent-notifications/internal/agentnotify/registration"
	"github.com/777genius/agent-notifications/internal/installruntime"
)

type claudeMCPRoute uint8

const (
	claudeMCPRouteUnspecified claudeMCPRoute = iota
	claudeMCPRouteUAP
	claudeMCPRouteDirect
)

const claudeSymlinkSkillsWarning = "Claude portable skill projection skipped because the Claude skills directory is a symlink; registered MCP server directly in .claude.json"

// claudeConfigIsPhysicalDir reports whether ClaudeConfig is a physical
// directory. A symlinked ClaudeConfig root is never accepted so
// path-traversal guards remain fail-closed.
func claudeConfigIsPhysicalDir(claudeConfig string) bool {
	if !explicitAbs(claudeConfig) {
		return false
	}
	rootInfo, err := os.Lstat(claudeConfig)
	return err == nil && rootInfo.Mode()&os.ModeSymlink == 0 && rootInfo.IsDir()
}

// claudeSkillsDirIsSymlink reports whether ClaudeConfig is a physical directory
// whose direct "skills" child is a symlink. A symlinked ClaudeConfig root is
// never accepted here so path-traversal guards remain fail-closed.
func claudeSkillsDirIsSymlink(claudeConfig string) bool {
	if !claudeConfigIsPhysicalDir(claudeConfig) {
		return false
	}
	info, err := os.Lstat(filepath.Join(claudeConfig, "skills"))
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

func claudeDirectMCPConfigPath(req Request) string {
	if req.MCPConfig != nil {
		if path := req.MCPConfig[string(portable.Claude)]; explicitAbs(path) {
			return path
		}
	}
	root := clientConfig(req, portable.Claude)
	if root == "" {
		root = userHomeDir()
	}
	if !explicitAbs(root) {
		return ""
	}
	path := filepath.Join(root, ".claude.json")
	if !explicitAbs(path) {
		return ""
	}
	return path
}

// claudeBindingMatchesProfile reports whether a live UAP Claude binding
// belongs to the selected Claude profile. The recorded live profile in
// PLUGIN_DATA (live-profiles.json, keyed by client under binding.DataRoot)
// is authoritative when present; otherwise the binding's target locator /
// managed paths must be anchored under the selected profile. A binding with
// no profile identity cannot be proven to belong to another profile, so it
// is treated as matching (fail-closed toward the UAP route).
func claudeBindingMatchesProfile(binding uapinstaller.InspectedBinding, selected string) (bool, error) {
	if !explicitAbs(selected) {
		return true, nil
	}
	recorded, err := recordedLiveProfile(binding.DataRoot, binding.ClientID)
	if err != nil {
		return false, err
	}
	if recorded != "" {
		return sameLiveProfile(selected, recorded), nil
	}
	candidates := append([]string{binding.TargetPath}, binding.ManagedPaths...)
	sawAnchored := false
	for _, candidate := range candidates {
		if candidate == "" || managedClientPath(candidate) {
			continue
		}
		sawAnchored = true
		if profileMatchesLive(selected, candidate) {
			return true, nil
		}
	}
	if sawAnchored {
		return false, nil
	}
	return true, nil
}

func hasLiveUAPClaudeBinding(ctx context.Context, req Request) (bool, error) {
	view, err := inspectUAPState(ctx, req)
	if err != nil {
		return false, err
	}
	selected := clientConfig(req, portable.Claude)
	for _, installation := range view.Installations {
		if req.InstallationID != "" && installation.InstallationID != req.InstallationID {
			continue
		}
		for _, binding := range installation.Bindings {
			if binding.ClientID != "claude" {
				continue
			}
			matches, err := claudeBindingMatchesProfile(binding, selected)
			if err != nil {
				return false, err
			}
			if matches {
				return true, nil
			}
		}
	}
	return false, nil
}

// splitClaudeDirectMCP routes Claude away from the UAP @skills-dir projection
// to managed direct MCP registration in .claude.json. Existing managed
// direct-MCP ownership drives the lifecycle (inspect via preserve, update,
// repair, uninstall, and reinstall) regardless of whether skills/ is still a
// symlink. Symlink detection only selects the initial route, and only when
// no live UAP Claude binding exists for this Claude profile. Managed direct
// MCP registration writes only to .claude.json under clientsetup's no-follow
// path checks without touching skills/.
func splitClaudeDirectMCP(ctx context.Context, req Request, notifyAgents []portable.Integration) ([]portable.Integration, bool, error) {
	hasClaude := false
	for _, agent := range notifyAgents {
		if agent == portable.Claude {
			hasClaude = true
			break
		}
	}
	if !hasClaude {
		return notifyAgents, false, nil
	}
	stripClaude := func() []portable.Integration {
		uapAgents := make([]portable.Integration, 0, len(notifyAgents)-1)
		for _, agent := range notifyAgents {
			if agent == portable.Claude {
				continue
			}
			uapAgents = append(uapAgents, agent)
		}
		return uapAgents
	}
	switch req.claudeMCPRoute {
	case claudeMCPRouteUAP:
		return notifyAgents, false, nil
	case claudeMCPRouteDirect:
		if req.ClaudeConfig != "" && !claudeConfigIsPhysicalDir(req.ClaudeConfig) {
			return notifyAgents, false, fmt.Errorf("%w: Claude profile is not a physical directory", ErrRefused)
		}
		return stripClaude(), true, nil
	}
	if hasInstalledClaudeDirectMCP(ctx, req) {
		return stripClaude(), true, nil
	}
	if !claudeSkillsDirIsSymlink(req.ClaudeConfig) {
		return notifyAgents, false, nil
	}
	liveUAP, err := hasLiveUAPClaudeBinding(ctx, req)
	if err != nil {
		return notifyAgents, false, err
	}
	if liveUAP {
		return notifyAgents, false, nil
	}
	return stripClaude(), true, nil
}

func allNotifyAgentsDirectClaude(ctx context.Context, req Request) bool {
	agents, err := normalizeAgents(req.Agents)
	if err != nil {
		return false
	}
	_, notify := selectedUnits(req, agents)
	if len(notify) != 1 || notify[0] != portable.Claude {
		return false
	}
	uapAgents, claudeDirect, err := splitClaudeDirectMCP(ctx, req, notify)
	return err == nil && claudeDirect && len(uapAgents) == 0
}

func withClientSetupDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, 30*time.Second)
}

func claudeDirectMCPRequest(req Request, snap installruntime.InstalledSnapshot, runtimeRoot string, reservation *installruntime.PendingMutation, remove bool) (clientsetup.Request, error) {
	mcpPath := claudeDirectMCPConfigPath(req)
	if !explicitAbs(mcpPath) {
		return clientsetup.Request{}, fmt.Errorf("%w: client_config_required", ErrRefused)
	}
	command, err := installruntime.OwnedNotificationCommand(snap.Ledger, runtimeRoot)
	if err != nil {
		return clientsetup.Request{}, err
	}
	return clientsetup.Request{
		ControlRoot:        req.ControlRoot,
		RuntimeRoot:        runtimeRoot,
		Command:            command,
		ConfigPath:         mcpPath,
		Provider:           registration.Claude,
		Mode:               clientsetup.Managed,
		ExpectedGeneration: snap.Ledger.Generation,
		ExpectedPolicy:     req.BootstrapExpectedPolicy,
		Reservation:        reservation,
		Remove:             remove,
	}, nil
}

func preflightClaudeDirectMCP(ctx context.Context, req Request, snap installruntime.InstalledSnapshot, runtimeRoot string, remove bool) (clientsetup.Inspection, string, error) {
	csReq, err := claudeDirectMCPRequest(req, snap, runtimeRoot, nil, remove)
	if err != nil {
		return clientsetup.Inspection{}, "", err
	}
	callCtx, cancel := withClientSetupDeadline(ctx)
	defer cancel()
	facts, err := clientsetup.Inspect(callCtx, csReq)
	if err != nil {
		return facts, csReq.ConfigPath, err
	}
	if !remove && (req.Action == ActionUpdate || req.Action == ActionRepair) && !facts.Registered {
		return facts, csReq.ConfigPath, uapinstaller.ErrNotInstalled
	}
	return facts, csReq.ConfigPath, nil
}

func applyClaudeDirectMCP(ctx context.Context, req Request, snap installruntime.InstalledSnapshot, runtimeRoot string, reservation *installruntime.PendingMutation, remove bool) (TargetResult, uint64, error) {
	csReq, err := claudeDirectMCPRequest(req, snap, runtimeRoot, reservation, remove)
	if err != nil {
		return TargetResult{
			Client:  string(portable.Claude),
			Unit:    "direct-mcp",
			Outcome: "incomplete",
			Reason:  err.Error(),
		}, snap.Ledger.Generation, err
	}
	callCtx, cancel := withClientSetupDeadline(ctx)
	defer cancel()
	csReq.ClaudeSymlinkFallback = !remove
	applied, err := clientsetup.Apply(callCtx, csReq)
	gen := applied.Ledger.Generation
	if gen == 0 {
		gen = snap.Ledger.Generation
	}
	if err != nil {
		return TargetResult{
			Client:     string(portable.Claude),
			Unit:       "direct-mcp",
			Outcome:    "incomplete",
			Reason:     err.Error(),
			ConfigPath: csReq.ConfigPath,
		}, gen, err
	}
	if remove {
		if !applied.Changed {
			return TargetResult{
				Client:     string(portable.Claude),
				Unit:       "direct-mcp",
				Outcome:    "unchanged",
				Reason:     "already_absent",
				ConfigPath: csReq.ConfigPath,
			}, gen, nil
		}
		return TargetResult{
			Client:     string(portable.Claude),
			Unit:       "direct-mcp",
			Outcome:    "completed",
			ConfigPath: csReq.ConfigPath,
		}, gen, nil
	}
	var warnings []string
	if claudeSkillsDirIsSymlink(req.ClaudeConfig) {
		warnings = []string{claudeSymlinkSkillsWarning}
	}
	return TargetResult{
		Client:     string(portable.Claude),
		Unit:       "direct-mcp",
		Outcome:    "completed",
		ConfigPath: csReq.ConfigPath,
		Warnings:   warnings,
	}, gen, nil
}

func claudeDirectMCPFailureReason(err error) string {
	switch {
	case errors.Is(err, installruntime.ErrPolicyConflict):
		return "concurrent_change"
	case errors.Is(err, uapinstaller.ErrNotInstalled):
		return "not_installed"
	case errors.Is(err, clientsetup.ErrRecovery):
		return "recovery_required"
	case strings.Contains(err.Error(), "client_config_required"):
		return "client_config_required"
	default:
		return "direct_mcp_failed"
	}
}

// hasInstalledClaudeDirectMCP reports a receipt from the wizard's symlink
// fallback. Ordinary direct registrations still use the existing UAP handoff.
func hasInstalledClaudeDirectMCP(ctx context.Context, req Request) bool {
	if !explicitAbs(req.ControlRoot) {
		return false
	}
	// Uninstall only removes the receipt-owned entry from the explicit MCP
	// config through the no-follow clientsetup path, so a profile that has since
	// become a symlink (or vanished) must still reach that removal instead of
	// reporting the registration as already absent.
	if req.Action != ActionUninstall && req.ClaudeConfig != "" && !claudeConfigIsPhysicalDir(req.ClaudeConfig) {
		return false
	}
	snap, err := installruntime.ReadInstalledSnapshot(req.ControlRoot)
	if err != nil || snap.Recovery {
		return false
	}
	runtimeRoot := req.RuntimeRoot
	if runtimeRoot == "" {
		runtimeRoot = snap.Ledger.RuntimeRoot
	}
	if !explicitAbs(runtimeRoot) {
		return false
	}
	probe := req
	probe.Action = ActionInstall
	facts, _, _ := preflightClaudeDirectMCP(ctx, probe, snap, runtimeRoot, false)
	// Keep the validated fallback route even when the config has become
	// unreadable. The action's direct preflight will report the config error.
	return facts.Registered && facts.ClaudeSymlinkFallback
}
