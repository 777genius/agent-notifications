package setupwizard

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/777genius/agent-notifications/internal/agentnotify/portable"
	"github.com/777genius/agent-notifications/internal/agentnotify/portablesetup"
	"github.com/777genius/agent-notifications/internal/installruntime"
	"github.com/777genius/plugin-kit-ai/install/integrationctl/agentplugins/clients/shared"
)

func holdCodexUninstall(ctx context.Context, req *Request, mat portablesetup.Materializer, id portablesetup.Identity, generation uint64, notifyAgents []portable.Integration, runtimeRoot string, out Result) (Result, error) {
	if req.ExternalUninstalled || id.InstallationID == "" {
		return out, nil
	}
	for _, agent := range notifyAgents {
		if agent != portable.Codex || !liveNotifyClient(mat, id.InstallationID, string(agent)) {
			continue
		}
		snap, err := readWizardSnapshot(req.ControlRoot, out.reservation)
		if err != nil {
			return out, err
		}
		target, err := targetIdentity(id, *req, snap, mat, agent)
		if err != nil {
			return out, err
		}
		if attestCodexExternalUninstall(ctx, clientExecutable(*req, agent), req.CodexHome, managedCodexPluginSpec(mat, id.InstallationID)) {
			req.ExternalUninstalled = true
			if err := persistExternalUninstalled(ctx, *req, runtimeRoot, out.reservation); err != nil {
				out.Outcome, out.Reason = "incomplete", err.Error()
				return out, err
			}
			return out, nil
		}
		err = mat.Remove(ctx, portablesetup.MaterializeRequest{
			LocalConfig: req.LocalConfig,
			Identity:    target, Integration: agent, ExpectedGeneration: generation,
			ClientConfigRoot: clientConfig(*req, agent), ClientExecutable: clientExecutable(*req, agent),
			OperationID: wizardMutationID(ActionUninstall, agent, generation), ExternalUninstalled: req.ExternalUninstalled,
			HoldOnly: true, KeepReservation: true,
		})
		if err == nil {
			return out, nil
		}
		if conflict, handled := pendingIntentConflict(*req, err, out); handled {
			return conflict, err
		}
		if errors.Is(err, portablesetup.ErrAlreadyAbsent) {
			return out, nil
		}
		if errors.Is(err, portablesetup.ErrExternalUninstall) {
			return externalUninstallRequired(*req, agent, out), err
		}
		out.Targets = append(out.Targets, TargetResult{Client: string(agent), Unit: "agent-notify", Outcome: "incomplete", Reason: err.Error()})
		out.Outcome, out.Reason = "incomplete", "portable_remove_failed"
		return out, err
	}
	return out, nil
}

func externalUninstallRequired(req Request, agent portable.Integration, out Result) Result {
	retry := req
	retry.ExternalUninstalled = true
	out.Targets = append(out.Targets, TargetResult{Client: string(agent), Unit: "agent-notify", Outcome: "incomplete", Reason: "external_uninstall_required"})
	out.Outcome, out.Reason = "incomplete", "external_uninstall_required"
	out.Command = localRetryCommand(retry)
	out.NextActions = []NextAction{{
		Kind: "external-uninstall", Agents: []string{string(agent)},
		Command: localRetryCommand(retry), Reason: "attest_codex_plugin_removed",
	}}
	return out
}

