package installruntime

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/777genius/agent-notifications/internal/codexcommand"
)

// The reported ledger: two throwaway Codex profiles deleted by the OS, a direct
// MCP registration on the primary runtime whose config vanished with the first
// one, and retained Gemini and private OpenCode registrations.
func newMissingProfilesFixture(t *testing.T) (f *orphanFixture, second, mcpID string) {
	t.Helper()
	f = newRetainedConsumersFixture(t)
	runtimeRoot := filepath.Join(f.root, "second-codex", codexcommand.InstallDirName)
	hooks := filepath.Join(filepath.Dir(runtimeRoot), "hooks.json")
	second = "codex:" + hooks
	orphanWrite(t, hooks, "inert second registration")
	var err error
	f.before, err = Commit(f.ctx, Request{ControlRoot: f.control, RuntimeRoot: runtimeRoot, Owner: "existing-installer", ConsumerID: second,
		Consumer: Consumer{Registration: hooks, Commands: codexcommand.Commands(runtimeRoot)}, Files: []File{
			{Path: filepath.Join(runtimeRoot, "bin", "codex-hook-wrapper.sh"), Data: []byte("inert POSIX wrapper"), Mode: 0700},
			{Path: filepath.Join(runtimeRoot, "bin", "codex-hook-wrapper.cmd"), Data: []byte("inert cmd wrapper"), Mode: 0600},
		}})
	if err != nil {
		t.Fatal(err)
	}
	sender := f.before.Consumers[openCodeConsumer].Commands[0]
	receipt := filepath.Join(f.control, "gemini-receipt.json")
	mcpReceipt := filepath.Join(f.control, "clientsetup-TEST.json")
	for _, path := range []string{receipt, mcpReceipt} {
		orphanWrite(t, path, "inert receipt")
		if f.before.Files[path], err = Fingerprint(path); err != nil {
			t.Fatal(err)
		}
	}
	f.before.Consumers[geminiConsumer] = Consumer{RuntimeRoot: f.primary, Registration: receipt, Commands: []string{sender, "gemini-event", "--control-root", f.control, "--binding", strings.Repeat("ab", 16)}}
	mcpID = "agentnotify-mcp:codex:" + strings.Repeat("0", 64)
	f.before.Consumers[mcpID] = Consumer{RuntimeRoot: f.primary, Registration: filepath.Join(filepath.Dir(f.runtime), "config.toml"), Commands: []string{filepath.Join(f.primary, "bin", filepath.Base(sender))}}
	private := f.before.Consumers[openCodeConsumer]
	digest := strings.Repeat("a", 64)
	private.OpenCode = &OpenCodeRegistration{Origin: digest, Salt: digest, Namespace: digest, BundleSHA256: f.before.Files[private.Registration].SHA256, OriginBound: true}
	f.before.Consumers[openCodeConsumer] = private
	f.before.Schema, f.before.WriterFloor = transactionSchemaV4, OpenCodeWriterFloor
	f.saveLedger(t)
	if _, err := ReadInstalledSnapshot(f.control); err != nil {
		t.Fatalf("initial fixture unhealthy: %v", err)
	}
	return f, second, mcpID
}

