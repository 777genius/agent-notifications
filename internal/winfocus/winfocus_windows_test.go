//go:build windows

package winfocus

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

func TestFocusHandlerExecutablePrefersSibling(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "claude-notifications-windows-amd64.exe")
	sibling := filepath.Join(dir, "claude-notifications-windows-amd64-focus.exe")

	if err := os.WriteFile(sibling, []byte("stub"), 0o644); err != nil {
		t.Fatalf("write sibling: %v", err)
	}

	if got := focusHandlerExecutable(exe); got != sibling {
		t.Errorf("focusHandlerExecutable(%q) = %q, want %q", exe, got, sibling)
	}
}

func TestFocusHandlerExecutableFallsBackWhenSiblingMissing(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "claude-notifications-windows-amd64.exe")

	if got := focusHandlerExecutable(exe); got != exe {
		t.Errorf("focusHandlerExecutable(%q) = %q, want %q (fallback to self)", exe, got, exe)
	}
}

func TestWindowForPIDPrefersFolderMatchOverForegroundHint(t *testing.T) {
	// Two windows share one PID (e.g. Windows Terminal's shared "monarch"
	// process hosting one window per project). The foreground hint points at
	// the wrong project's window; the folder-title match must win anyway.
	const sharedPID = 42
	list := []winInfo{
		{hwnd: 1, pid: sharedPID, title: "project-b - Windows Terminal"},
		{hwnd: 2, pid: sharedPID, title: "project-a - Windows Terminal"},
	}

	got := windowForPID(list, sharedPID, "project-a", 1 /* fg hint wrongly points at window 1 */)
	if got != 2 {
		t.Errorf("windowForPID = %d, want 2 (folder match should beat the foreground hint)", got)
	}
}

func TestWindowForPIDFallsBackToHintWhenNoFolderMatch(t *testing.T) {
	const pid = 7
	list := []winInfo{
		{hwnd: 10, pid: pid, title: "unrelated title"},
		{hwnd: 11, pid: pid, title: "also unrelated"},
	}

	got := windowForPID(list, pid, "project-a", 11)
	if got != 11 {
		t.Errorf("windowForPID = %d, want 11 (hint) when no window title matches the folder", got)
	}
}

func TestWindowForPIDFallsBackToFirstTitledWindow(t *testing.T) {
	const pid = 9
	list := []winInfo{
		{hwnd: 20, pid: pid, title: ""},
		{hwnd: 21, pid: pid, title: "some title"},
	}

	got := windowForPID(list, pid, "", 0)
	if got != 21 {
		t.Errorf("windowForPID = %d, want 21 (first titled window)", got)
	}
}

// Explorer owns the desktop and is an ancestor of every session started from it.
// This child of Explorer has no window, so only the folder is left to go by.
func TestCaptureFocusContextIgnoresDesktop(t *testing.T) {
	const childEnv = "WINFOCUS_TEST_EXPLORER_CHILD"
	if os.Getenv(childEnv) != "" {
		want := FocusContext{Folder: "project-a"}
		if got, _ := captureFocusContext(`C:\src\project-a`, ""); got != want {
			t.Fatalf("captured %+v, want %+v", got, want)
		}
		return
	}

	pid := DesktopPID()
	if pid == 0 {
		t.Skip("this session has no desktop")
	}
	explorer, err := windows.OpenProcess(windows.PROCESS_CREATE_PROCESS|windows.PROCESS_DUP_HANDLE, false, pid)
	if err != nil {
		t.Skipf("cannot start a child of Explorer: %v", err)
	}
	defer windows.CloseHandle(explorer)

	cmd := exec.Command(os.Args[0], "-test.run=^TestCaptureFocusContextIgnoresDesktop$")
	cmd.Env = append(os.Environ(), childEnv+"=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{ParentProcess: syscall.Handle(explorer), CreationFlags: windows.CREATE_NO_WINDOW}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// A toast shown by an older version may still carry the desktop as its target.
func TestResolveWindowIgnoresStoredDesktop(t *testing.T) {
	shell, _, _ := procGetShellWindow.Call()
	if shell == 0 {
		t.Skip("this session has no desktop")
	}
	ctx := FocusContext{HWND: int64(shell), PID: DesktopPID()}
	if got := resolveWindow(ctx); got != 0 {
		t.Fatalf("resolveWindow = %#x, want no window for the desktop %#x", got, shell)
	}
}