func uninstallManualPrerequisites(ctx context.Context, req Request, snap installruntime.InstalledSnapshot, runtimeRoot string, notifyAgents []portable.Integration) []string {
	if req.ExternalUninstalled {
		return nil
	}
	mat, err := materializer(req, snap, runtimeRoot)
	if err != nil {
		return nil
	}
	id, err := identity(req, snap, runtimeRoot, mat, false)
	if err != nil {
		return nil
	}
	if id.InstallationID == "" {
		state, loadErr := mat.Store.Load()
		if loadErr != nil || len(state.Installations) != 1 {
			return nil
		}
		id.InstallationID = state.Installations[0].InstallationID
	}
	var prereqs []string
	expectedSpec := managedCodexPluginSpec(mat, id.InstallationID)
	for _, agent := range notifyAgents {
		if agent != portable.Codex || !liveNotifyClient(mat, id.InstallationID, string(agent)) {
			continue
		}
		status := codexListUnknown
		if explicitAbs(clientExecutable(req, agent)) {
			status, _ = observeCodexPluginList(ctx, clientExecutable(req, agent), clientConfig(req, agent), expectedSpec)
		}
		if status != codexListAbsent {
			prereqs = append(prereqs, string(agent))
		}
	}
	return prereqs
}

func uninstall(ctx context.Context, req Request, snap installruntime.InstalledSnapshot, runtimeRoot string, hookAgents, notifyAgents []portable.Integration, out Result) (Result, error) {
	if snap.Ledger.PendingMutation != nil {
		reservation := *snap.Ledger.PendingMutation
		out.reservation = &reservation
	}
	uapNotifyAgents, claudeDirect, splitErr := splitClaudeDirectMCP(ctx, req, notifyAgents)
	if splitErr != nil {
		out.Outcome, out.Reason = "incomplete", splitErr.Error()
		return out, splitErr
	}
	claudeDirectRegistered := false
	if claudeDirect {
		facts, mcpPath, err := preflightClaudeDirectMCP(ctx, req, snap, runtimeRoot, true)
		if err != nil {
			out.Targets = append(out.Targets, TargetResult{
				Client: string(portable.Claude), Unit: "direct-mcp", Outcome: "incomplete",
				Reason: err.Error(), ConfigPath: mcpPath,
			})
			out.Outcome, out.Reason = "incomplete", claudeDirectMCPFailureReason(err)
			return out, err
		}
		claudeDirectRegistered = facts.Registered
	}
	notifyAgents = uapNotifyAgents
	mat := portablesetup.Materializer{}
	id := portablesetup.Identity{}
	if len(notifyAgents) > 0 {
		var err error
		mat, err = materializer(req, snap, runtimeRoot)
		if err != nil {
			out.Outcome, out.Reason = "incomplete", err.Error()
			return out, err
		}
		id, err = identity(req, snap, runtimeRoot, mat, false)
		if err != nil {
			if mapped, handled := mapAmbiguous(err, out); handled {
				return mapped, err
			}
			out.Outcome, out.Reason = "incomplete", err.Error()
			return out, err
		}
		if id.InstallationID == "" {
			state, loadErr := mat.Store.Load()
			if loadErr != nil {
				out.Outcome, out.Reason = "incomplete", loadErr.Error()
				return out, loadErr
			}
			if len(state.Installations) == 1 {
				id.InstallationID = state.Installations[0].InstallationID
			}
		}
		req.InstallationID = id.InstallationID
		req.Primary = id.Primary
		out.InstallationID = id.InstallationID
		// §7.5: Recover is an application step, not Prepare(remove).
		if err := recoverWizardJournals(ctx, mat, id, req, notifyAgents); err != nil {
			out.Outcome, out.Reason = "incomplete", "recovery_required"
			return out, err
		}
		if err := reserveClientBindings(&req, mat, notifyAgents); err != nil {
			if mapped, handled := mapAmbiguous(err, out); handled {
				return mapped, err
			}
			out.Outcome, out.Reason = "incomplete", err.Error()
			return out, err
		}
	}
	retainedEmpty := false
	if id.InstallationID != "" {
		var emptyErr error
		retainedEmpty, emptyErr = mat.RetainedEmpty(id.InstallationID)
		if emptyErr != nil {
			out.Outcome, out.Reason = "incomplete", emptyErr.Error()
			return out, emptyErr
		}
	}
	if unitFlagsOmitted(req) {
		var managedHooks []portable.Integration
		for _, agent := range hookAgents {
			if hooksManaged(req, agent) {
				managedHooks = append(managedHooks, agent)
			}
		}
		hookAgents = managedHooks
		if id.InstallationID != "" && !retainedEmpty {
			var managedNotify []portable.Integration
			for _, agent := range notifyAgents {
				if liveNotifyClient(mat, id.InstallationID, string(agent)) {
					managedNotify = append(managedNotify, agent)
				}
			}
			notifyAgents = managedNotify
		}
		if claudeDirect && !claudeDirectRegistered {
			claudeDirect = false
		}
		if len(hookAgents) == 0 && len(notifyAgents) == 0 && !claudeDirect {
			out.Outcome, out.Reason = "cancelled", "empty_units"
			reportProgress(req, "complete")
			return out, nil
		}
	}
	notifyIdentities := make(map[portable.Integration]portablesetup.Identity, len(notifyAgents))
	portablePresent := id.InstallationID != "" && !retainedEmpty
	if portablePresent {
		for _, agent := range notifyAgents {
			if !explicitAbs(clientConfig(req, agent)) {
				out.Targets = append(out.Targets, TargetResult{Client: string(agent), Unit: "agent-notify", Outcome: "incomplete", Reason: "client_config_required"})
				out.Outcome, out.Reason = "incomplete", "client_config_required"
				return out, ErrRefused
			}
			if agent != portable.Pi && !explicitAbs(clientExecutable(req, agent)) {
				out.Targets = append(out.Targets, TargetResult{Client: string(agent), Unit: "agent-notify", Outcome: "incomplete", Reason: "client_executable_required"})
				out.Outcome, out.Reason = "incomplete", "client_executable_required"
				return out, ErrRefused
			}
			if err := guardUninstallLiveProfile(mat, id.InstallationID, string(agent), clientConfig(req, agent)); err != nil {
				if mapped, handled := mapAmbiguous(err, out); handled {
					return mapped, err
				}
				out.Outcome, out.Reason = "incomplete", err.Error()
				return out, err
			}
		}
		if err := prepareUninstallBindings(&req, snap, mat, id, notifyAgents); err != nil {
			out.Outcome, out.Reason = "incomplete", "removal_identity_invalid"
			return out, err
		}
		for _, agent := range notifyAgents {
			target, err := targetIdentity(id, req, snap, mat, agent)
			if err != nil {
				out.Outcome, out.Reason = "incomplete", "binding_identity_invalid"
				return out, err
			}
			notifyIdentities[agent] = target
		}
	}
	reportProgress(req, "preflight")
	snap, reservation, err := publishWizardIntentWithDirectClaude(ctx, req, snap, runtimeRoot, hookAgents, notifyAgents, claudeDirect, portablePresent)
	out.reservation = reservation
	if err != nil {
		if errors.Is(err, portablesetup.ErrConcurrentChange) {
			out.Outcome, out.Reason = "conflict", "concurrent_change"
			return out, err
		}
		if conflict, handled := pendingIntentConflict(req, err, out); handled {
			return conflict, err
		}
		out.Outcome, out.Reason = "incomplete", err.Error()
		return out, err
	}
	if err := persistExternalUninstalled(ctx, req, runtimeRoot, out.reservation); err != nil {
		out.Outcome, out.Reason = "incomplete", err.Error()
		return out, err
	}
	out.Generation = snap.Ledger.Generation
	if len(notifyAgents) > 0 {
		// §7.5: persist removal intent, then satisfy Codex attestation before
		// any sibling locator revoke or hooks effect.
		out, err = holdCodexUninstall(ctx, &req, mat, id, snap.Ledger.Generation, notifyAgents, runtimeRoot, out)
		if err != nil || out.Outcome == "incomplete" || out.Outcome == "invalid" {
			return out, err
		}
	}
	removeHooks := func(out Result) (Result, error) {
		if len(hookAgents) == 0 {
			return out, nil
		}
		// Keep the hooks consumer (and its managed helper) alive until UAP has
		// finished removing the portable bindings. Hooks may be the final
		// runtime consumer and their removal can retire that helper.
		reportProgress(req, "hooks")
		current, err := readWizardSnapshot(req.ControlRoot, out.reservation)
		if err != nil {
			out.Outcome, out.Reason = "incomplete", err.Error()
			return out, err
		}
		out, err = applyHooks(ctx, req, hookAgents, current, true, out)
		if err != nil || out.Outcome == "incomplete" || out.Outcome == "invalid" {
			return out, err
		}
		generation, err := rereadWizardGeneration(req.ControlRoot, out.reservation)
		if err != nil {
			out.Outcome, out.Reason = "incomplete", err.Error()
			return out, err
		}
		out.Generation = generation
		return out, nil
	}
	removeDirectClaude := func(current Result) (Result, error) {
		if !claudeDirect {
			return current, nil
		}
		currentSnap, snapErr := readWizardSnapshot(req.ControlRoot, current.reservation)
		if snapErr != nil {
			current.Outcome, current.Reason = "incomplete", snapErr.Error()
			return current, snapErr
		}
		target, gen, applyErr := applyClaudeDirectMCP(ctx, req, currentSnap, runtimeRoot, current.reservation, true)
		current.Targets = append(current.Targets, target)
		if applyErr != nil {
			current.Outcome, current.Reason = "incomplete", claudeDirectMCPFailureReason(applyErr)
			return current, applyErr
		}
		current.Generation = gen
		return current, nil
	}
	if len(notifyAgents) == 0 {
		if claudeDirect {
			reportProgress(req, "agent-notify")
			out, err = removeDirectClaude(out)
			if err != nil {
				return out, err
			}
		}
		out, err = removeHooks(out)
		if err != nil || out.Outcome == "incomplete" || out.Outcome == "invalid" {
			return out, err
		}
		out = uninstallOutcome(out, "already_absent")
		reportProgress(req, "complete")
		return out, nil
	}
	if id.InstallationID == "" {
		out, err = removeDirectClaude(out)
		if err != nil {
			return out, err
		}
		out, err = removeHooks(out)
		if err != nil || out.Outcome == "incomplete" || out.Outcome == "invalid" {
			return out, err
		}
		out = uninstallOutcome(out, "portable_absent")
		reportProgress(req, "complete")
		return out, nil
	}
	if retainedEmpty {
		for _, agent := range notifyAgents {
			out.Targets = append(out.Targets, TargetResult{Client: string(agent), Unit: "agent-notify", Outcome: "unchanged", Reason: "already_absent"})
		}
		for _, agent := range notifyAgents {
			dataRoot, err := retainedProfileDataRoot(mat, id.InstallationID, req.DataReceiptIDs[string(agent)])
			if err == nil {
				err = clearLiveProfile(dataRoot, string(agent))
			}
			if err != nil {
				out.Outcome, out.Reason = "incomplete", err.Error()
				return out, err
			}
		}
		out, err = removeDirectClaude(out)
		if err != nil {
			return out, err
		}
		out, err = removeHooks(out)
		if err != nil || out.Outcome == "incomplete" || out.Outcome == "invalid" {
			return out, err
		}
		out = markRetainedEmpty(mat, id.InstallationID, uninstallOutcome(out, "already_absent"))
		reportProgress(req, "complete")
		return out, nil
	}
	reportProgress(req, "agent-notify")
	generation := snap.Ledger.Generation
	if canGroupRemove(mat, id, req, notifyAgents) {
		dataRoots := make([]string, len(notifyAgents))
		var reqs []portablesetup.MaterializeRequest
		for i, agent := range notifyAgents {
			dataRoots[i] = liveDataRoot(mat, id.InstallationID, string(agent))
			reqs = append(reqs, portablesetup.MaterializeRequest{
				LocalConfig: req.LocalConfig,
				Identity:    notifyIdentities[agent], Integration: agent, ExpectedGeneration: generation,
				ClientConfigRoot: clientConfig(req, agent), ClientExecutable: clientExecutable(req, agent),
				OperationID:         wizardMutationID(req.Action, "group", generation),
				ExternalUninstalled: req.ExternalUninstalled,
				KeepReservation:     true,
			})
		}
		got, err := mat.RemoveGroup(ctx, reqs)
		if err != nil {
			if conflict, handled := pendingIntentConflict(req, err, out); handled {
				return conflict, err
			}
			if errors.Is(err, portablesetup.ErrExternalUninstall) {
				return externalUninstallRequired(req, portable.Codex, out), err
			}
			return groupRemoveFailed(notifyAgents, req, out, err), err
		}
		if len(got) != len(notifyAgents) {
			out.Outcome, out.Reason = "incomplete", "portable_remove_failed"
			return out, fmt.Errorf("group remove returned %d results", len(got))
		}
		for i, agent := range notifyAgents {
			if got[i].AlreadyAbsent {
				out.Targets = append(out.Targets, TargetResult{Client: string(agent), Unit: "agent-notify", Outcome: "unchanged", Reason: "already_absent"})
				continue
			}
			out.Targets = append(out.Targets, TargetResult{Client: string(agent), Unit: "agent-notify", Outcome: "completed"})
		}
		for i, agent := range notifyAgents {
			if err := clearLiveProfile(dataRoots[i], string(agent)); err != nil {
				out.Outcome, out.Reason = "incomplete", err.Error()
				return out, err
			}
		}
		generation, err = rereadWizardGeneration(req.ControlRoot, out.reservation)
		if err != nil {
			out.Outcome, out.Reason = "incomplete", err.Error()
			return out, err
		}
		out.Generation = generation
		out, err = removeDirectClaude(out)
		if err != nil {
			return out, err
		}
		out, err = removeHooks(out)
		if err != nil || out.Outcome == "incomplete" || out.Outcome == "invalid" {
			return out, err
		}
		out = markRetainedEmpty(mat, id.InstallationID, uninstallOutcome(out, "already_absent"))
		reportProgress(req, "complete")
		return out, nil
	}
	expectedCodexSpec := managedCodexPluginSpec(mat, id.InstallationID)
	for _, agent := range notifyAgents {
		if agent == portable.Codex && !req.ExternalUninstalled {
			if attestCodexExternalUninstall(ctx, clientExecutable(req, agent), req.CodexHome, expectedCodexSpec) {
				req.ExternalUninstalled = true
				if err := persistExternalUninstalled(ctx, req, runtimeRoot, out.reservation); err != nil {
					out.Outcome, out.Reason = "incomplete", err.Error()
					return out, err
				}
			}
		}
		target, targetErr := targetIdentity(id, req, snap, mat, agent)
		if targetErr != nil {
			out.Outcome, out.Reason = "incomplete", "binding_identity_invalid"
			return out, targetErr
		}
		remove := portablesetup.MaterializeRequest{
			LocalConfig: req.LocalConfig,
			Identity:    target, Integration: agent, ExpectedGeneration: generation,
			ClientConfigRoot: clientConfig(req, agent), ClientExecutable: clientExecutable(req, agent),
			// User uninstall does not restore a retired direct MCP.
			OperationID: wizardMutationID(ActionUninstall, agent, generation), ExternalUninstalled: req.ExternalUninstalled,
			HoldOnly:        agent == portable.Codex && !req.ExternalUninstalled,
			KeepReservation: true,
		}
		dataRoot := liveDataRoot(mat, id.InstallationID, string(agent))
		err := mat.Remove(ctx, remove)
		if err != nil {
			if conflict, handled := pendingIntentConflict(req, err, out); handled {
				return conflict, err
			}
			if errors.Is(err, portablesetup.ErrAlreadyAbsent) {
				out.Targets = append(out.Targets, TargetResult{Client: string(agent), Unit: "agent-notify", Outcome: "unchanged", Reason: "already_absent"})
				if clearErr := clearLiveProfile(dataRoot, string(agent)); clearErr != nil {
					out.Outcome, out.Reason = "incomplete", clearErr.Error()
					return out, clearErr
				}
				continue
			}
			if errors.Is(err, portablesetup.ErrExternalUninstall) {
				return externalUninstallRequired(req, agent, out), err
			}
			return portableRemoveFailed(agent, req, out, err), err
		}
		out.Targets = append(out.Targets, TargetResult{Client: string(agent), Unit: "agent-notify", Outcome: "completed"})
		if err := clearLiveProfile(dataRoot, string(agent)); err != nil {
			out.Outcome, out.Reason = "incomplete", err.Error()
			return out, err
		}
		generation, err = rereadWizardGeneration(req.ControlRoot, out.reservation)
		if err != nil {
			out.Outcome, out.Reason = "incomplete", err.Error()
			return out, err
		}
		out.Generation = generation
	}
	out, err = removeDirectClaude(out)
	if err != nil {
		return out, err
	}
	out, err = removeHooks(out)
	if err != nil || out.Outcome == "incomplete" || out.Outcome == "invalid" {
		return out, err
	}
	out = markRetainedEmpty(mat, id.InstallationID, uninstallOutcome(out, "already_absent"))
	reportProgress(req, "complete")
	return out, nil
}

