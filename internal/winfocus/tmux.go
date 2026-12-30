// ABOUTME: tmux/psmux pane capture and switching for Windows click-to-focus.
package winfocus

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/777genius/agent-notifications/internal/platform"
)

// runTmux runs the tmux CLI (psmux ships both names) without a console window,
// capped at two seconds within the caller's budget.
var runTmux = func(ctx context.Context, args ...string) ([]byte, error) {
	bin, err := exec.LookPath("tmux")
	if err != nil {
		if bin, err = exec.LookPath("psmux"); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	platform.SetDetachedProcAttr(cmd)
	// A killed shim can leave a child holding the output pipe open.
	cmd.WaitDelay = 100 * time.Millisecond
	return cmd.Output()
}

// Targets arrive through a clickable URI, so only "session:window.pane" with no
// flag prefix or command separators is accepted.
var tmuxTargetRe = regexp.MustCompile(`^[^-;:\r\n][^;:\r\n]*:[0-9]+\.[0-9]+$`)
var tmuxPaneRe = regexp.MustCompile(`^%[0-9]+$`)
var tmuxWindowRe = regexp.MustCompile(`^@[0-9]+$`)
var tmuxServerRe = regexp.MustCompile(`^[0-9]+$`)

// CaptureTmux adds the tmux pane hosting this process to c; outside tmux c is
// returned unchanged. The lookup is skipped when under a second of the
// caller's budget is left, so later delivery stages keep their time.
func CaptureTmux(ctx context.Context, c FocusContext) FocusContext {
	pane, env := os.Getenv("TMUX_PANE"), os.Getenv("TMUX")
	if env == "" || pane == "" || ctx.Err() != nil {
		return c
	}
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) < time.Second {
		return c
	}
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	out, err := runTmux(ctx, "list-panes", "-a", "-F",
		"#{pane_id}\t#{pid}\t#{session_name}\t#{window_index}\t#{pane_index}\t#{window_name}")
	if err != nil {
		return c
	}
	if target, window, server := pickTmuxPane(string(out), pane, tmuxServerPIDs(env)); target != "" {
		c.TmuxTarget, c.TmuxWindow, c.TmuxPane, c.TmuxServer = target, window, pane, server
	}
	return c
}

// tmuxServerPIDs extracts server pid candidates from $TMUX: tmux puts it in the
// second field, psmux in the socket dir ("/tmp/psmux-34756/default,53647,0").
func tmuxServerPIDs(env string) map[string]bool {
	pids := map[string]bool{}
	fields := strings.Split(env, ",")
	if len(fields) > 1 {
		pids[fields[1]] = true
	}
	if _, rest, ok := strings.Cut(fields[0], "psmux-"); ok {
		pid, _, _ := strings.Cut(rest, "/")
		pids[pid] = true
	}
	return pids
}

// pickTmuxPane finds pane on this process's server in a list-panes listing.
// psmux runs one server per session and repeats pane ids across them, and a
// linked window lists one pane under several sessions, so anything but exactly
// one match yields no target rather than a wrong jump.
func pickTmuxPane(listing, pane string, serverPIDs map[string]bool) (target, window, server string) {
	var matches [][]string
	for _, line := range strings.Split(listing, "\n") {
		f := strings.SplitN(strings.TrimRight(line, "\r"), "\t", 6)
		if len(f) == 6 && f[0] == pane && serverPIDs[f[1]] {
			matches = append(matches, f)
		}
	}
	if len(matches) != 1 {
		return "", "", ""
	}
	f := matches[0]
	return fmt.Sprintf("%s:%s.%s", f[2], f[3], f[4]), f[5], f[1]
}

// tmuxWindowTarget trims the pane suffix: "s:2.0" -> "s:2".
func tmuxWindowTarget(target string) string {
	if i := strings.LastIndexByte(target, '.'); i > strings.LastIndexByte(target, ':') {
		return target[:i]
	}
	return target
}

// focusTmux points a client at the captured pane after confirming it still
// lives in the captured session and server, and returns that client's pid for
// raising its window. Selection goes by window and pane id, so a layout change
// cannot redirect it to another pane. The session qualifies them because psmux
// repeats ids across sessions, and the window id is needed because psmux 3.4.0
// ignores select-window for a target without a window part.
func focusTmux(ctx context.Context, target, pane, server string) (uint32, error) {
	if target == "" {
		return 0, nil
	}
	if !tmuxTargetRe.MatchString(target) || !tmuxPaneRe.MatchString(pane) || !tmuxServerRe.MatchString(server) {
		return 0, fmt.Errorf("winfocus: invalid tmux target %q pane %q server %q", target, pane, server)
	}
	session, _, _ := strings.Cut(target, ":")
	out, err := runTmux(ctx, "display-message", "-p", "-t", session+":."+pane, "#{pane_id}\t#{pid}\t#{window_id}")
	if err != nil {
		return 0, fmt.Errorf("winfocus: tmux pane %s in session %q: %w", pane, session, err)
	}
	window, ok := strings.CutPrefix(strings.TrimSpace(string(out)), pane+"\t"+server+"\t")
	if !ok || !tmuxWindowRe.MatchString(window) {
		return 0, fmt.Errorf("winfocus: tmux session %q no longer has pane %s on server %s", session, pane, server)
	}
	windowTarget := session + ":" + window
	paneTarget := windowTarget + "." + pane
	tty, pid, shown := tmuxClient(ctx, session)
	// psmux 3.4.0 ignores -c and switches its most recently active client, so
	// a client that already shows the session is left to the selection below.
	if tty != "" && !shown {
		if _, err := runTmux(ctx, "switch-client", "-c", tty, "-t", paneTarget); err != nil {
			return 0, fmt.Errorf("winfocus: tmux switch-client %s: %w", paneTarget, err)
		}
	}
	if _, err := runTmux(ctx, "select-window", "-t", windowTarget); err != nil {
		return pid, fmt.Errorf("winfocus: tmux select-window %s: %w", windowTarget, err)
	}
	if _, err := runTmux(ctx, "select-pane", "-t", paneTarget); err != nil {
		return pid, fmt.Errorf("winfocus: tmux select-pane %s: %w", paneTarget, err)
	}
	return pid, nil
}

// tmuxClient returns the tty and pid of the attached client showing session,
// else of the first attached client, if any; shown reports which one it is.
func tmuxClient(ctx context.Context, session string) (tty string, pid uint32, shown bool) {
	out, err := runTmux(ctx, "list-clients", "-F", "#{client_tty}\t#{client_pid}\t#{client_session}")
	if err != nil {
		return "", 0, false
	}
	var chosen []string
	for _, line := range strings.Split(string(out), "\n") {
		// Only the line ending is trimmed: a session name may end in spaces.
		f := strings.SplitN(strings.TrimRight(line, "\r"), "\t", 3)
		if len(f) != 3 || f[0] == "" {
			continue
		}
		if chosen == nil || (f[2] == session && chosen[2] != session) {
			chosen = f
		}
	}
	if chosen == nil {
		return "", 0, false
	}
	id, _ := strconv.ParseUint(chosen[1], 10, 32)
	return chosen[0], uint32(id), chosen[2] == session
}
