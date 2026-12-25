package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"

	"github.com/777genius/agent-notifications/internal/installruntime"
)

// explainMissingProfiles adds missingProfilesHint to a refused installation.
func explainMissingProfiles(control string, cause error) error {
	if cause == nil {
		return nil
	}
	if hint := missingProfilesHint(control); hint != "" {
		return fmt.Errorf("%w\n%s", cause, hint)
	}
	return cause
}

// missingProfilesHint names the repair command when missing client profiles are
// recorded. The running installer is usually a staged download that is deleted
// right after its refusal, while the installed release may predate the command,
// so it keeps a copy that the user can still run. Nothing is recovered here.
func missingProfilesHint(control string) string {
	root := control
	if root == "" {
		var err error
		if root, err = installruntime.ControlRoot(); err != nil {
			return ""
		}
	}
	ledger, _, err := installruntime.ReadOwnership(root)
	if err != nil || len(installruntime.MissingProfiles(ledger)) == 0 {
		return ""
	}
	executable, err := durableInstaller(ledger)
	if err != nil {
		return installruntime.MissingProfileAction
	}
	args := []string{executable, "internal-install-runtime", "--list-missing-profiles"}
	if control != "" {
		if root, err = installruntime.CanonicalPath(root); err != nil {
			return installruntime.MissingProfileAction
		}
		args = append(args, "--control-root", root)
	}
	command := strings.Join(quoteWizardArgs(args), " ")
	if strings.ContainsFunc(command, unicode.IsControl) {
		return installruntime.MissingProfileAction
	}
	shell := ""
	if runtime.GOOS == "windows" {
		shell = " in PowerShell"
	}
	return "Files of a recorded client profile are missing. If its drive is not mounted, reconnect it and retry. If the profile was deleted, run this read-only command" + shell + " to see how to recover:\n  " + command
}

// durableInstaller returns the running executable when the installation owns it,
// otherwise a private copy of it in the user cache, replaced on each release.
func durableInstaller(ledger installruntime.Ledger) (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	if _, owned := installruntime.OwnedFile(ledger, executable); owned {
		return executable, nil
	}
	data, err := os.ReadFile(executable)
	if err != nil {
		return "", err
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cache, "agent-notifications", "recovery")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "claude-notifications")
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
		if saved, err := os.ReadFile(path); err == nil && bytes.Equal(saved, data) && os.Chmod(path, 0700) == nil {
			return path, nil
		}
	}
	temporary, err := os.CreateTemp(dir, ".claude-notifications-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(temporary.Name()) }()
	_, err = temporary.Write(data)
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(temporary.Name(), 0700)
	}
	if err == nil {
		err = os.Rename(temporary.Name(), path)
	}
	return path, err
}
