package main

import (
	"context"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/777genius/agent-notifications/internal/agentnotify/portable"
	"github.com/777genius/agent-notifications/internal/config"
	"github.com/777genius/agent-notifications/internal/copilotvscodeinstall"
	"github.com/777genius/agent-notifications/internal/cursorevent"
	"github.com/777genius/agent-notifications/internal/cursorinstall"
	"github.com/777genius/agent-notifications/internal/cursorsource"
	"github.com/777genius/agent-notifications/internal/installruntime"
	"github.com/777genius/agent-notifications/internal/notification/observation"
	"github.com/777genius/agent-notifications/internal/notifier"
	"github.com/777genius/agent-notifications/internal/webhook"
	uapinstaller "github.com/777genius/plugin-kit-ai/install/integrationctl/agentplugins/installer"
)

func parseCursorEventArgs(argv []string) (string, bool) {
	if len(argv) != 3 || argv[0] != "stop" || argv[1] != "--binding" {
		return "", false
	}
	selector := argv[2]
	return selector, localArgText(selector) && len(selector) <= 4096 && filepath.IsAbs(selector) && filepath.Clean(selector) == selector
}

// Only the transport emits the public observer's {} plus LF. Admission is
// captured before stdin, SDK decoding or installed-state observation; its exact
// same-boot deadline reaches Consume unchanged. No event field grants authority.
func runCursorEvent(argv []string, input io.ReadCloser, output io.Writer) (code int) {
	signal.Ignore(syscall.SIGPIPE)
	defer func() {
		_ = recover()
		_ = input.Close()
		if _, err := io.WriteString(output, "{}\n"); err != nil {
			code = 1
		}
	}()
	clock := notifier.SystemBootClock{}
	ctx, deadline, cancel, err := observation.Admission(context.Background(), clock)
	if err != nil {
		return 0
	}
	defer cancel()
	diag := newDiagLog(clock, deadline)
	defer diag.flush()
	copilotvscodeinstall.DiagMark = diag.mark
	diag.mark("admitted")
	selector, ok := parseCursorEventArgs(argv)
	if !ok {
		return 0
	}
	owned, ok := prepareLocalInput(input)
	if !ok {
		return 0
	}
	defer func() { _ = owned.Close() }()
	// Cursor and Local both alias the pinned public SDK MaxPayloadBytes. Keep
	// Cursor's explicit check as well if the shared reader's limit ever changes.
	payload, ok := readLocalPayload(ctx, owned)
	if !ok || len(payload) > cursorsource.MaxPayloadBytes {
		return 0
	}
	diag.mark("payload read")
	facts, err := cursorsource.Decode(ctx, cursorsource.Selector, payload)
	if err != nil {
		diag.mark("decode err %v", err)
		return 0
	}
	b, err := portable.ReadCursorBinding(selector)
	if err != nil {
		return 0
	}
	snapshot, err := installruntime.ReadInstalledSnapshot(b.ControlRoot)
	if err != nil || b.CheckSnapshot(snapshot) != nil {
		diag.mark("snapshot err %v", err)
		return 0
	}
	diag.mark("snapshot")
	// Snapshot scratch is disposable, private and explicitly supplied to the
	// public verifier. It is never a profile/source authority or retained asset.
	temp, err := os.MkdirTemp("", "agent-notifications-cursor-snapshot-")
	if err != nil {
		return 0
	}
	defer func() { _ = os.RemoveAll(temp) }()
	temp, err = filepath.Abs(temp)
	if err != nil {
		return 0
	}
	cfg, fixed, err := cursorInstalledInputs(ctx, b, snapshot, temp)
	if err != nil {
		diag.mark("inputs err %v", err)
		return 0
	}
	diag.mark("inputs")
	gate, err := copilotvscodeinstall.NewCursorGate(b, cfg, fixed)
	if err != nil {
		diag.mark("gate err %v", err)
		return 0
	}
	diag.mark("gate")
	binding, effective, err := gate.ConsumerBindingAndConfig(ctx)
	if err != nil {
		diag.mark("bindingAndConfig err %v", err)
		return 0
	}
	diag.mark("bindingAndConfig")
	origin := notifier.CaptureLocalTerminal(ctx, effective, config.AgentCursor, b.ControlRoot, binding.InstallationID, binding.Generation)
	diag.mark("terminal origin")
	backend := newCursorDesktopPort(b, fixed.Executable)
	if backend != nil {
		backend = diagPort{name: "desktop.toast", inner: backend, log: diag}
	}
	consumer := cursorevent.Consumer{Binding: binding, Gate: diagGate{inner: gate, log: diag}, Config: effective, Clock: clock, TerminalClick: origin,
		Cache:   &observation.RecentCache{Root: b.DataRoot, Clock: clock},
		Desktop: diagPort{name: "desktop.leased", inner: copilotvscodeinstall.NewCursorDesktop(gate, binding, backend), log: diag},
		SendWebhook: diagSender("webhook.leased", copilotvscodeinstall.NewCursorWebhookSender(gate, binding, diagSender("webhook.http", func(ctx context.Context, cfg *config.Config, message webhook.SendContext) error {
			sender := webhook.NewWithContext(ctx, cfg)
			defer func() { _ = sender.Shutdown(50 * time.Millisecond) }()
			return sender.SendWithContext(message)
		}, diag)), diag),
	}
	receipt := consumer.Consume(ctx, facts, deadline)
	diag.mark("receipt %+v", receipt)
	return 0
}

// The locator selects only the current wizard layout. Store.Load validates
// persisted public linkage; these checks select the exact recorded Cursor facts
// for the fixed adapter. NewCursorGate owns repeated physical/receipt/projection
// proof, effective consent and retained effect leases, including drift refusal.
func cursorInstalledInputs(ctx context.Context, b portable.Binding, snapshot installruntime.InstalledSnapshot, temp string) (uapinstaller.Config, cursorinstall.Authority, error) {
	root := filepath.Join(filepath.Dir(b.ControlRoot), "uap")
	cfg := uapinstaller.Config{StateRoot: filepath.Join(root, "state"), StateFile: filepath.Join(root, "state", "state-v2.json"),
		LockFile: filepath.Join(root, "state", "mutation.lock"), OperationsDir: filepath.Join(root, "state", "operations"),
		PluginDataBase: filepath.Join(root, "plugin-data"), ManagedRoot: filepath.Join(root, "managed"), TempRoot: temp}
	fixed, err := cursorinstall.InstalledAuthority(ctx, b, snapshot, cfg.StateFile)
	return cfg, fixed, err
}
