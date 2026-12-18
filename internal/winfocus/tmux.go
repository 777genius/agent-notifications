// ABOUTME: tmux/psmux pane capture and switching for Windows click-to-focus.
package winfocus

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/777genius/agent-notifications/internal/platform"
)

// runTmux runs the tmux CLI (psmux ships both names) without a console window.
var runTmux = func(args ...string) ([]byte, error) {
	bin, err := exec.LookPath("tmux")
	if err != nil {
		if bin, err = exec.LookPath("psmux"); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	platform.SetDetachedProcAttr(cmd)
	return cmd.Output()
}

// captureTmux returns the "session:window.pane" target and window name of the
// pane hosting this process, or empty strings outside tmux.
func captureTmux() (target, window string) {
	pane, env := os.Getenv("TMUX_PANE"), os.Getenv("TMUX")
	if env == "" || pane == "" {
		return "", ""
	}
	out, err := runTmux("list-panes", "-a", "-F",
		"#{pane_id}\t#{pid}\t#{session_name}\t#{window_index}\t#{pane_index}\t#{window_name}")
	if err != nil {
		return "", ""
	}
	return pickTmuxPane(string(out), pane, tmuxServerPIDs(env))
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

// pickTmuxPane finds pane in a list-panes listing. psmux runs one server per
// session and repeats pane ids across them, so the server pid breaks ties;
// remaining ambiguity yields no target rather than a wrong jump.
func pickTmuxPane(listing, pane string, serverPIDs map[string]bool) (target, window string) {
	var matches [][]string
	for _, line := range strings.Split(listing, "\n") {
		f := strings.SplitN(strings.TrimRight(line, "\r"), "\t", 6)
		if len(f) != 6 || f[0] != pane {
			continue
		}
		if serverPIDs[f[1]] {
			matches = [][]string{f}
			break
		}
		matches = append(matches, f)
	}
	if len(matches) != 1 {
		return "", ""
	}
	f := matches[0]
	return fmt.Sprintf("%s:%s.%s", f[2], f[3], f[4]), f[5]
}

// tmuxWindowTarget trims the pane suffix: "s:2.0" -> "s:2".
func tmuxWindowTarget(target string) string {
	if i := strings.LastIndexByte(target, '.'); i > strings.LastIndexByte(target, ':') {
		return target[:i]
	}
	return target
}

// focusTmux points the attached client at target. The target comes from a
// clickable URI, so anything that could parse as a flag is refused.
func focusTmux(target string) error {
	if target == "" {
		return nil
	}
	if strings.HasPrefix(target, "-") {
		return fmt.Errorf("winfocus: invalid tmux target %q", target)
	}
	// Fails harmlessly when no client is attached; select-* still applies.
	_, _ = runTmux("switch-client", "-t", target)
	if _, err := runTmux("select-window", "-t", tmuxWindowTarget(target)); err != nil {
		return fmt.Errorf("winfocus: tmux select-window %s: %w", target, err)
	}
	if _, err := runTmux("select-pane", "-t", target); err != nil {
		return fmt.Errorf("winfocus: tmux select-pane %s: %w", target, err)
	}
	return nil
}

// tmuxClientPID returns the pid of the first attached tmux client, or 0.
func tmuxClientPID() uint32 {
	out, err := runTmux("list-clients", "-F", "#{client_pid}")
	if err != nil {
		return 0
	}
	first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	pid, _ := strconv.ParseUint(strings.TrimSpace(first), 10, 32)
	return uint32(pid)
}