// A resumed uninstall has an exact frozen data receipt. A fresh retained retry
// may use the sole receipt, but must not choose among unrelated retained roots.
func retainedProfileDataRoot(mat portablesetup.Materializer, installationID, receiptID string) (string, error) {
	state, err := mat.Store.Load()
	if err != nil {
		return "", err
	}
	for _, installation := range state.Installations {
		if installation.InstallationID != installationID {
			continue
		}
		if receiptID != "" {
			if receipt, ok := installation.DataReceipts[receiptID]; ok && receipt.Locator != "" {
				return receipt.Locator, nil
			}
			return "", fmt.Errorf("%w: retained profile data receipt is unavailable", ErrRefused)
		}
		if len(installation.DataReceipts) == 1 {
			for _, receipt := range installation.DataReceipts {
				if receipt.Locator != "" {
					return receipt.Locator, nil
				}
			}
		}
		return "", fmt.Errorf("%w: retained profile cleanup requires an exact data receipt", ErrRefused)
	}
	return "", fmt.Errorf("%w: retained profile installation is unavailable", ErrRefused)
}

// Successful removal reports the effects already recorded for its targets,
// including hooks when every selected portable binding was already absent.
func uninstallOutcome(out Result, absentReason string) Result {
	out.Outcome, out.Reason = "unchanged", absentReason
	for _, target := range out.Targets {
		if (target.Unit == "hooks" || target.Unit == "agent-notify" || target.Unit == "direct-mcp") && target.Outcome == "completed" {
			out.Outcome, out.Reason = "completed", ""
			break
		}
	}
	return out
}

func managedCodexPluginSpec(mat portablesetup.Materializer, installationID string) string {
	if installationID == "" {
		return ""
	}
	state, err := mat.Store.Load()
	if err != nil {
		return ""
	}
	for _, installation := range state.Installations {
		if installation.InstallationID != installationID || strings.TrimSpace(installation.DeclaredName) == "" {
			continue
		}
		for _, binding := range installation.Clients {
			if binding.ClientID != string(portable.Codex) || strings.TrimSpace(binding.PhysicalArtifact) == "" {
				continue
			}
			return installation.DeclaredName + "@" + shared.ManagedMarketplaceName(binding.PhysicalArtifact)
		}
	}
	return ""
}
