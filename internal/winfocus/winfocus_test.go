package winfocus

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestEncodeDecodeURIRoundTrip(t *testing.T) {
	cases := []FocusContext{
		{HWND: 123456, PID: 4242, Title: "✳ Claude Code", Folder: "my-project"},
		{HWND: 0, PID: 0, Title: "", Folder: "only-folder"},
		{WarpURL: "warp://session/6b7be92641ae8ced80188a4d87e4b200"},
		{Title: "spaces and / slashes & ampersands"},
		{HWND: 9007199254740991}, // large handle value
		{},
	}
	for _, want := range cases {
		uri := want.EncodeURI()
		if !strings.HasPrefix(uri, ProtocolScheme+":") {
			t.Fatalf("EncodeURI = %q, want %q prefix", uri, ProtocolScheme+":")
		}
		got, err := DecodeURI(uri)
		if err != nil {
			t.Fatalf("DecodeURI(%q) error: %v", uri, err)
		}
		if got != want {
			t.Errorf("round trip mismatch:\n got  %+v\n want %+v", got, want)
		}
	}
}

func TestEncodeURIPayloadIsURISafe(t *testing.T) {
	// RawURLEncoding must not emit characters that break a URI or the "%1"
	// registry command substitution.
	uri := FocusContext{Title: "C:\\path with spaces/+=&", Folder: "x"}.EncodeURI()
	payload := strings.TrimPrefix(uri, ProtocolScheme+":")
	for _, bad := range []string{"/", "+", "=", " "} {
		if strings.Contains(payload, bad) {
			t.Errorf("payload %q contains unsafe %q", payload, bad)
		}
	}
}

func TestDecodeURITolerantOfShellMangling(t *testing.T) {
	base := FocusContext{PID: 77, Folder: "repo"}
	payload := strings.TrimPrefix(base.EncodeURI(), ProtocolScheme+":")

	variants := []string{
		ProtocolScheme + ":" + payload,
		strings.ToUpper(ProtocolScheme) + ":" + payload, // scheme case-insensitive
		ProtocolScheme + "://" + payload,                // authority separator
		ProtocolScheme + ":" + payload + "/",            // trailing slash
		"  " + ProtocolScheme + ":" + payload + "\n",    // surrounding whitespace
	}
	for _, v := range variants {
		got, err := DecodeURI(v)
		if err != nil {
			t.Fatalf("DecodeURI(%q) error: %v", v, err)
		}
		if got != base {
			t.Errorf("DecodeURI(%q) = %+v, want %+v", v, got, base)
		}
	}
}

func TestDecodeURIEmptyAndInvalid(t *testing.T) {
	if c, err := DecodeURI(ProtocolScheme + ":"); err != nil || c.HasTarget() {
		t.Errorf("empty payload: got %+v err %v, want zero context no error", c, err)
	}
	if _, err := DecodeURI(ProtocolScheme + ":!!!not-base64!!!"); err == nil {
		t.Error("expected error for invalid base64 payload")
	}
}

func TestHasTarget(t *testing.T) {
	if (FocusContext{}).HasTarget() {
		t.Error("zero context should not have a target")
	}
	for _, c := range []FocusContext{{HWND: 1}, {PID: 1}, {Title: "x"}, {Folder: "x"}, {WarpURL: "warp://session/6b7be92641ae8ced80188a4d87e4b200"}} {
		if !c.HasTarget() {
			t.Errorf("%+v should have a target", c)
		}
	}
}

func TestNearestAncestorWindowStopsAtShell(t *testing.T) {
	// hook(1) -> cmd(2) -> claude(3) -> cmd(4) -> explorer(5): Windows Terminal
	// hosts the console by default-terminal handoff but is not an ancestor, so
	// Explorer's "Program Manager" desktop window must not become the target.
	parents := map[uint32]uint32{1: 2, 2: 3, 3: 4, 4: 5, 5: 0}
	windows := map[uint32]uintptr{5: 500}
	shell := map[uint32]bool{5: true}

	hwnd, pid := nearestAncestorWindow(1, parents, shell, func(p uint32) uintptr { return windows[p] })
	if hwnd != 0 || pid != 0 {
		t.Errorf("nearestAncestorWindow = (%d, %d), want (0, 0): the shell's windows are never a target", hwnd, pid)
	}
}

