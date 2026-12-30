package codexsetup

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// trustTimeout bounds the whole app-server exchange.
const trustTimeout = 20 * time.Second

// TrustManagedHooks marks this plugin's own user hooks.json entries as trusted
// in the Codex user config, so the user does not have to review them in /hooks.
//
// It never computes a hash itself: Codex's own app-server reports the current
// key and hash of every discovered hook (hooks/list) and writes the state
// (config/batchWrite), so the result matches whatever hash scheme the installed
// Codex uses. Only handlers whose command is exactly one of this plugin's
// generated commands for installDir are trusted; foreign hooks are untouched.
// Returns the number of trusted entries. An error means the user must still
// review the hooks manually in /hooks.
func TrustManagedHooks(ctx context.Context, codexExecutable, codexHome, installDir string) (int, error) {
	if !filepath.IsAbs(codexExecutable) || !filepath.IsAbs(codexHome) {
		return 0, errors.New("absolute codex executable and home are required")
	}
	ctx, cancel := context.WithTimeout(ctx, trustTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, codexExecutable, "app-server")
	cmd.Env = trustEnv(codexHome)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return 0, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return 0, err
	}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	defer func() { _ = stdin.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	c := &rpcConn{in: stdin, out: bufio.NewReaderSize(stdout, 1<<20)}

	if _, err := c.call(1, "initialize", map[string]any{"clientInfo": map[string]any{"name": "agent-notifications-setup", "version": "1"}}); err != nil {
		return 0, err
	}
	if err := c.notify("initialized"); err != nil {
		return 0, err
	}
	listed, err := c.hooks(2)
	if err != nil {
		return 0, err
	}
	owned := map[string]bool{}
	for _, event := range SortedEvents() {
		posix, windows := HookCommands(installDir, event)
		owned[posix], owned[windows] = true, true
	}
	hooksPath := filepath.Join(codexHome, "hooks.json")
	state := map[string]any{}
	for _, h := range listed {
		if h.Source != "user" || h.IsManaged || h.Command == "" || !owned[h.Command] || !sameFile(h.SourcePath, hooksPath) {
			continue
		}
		state[h.Key] = map[string]any{"trusted_hash": h.CurrentHash}
	}
	if len(state) == 0 {
		return 0, errors.New("no managed hooks reported by codex")
	}
	edits := []map[string]any{{"keyPath": "hooks.state", "mergeStrategy": "upsert", "value": state}}
	if _, err := c.call(3, "config/batchWrite", map[string]any{"edits": edits, "reloadUserConfig": false}); err != nil {
		return 0, err
	}
	after, err := c.hooks(4)
	if err != nil {
		return 0, err
	}
	trusted := 0
	for _, h := range after {
		if _, ok := state[h.Key]; ok {
			if h.TrustStatus != "trusted" {
				return trusted, fmt.Errorf("codex still reports hook %s as %s", h.Key, h.TrustStatus)
			}
			trusted++
		}
	}
	return trusted, nil
}

func sameFile(a, b string) bool {
	if a == b {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

func trustEnv(codexHome string) []string {
	env := []string{"CODEX_HOME=" + codexHome}
	for _, key := range []string{"PATH", "HOME", "USERPROFILE", "SystemRoot", "WINDIR", "ComSpec", "PATHEXT", "TMP", "TEMP", "TMPDIR"} {
		if v, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+v)
		}
	}
	return env
}

type listedHook struct {
	Key         string `json:"key"`
	CurrentHash string `json:"currentHash"`
	TrustStatus string `json:"trustStatus"`
	Source      string `json:"source"`
	SourcePath  string `json:"sourcePath"`
	IsManaged   bool   `json:"isManaged"`
	Command     string `json:"command"`
}

type rpcConn struct {
	in  io.Writer
	out *bufio.Reader
}

func (c *rpcConn) notify(method string) error {
	return c.send(map[string]any{"method": method})
}

func (c *rpcConn) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = c.in.Write(append(b, '\n'))
	return err
}

func (c *rpcConn) call(id int, method string, params any) (json.RawMessage, error) {
	if err := c.send(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	for {
		line, err := c.out.ReadBytes('\n')
		if err != nil {
			return nil, fmt.Errorf("codex app-server %s: %w", method, err)
		}
		var msg struct {
			ID     *int            `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(line, &msg) != nil || msg.ID == nil || *msg.ID != id {
			continue
		}
		if msg.Error != nil {
			return nil, fmt.Errorf("codex app-server %s: %s", method, msg.Error.Message)
		}
		return msg.Result, nil
	}
}

func (c *rpcConn) hooks(id int) ([]listedHook, error) {
	raw, err := c.call(id, "hooks/list", map[string]any{"cwds": []string{}})
	if err != nil {
		return nil, err
	}
	var res struct {
		Data []struct {
			Hooks []listedHook `json:"hooks"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	var out []listedHook
	for _, d := range res.Data {
		out = append(out, d.Hooks...)
	}
	return out, nil
}
