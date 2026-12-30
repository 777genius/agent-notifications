//go:build windows

package notifier

import (
	"context"
	"os"

	"github.com/777genius/agent-notifications/internal/winfocus"
)

// Seams so tests can drive hasNativeTerminal without real windows.
var (
	captureLocalWindowsTerminal = winfocus.CaptureContext
	desktopPID                  = winfocus.DesktopPID
)

func (n *Notifier) sendNativeDesktopContext(ctx context.Context, sound, title, body, subtitle, _, cwd, icon string, opts sendOptions) error {
	if subtitle != "" {
		body = subtitle + "\n" + body
	}
	toast := windowsToastPayload{AppID: windowsToastAppID, Title: title, Body: body, Icon: icon, Silent: true}
	if n.cfg.Notifications.Desktop.ClickToFocus && !opts.noFocus {
		if err := winfocus.EnsureRegistered(); err != nil {
			return err
		}
		focus, _ := winfocus.CaptureContext(ctx, cwd)
		if focus = winfocus.CaptureTmux(ctx, focus); focus.HasTarget() {
			toast.ActivationType, toast.ActivationArguments = "protocol", focus.EncodeURI()
			toast.Title = winfocus.DecorateTitle(title, focus)
		}
	}
	if err := submitWindowsToast(ctx, toast); err != nil {
		return err
	}
	return n.playSoundContext(ctx, sound, opts)
}
func hasNativeTerminal(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	if os.Getenv("WT_SESSION") != "" {
		return true
	}
	if focus, ok := captureLocalWindowsTerminal(ctx, ""); ok && focus.HWND != 0 && focus.PID != 0 {
		return true
	}
	// A session started from Explorer is local even if its terminal is not an
	// ancestor, as with Windows Terminal as the default terminal.
	parents, err := processSnapshot()
	return err == nil && pidFocused(desktopPID(), uint32(os.Getpid()), parents)
}
func desktopDNDContext(context.Context) bool { return false }
func terminalHasFocusContext(ctx context.Context, session, cwd string) bool {
	return ctx.Err() == nil && terminalHasFocus(session, cwd)
}