func TestOrphanMissingProfilesRecoverOneByOne(t *testing.T) {
	f, second, mcpID := newMissingProfilesFixture(t)
	secondRoot := f.before.Consumers[second].RuntimeRoot
	for _, dir := range []string{filepath.Dir(f.runtime), filepath.Dir(secondRoot)} {
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	if got := MissingProfiles(f.before); !reflect.DeepEqual(got, sortedStrings(f.consumerID, second)) {
		t.Fatalf("missing profiles: %q", got)
	}
	_, err := ReadInstalledSnapshot(f.control)
	if d := SnapshotDiagnosticFor(err); d.Code != "managed_file_missing" || d.Action != MissingProfileAction {
		t.Fatalf("diagnostic: %+v", d)
	}
	// The primary-runtime MCP registration is never a recoverable profile: its
	// receipt still exists on disk.
	c := f.before.Consumers[mcpID]
	req := OrphanRecoveryRequest{InstallationID: f.before.ID, ExpectedGeneration: f.before.Generation, ConsumerID: mcpID, RuntimeRoot: c.RuntimeRoot, Consumer: c}
	if p, err := PreviewOrphanConsumer(f.control, req); err == nil || p.Admissible {
		t.Fatalf("live runtime admitted: %+v", p)
	}
	images := orphanControlImages(t, f.control)
	if p, err := PreviewOrphanConsumer(f.control, f.recoveryRequest()); err != nil || !p.Admissible || !reflect.DeepEqual(p.SelectedPaths, f.orphanPaths) {
		t.Fatalf("first preview: %+v %v", p, err)
	}
	assertOrphanImages(t, images)
	// Interrupted after publication, replay must accept the other deletion too.
	f.interrupt(t, "ledger")
	after, err := Recover(f.ctx, f.control)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := after.Consumers[second]; !ok || len(after.Files) != len(f.before.Files)-len(f.orphanPaths) {
		t.Fatal("first recovery touched the other profile's records")
	}
	// Tolerating the second profile forgets nothing: ordinary use stays refused.
	if _, err := ReadInstalledSnapshot(f.control); err == nil {
		t.Fatal("snapshot ignored a profile nobody recovered")
	}
	after, err = RecoverOrphanConsumer(f.ctx, f.control, OrphanRecoveryRequest{InstallationID: after.ID, ExpectedGeneration: after.Generation, ConsumerID: second, RuntimeRoot: secondRoot, Consumer: after.Consumers[second]})
	if err != nil {
		t.Fatal(err)
	}
	s, err := ReadInstalledSnapshot(f.control)
	if err != nil || s.Recovery || !s.Enabled {
		t.Fatalf("installation still broken: %+v %v", s, err)
	}
	want := cloneOrphanLedger(f.before)
	delete(want.Consumers, f.consumerID)
	delete(want.Consumers, second)
	for path := range f.before.Files {
		if pathWithinRoot(f.runtime, path) || pathWithinRoot(secondRoot, path) {
			delete(want.Files, path)
		}
	}
	want.Generation, want.PolicyGeneration = after.Generation, after.PolicyGeneration
	if !reflect.DeepEqual(want, after) || after.Generation != f.before.Generation+2 {
		t.Fatalf("retained ownership changed\nwant %+v\ngot %+v", want, after)
	}
}

func TestOrphanPartiallyDeletedProfileStillBlocks(t *testing.T) {
	for _, survivor := range []string{"registration", "runtime-root", "payload"} {
		t.Run(survivor, func(t *testing.T) {
			f, second, _ := newMissingProfilesFixture(t)
			c := f.before.Consumers[second]
			if err := os.RemoveAll(c.RuntimeRoot); err != nil {
				t.Fatal(err)
			}
			switch survivor {
			case "runtime-root":
				if err := os.Mkdir(c.RuntimeRoot, 0700); err != nil {
					t.Fatal(err)
				}
			case "payload":
				orphanWrite(t, filepath.Join(c.RuntimeRoot, "bin", "codex-hook-wrapper.sh"), "inert POSIX wrapper")
			}
			if survivor != "registration" {
				if err := os.Remove(c.Registration); err != nil {
					t.Fatal(err)
				}
			}
			f.abandon(t, true)
			images := orphanControlImages(t, f.control)
			if got := MissingProfiles(f.before); !reflect.DeepEqual(got, []string{f.consumerID}) {
				t.Fatalf("surviving profile listed as missing: %q", got)
			}
			if _, err := RecoverOrphanConsumer(f.ctx, f.control, f.recoveryRequest()); err == nil {
				t.Fatal("missing file of a surviving profile was tolerated")
			}
			assertOrphanImages(t, images)
		})
	}
}

// On Windows claude-hooks records a registration inside its own cache. A cleaned
// cache is restored by a reinstall: it is no profile and must keep blocking.
func TestOrphanCleanedClaudeCacheIsNotMissingProfile(t *testing.T) {
	f, _, _ := newMissingProfilesFixture(t)
	cache := filepath.Join(f.root, "plugins", "cache", "claude-notifications-go", "claude-notifications-go", "1.51.9")
	hooks := filepath.Join(cache, "hooks", "hooks.json")
	executable := filepath.Join(cache, "bin", "claude-notifications-windows-amd64.exe")
	for _, path := range []string{hooks, executable} {
		orphanWrite(t, path, "inert cache payload")
		identity, err := Fingerprint(path)
		if err != nil {
			t.Fatal(err)
		}
		f.before.Files[path] = identity
	}
	f.before.Consumers["claude-hooks"] = Consumer{RuntimeRoot: cache, Registration: hooks, Commands: []string{executable}}
	f.saveLedger(t)
	if err := os.RemoveAll(cache); err != nil {
		t.Fatal(err)
	}
	f.abandon(t, true)
	if got := MissingProfiles(f.before); !reflect.DeepEqual(got, []string{f.consumerID}) {
		t.Fatalf("cleaned Claude cache listed as a profile: %q", got)
	}
	images := orphanControlImages(t, f.control)
	_, err := RecoverOrphanConsumer(f.ctx, f.control, f.recoveryRequest())
	if err == nil || !strings.Contains(err.Error(), cache) {
		t.Fatalf("missing cache file did not block recovery: %v", err)
	}
	assertOrphanImages(t, images)
}

// Qoder records its executable and a random binding. The binding is no path and
// must not block recovery, while any other shape or a shared reference must.
func TestOrphanRetainedQoder(t *testing.T) {
	for _, damage := range []string{"", "binding", "extra-command", "executable-outside-runtime", "executable-unowned", "registration", "receipt-unowned", "receipt-edited", "shared-runtime", "shared-uap-root"} {
		t.Run("damage="+damage, func(t *testing.T) {
			f := newRetainedConsumersFixture(t)
			receipt := filepath.Join(f.control, "qoder-receipt.json")
			orphanWrite(t, receipt, "inert receipt")
			identity, err := Fingerprint(receipt)
			if err != nil {
				t.Fatal(err)
			}
			f.before.Files[receipt] = identity
			sender := f.before.Consumers[openCodeConsumer].Commands[0]
			c := Consumer{RuntimeRoot: f.primary, Registration: receipt, Commands: []string{sender, strings.Repeat("ab", 16)}}
			switch damage {
			case "binding":
				c.Commands[1] = f.runtime
			case "extra-command":
				c.Commands = append(c.Commands, f.runtime)
			case "executable-outside-runtime":
				c.Commands[0] = f.orphanPaths[0]
			case "executable-unowned":
				c.RuntimeRoot = filepath.Join(f.root, "other-runtime")
				c.Commands[0] = orphanRootSender(c.RuntimeRoot)
			case "registration":
				c.Registration = f.registration
			case "receipt-unowned":
				delete(f.before.Files, receipt)
			case "receipt-edited":
				orphanWrite(t, receipt, "edited receipt")
			case "shared-runtime":
				c.RuntimeRoot = f.runtime
			}
			f.before.Consumers[qoderConsumer] = c
			f.saveLedger(t)
			f.abandon(t, true)
			if damage == "shared-uap-root" {
				// Pure selection: a profile runtime inside Qoder's UAP state.
				l, req := cloneOrphanLedger(f.before), f.recoveryRequest()
				moved := filepath.Join(filepath.Dir(f.control), "uap", "qoder", "profile", codexcommand.InstallDirName)
				hooks := filepath.Join(filepath.Dir(moved), "hooks.json")
				delete(l.Consumers, req.ConsumerID)
				req.ConsumerID, req.RuntimeRoot = "codex:"+hooks, moved
				req.Consumer = Consumer{RuntimeRoot: moved, Registration: hooks, Commands: codexcommand.Commands(moved)}
				l.Consumers[req.ConsumerID] = req.Consumer
				l.Files[filepath.Join(moved, "bin", "codex-hook-wrapper.sh")] = identity
				if _, _, err := orphanSelection(f.control, l, req); err == nil || !strings.Contains(err.Error(), "retained reference overlaps") {
					t.Fatalf("Qoder UAP state overlap admitted: %v", err)
				}
				delete(l.Consumers, qoderConsumer)
				if _, _, err := orphanSelection(f.control, l, req); err != nil {
					t.Fatalf("selection refused for another reason: %v", err)
				}
				return
			}
			images := orphanControlImages(t, f.control)
			req := f.recoveryRequest()
			p, err := PreviewOrphanConsumer(f.control, req)
			assertOrphanImages(t, images)
			if damage != "" {
				if err == nil || p.Admissible {
					t.Fatalf("unsafe preview admitted: %+v", p)
				}
				if _, err := RecoverOrphanConsumer(f.ctx, f.control, req); err == nil {
					t.Fatal("unsafe recovery admitted")
				}
				assertOrphanImages(t, images)
				return
			}
			if err != nil || !p.Admissible || !reflect.DeepEqual(p.SelectedPaths, f.orphanPaths) {
				t.Fatalf("retained Qoder blocked recovery: %+v %v", p, err)
			}
			after, err := RecoverOrphanConsumer(f.ctx, f.control, req)
			if err != nil {
				t.Fatal(err)
			}
			assertOrphanDelta(t, f, after, false)
			if !reflect.DeepEqual(after.Consumers[qoderConsumer], c) || after.Files[receipt] != identity {
				t.Fatal("Qoder ownership changed")
			}
		})
	}
}

func sortedStrings(a, b string) []string {
	if a > b {
		a, b = b, a
	}
	return []string{a, b}
}