func TestNearestAncestorWindowReturnsWindowedAncestor(t *testing.T) {
	// hook(1) -> claude(2) -> Code(3) -> explorer(4)
	parents := map[uint32]uint32{1: 2, 2: 3, 3: 4}
	windows := map[uint32]uintptr{3: 300, 4: 400}
	shell := map[uint32]bool{4: true}

	hwnd, pid := nearestAncestorWindow(1, parents, shell, func(p uint32) uintptr { return windows[p] })
	if hwnd != 300 || pid != 3 {
		t.Errorf("nearestAncestorWindow = (%d, %d), want (300, 3)", hwnd, pid)
	}
}

func TestPickTmuxPane(t *testing.T) {
	listing := "%26\t22576\t0\t3\t0\tlogrocket\r\n%26\t34756\tother-stuff\t2\t0\tnotifications\r\n" +
		"%7\t100\twork\t1\t2\tpwsh\r\n%8\t100\twork\t4\t0\tlinked\r\n%8\t100\tother\t1\t0\tlinked\r\n"
	psmux := tmuxServerPIDs("/tmp/psmux-34756/default,53647,0")
	tests := []struct {
		name, pane             string
		pids                   map[string]bool
		target, window, server string
	}{
		{"tmux server pid field", "%7", tmuxServerPIDs("/tmp/tmux-501/default,100,0"), "work:1.2", "pwsh", "100"},
		{"psmux server pid breaks tie", "%26", psmux, "other-stuff:2.0", "notifications", "34756"},
		{"unique pane on another server", "%7", psmux, "", "", ""},
		{"no server pid match", "%26", tmuxServerPIDs("/tmp/tmux-501/default,1,0"), "", "", ""},
		{"linked window in two sessions", "%8", tmuxServerPIDs("/tmp/tmux-501/default,100,0"), "", "", ""},
		{"missing pane", "%99", psmux, "", "", ""},
	}
	for _, tt := range tests {
		target, window, server := pickTmuxPane(listing, tt.pane, tt.pids)
		if target != tt.target || window != tt.window || server != tt.server {
			t.Errorf("%s: got (%q, %q, %q), want (%q, %q, %q)", tt.name, target, window, server, tt.target, tt.window, tt.server)
		}
	}
}

func TestDecorateTitle(t *testing.T) {
	if got := DecorateTitle("✅ Completed", FocusContext{Folder: "x"}); got != "✅ Completed" {
		t.Errorf("outside tmux title changed: %q", got)
	}
	got := DecorateTitle("✅ Completed", FocusContext{TmuxTarget: "work:2.1", TmuxWindow: "pwsh"})
	if got != "✅ Completed · pwsh (work:2)" {
		t.Errorf("DecorateTitle = %q", got)
	}
}

func TestTmuxContextRoundTrip(t *testing.T) {
	in := FocusContext{TmuxTarget: "work:2.1", TmuxWindow: "my window", TmuxPane: "%7", TmuxServer: "100"}
	if !in.HasTarget() {
		t.Fatal("tmux-only context should be a target")
	}
	out, err := DecodeURI(in.EncodeURI())
	if err != nil || out != in {
		t.Fatalf("round trip = %+v, %v", out, err)
	}
}

// fakeTmux answers runTmux calls from a table keyed by the joined args.
func fakeTmux(t *testing.T, replies map[string]string) *[]string {
	t.Helper()
	var calls []string
	orig := runTmux
	t.Cleanup(func() { runTmux = orig })
	runTmux = func(_ context.Context, args ...string) ([]byte, error) {
		key := strings.Join(args, " ")
		calls = append(calls, key)
		if out, ok := replies[key]; ok {
			return []byte(out), nil
		}
		if strings.HasPrefix(key, "select-") || strings.HasPrefix(key, "switch-client") {
			return nil, nil
		}
		return nil, errors.New("unexpected tmux call: " + key)
	}
	return &calls
}

const (
	paneQuery   = "display-message -p -t work:.%7 #{pane_id}\t#{pid}\t#{window_id}"
	clientQuery = "list-clients -F #{client_tty}\t#{client_pid}\t#{client_session}"
)

func TestFocusTmuxSelectsByID(t *testing.T) {
	const selection = "|select-window -t work:@3|select-pane -t work:@3.%7"
	tests := []struct {
		name, clients string
		pid           uint32
		want          string
	}{
		{"client already in session", "/dev/pts/1\t32280\tother\r\n/dev/pts/2\t4411\twork\r\n", 4411, selection},
		{"client in another session", "/dev/pts/1\t32280\tother\r\n", 32280,
			"|switch-client -c /dev/pts/1 -t work:@3.%7" + selection},
	}
	for _, tt := range tests {
		calls := fakeTmux(t, map[string]string{paneQuery: "%7\t100\t@3\r\n", clientQuery: tt.clients})
		pid, err := focusTmux(context.Background(), "work:2.1", "%7", "100")
		if err != nil || pid != tt.pid {
			t.Errorf("%s: focusTmux = %d, %v", tt.name, pid, err)
		}
		want := paneQuery + "|" + clientQuery + tt.want
		if got := strings.Join(*calls, "|"); got != want {
			t.Errorf("%s: calls:\n got  %q\n want %q", tt.name, got, want)
		}
	}
}

func TestFocusTmuxStalePane(t *testing.T) {
	for _, reply := range []string{"%9\t100\t@3\n", "%7\t200\t@3\n", "%7\t100\t\n", "\n"} {
		calls := fakeTmux(t, map[string]string{paneQuery: reply})
		if _, err := focusTmux(context.Background(), "work:2.1", "%7", "100"); err == nil {
			t.Fatalf("reply %q: reused pane or server should be refused", reply)
		}
		if len(*calls) != 1 {
			t.Errorf("reply %q: stale pane ran more than the check: %q", reply, *calls)
		}
	}
}

func TestFocusTmuxRejectsUnsafeTargets(t *testing.T) {
	calls := fakeTmux(t, nil)
	for _, tc := range [][3]string{
		{"-t evil:1.0", "%1", "1"}, {"work;kill-server:1.0", "%1", "1"}, {"work:1.0;", "%1", "1"},
		{"work:1", "%1", "1"}, {"work:1.0", "1", "1"}, {"work:1.0", "", "1"},
		{"work:1.0", "%1", ""}, {"work:1.0", "%1", "-1"},
	} {
		if _, err := focusTmux(context.Background(), tc[0], tc[1], tc[2]); err == nil {
			t.Errorf("accepted target %q pane %q server %q", tc[0], tc[1], tc[2])
		}
	}
	if pid, err := focusTmux(context.Background(), "", "", ""); pid != 0 || err != nil {
		t.Errorf("empty target = %d, %v", pid, err)
	}
	if len(*calls) != 0 {
		t.Errorf("unsafe targets ran tmux: %q", *calls)
	}
}

func TestCaptureTmux(t *testing.T) {
	t.Setenv("TMUX", "/tmp/psmux-34756/default,53647,0")
	t.Setenv("TMUX_PANE", "%26")
	fakeTmux(t, map[string]string{
		"list-panes -a -F #{pane_id}\t#{pid}\t#{session_name}\t#{window_index}\t#{pane_index}\t#{window_name}": "%26\t22576\t0\t3\t0\tlogrocket\n%26\t34756\tother-stuff\t2\t0\tnotifications\n",
	})
	got := CaptureTmux(context.Background(), FocusContext{Folder: "x"})
	want := FocusContext{Folder: "x", TmuxTarget: "other-stuff:2.0", TmuxWindow: "notifications", TmuxPane: "%26", TmuxServer: "34756"}
	if got != want {
		t.Errorf("CaptureTmux = %+v, want %+v", got, want)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls := fakeTmux(t, nil)
	if got := CaptureTmux(ctx, FocusContext{Folder: "x"}); got.TmuxTarget != "" || len(*calls) != 0 {
		t.Errorf("canceled capture = %+v, calls %q", got, *calls)
	}

	t.Setenv("TMUX", "")
	if got := CaptureTmux(context.Background(), FocusContext{Folder: "x"}); got != (FocusContext{Folder: "x"}) {
		t.Errorf("outside tmux changed context: %+v", got)
	}
}

func TestTmuxClient(t *testing.T) {
	// The first line is a control-mode client, which has no tty.
	fakeTmux(t, map[string]string{
		clientQuery: "\t9\twork \r\n/dev/pts/1\t32280\twork\r\n/dev/pts/2\t4411\twork \r\n",
	})
	for session, want := range map[string]string{"work ": "/dev/pts/2", "work": "/dev/pts/1", "gone": "/dev/pts/1"} {
		if tty, _, _ := tmuxClient(context.Background(), session); tty != want {
			t.Errorf("tmuxClient(%q) = %q, want %q", session, tty, want)
		}
	}
}

func TestCaptureTmuxSkipsShortBudget(t *testing.T) {
	t.Setenv("TMUX", "/tmp/psmux-34756/default,53647,0")
	t.Setenv("TMUX_PANE", "%26")
	calls := fakeTmux(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if got := CaptureTmux(ctx, FocusContext{Folder: "x"}); got.TmuxTarget != "" || len(*calls) != 0 {
		t.Errorf("short budget captured %+v, calls %q", got, *calls)
	}
}
