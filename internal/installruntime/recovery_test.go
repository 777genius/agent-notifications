package installruntime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func recoveryTransaction() transaction {
	return transaction{
		Schema: transactionSchemaV2,
		Before: Ledger{Schema: ledgerSchemaV2, ID: "runtime", Generation: 1, PolicyGeneration: 1, Consumers: map[string]Consumer{}, Files: map[string]Identity{}},
		After:  Ledger{Schema: ledgerSchemaV2, ID: "runtime", Generation: 2, PolicyGeneration: 2, Consumers: map[string]Consumer{}, Files: map[string]Identity{}},
	}
}

func TestLargeAssetTransactionStaysWithinReadCap(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "transaction.json")
	// A single payload may exceed the journal document cap: it lives in a blob.
	payload := bytes.Repeat([]byte("a"), maxStateDocument+1)
	tx := recoveryTransaction()
	tx.Files = []File{{Path: filepath.Join(t.TempDir(), "asset"), Data: payload, Mode: 0600}}
	if err := writeTransaction(marker, tx); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(marker)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > maxStateDocument {
		t.Fatalf("journal %d exceeds read cap %d", info.Size(), maxStateDocument)
	}
	got, err := readTransactionFile(marker)
	if err != nil || len(got.Files) != 1 || !bytes.Equal(got.Files[0].Data, payload) {
		t.Fatalf("round-trip: %v %d", err, len(got.Files))
	}
}

func TestOversizedTransactionPayloadRejectedBeforeDurableWrite(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "transaction.json")
	payload := bytes.Repeat([]byte("b"), maxManagedFile+1)
	tx := recoveryTransaction()
	tx.Files = []File{{Path: filepath.Join(t.TempDir(), "asset"), Data: payload, Mode: 0600}}
	if err := writeTransaction(marker, tx); err == nil {
		t.Fatal("oversized payload persisted")
	}
	if _, err := os.Lstat(marker); !os.IsNotExist(err) {
		t.Fatal("durable marker written for oversized payload")
	}
	if entries, err := os.ReadDir(transactionBlobDir(marker)); err == nil && len(entries) != 0 {
		t.Fatal("blob directory retained oversized payload")
	}
}

func TestDiscardTransactionBlobsRefusesDirectorySymlink(t *testing.T) {
	foreign := t.TempDir()
	sentinel := filepath.Join(foreign, "keep")
	if err := os.WriteFile(sentinel, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	control := t.TempDir()
	marker := filepath.Join(control, "transaction.json")
	if err := os.WriteFile(marker, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(foreign, transactionBlobDir(marker)); err != nil {
		t.Fatal(err)
	}
	if err := discardTransactionBlobs(marker); err == nil {
		t.Fatal("followed blob directory symlink")
	}
	if data, err := os.ReadFile(sentinel); err != nil || string(data) != "keep" {
		t.Fatalf("deleted foreign sentinel: %s %v", data, err)
	}
}

func TestReversePublishedMutatedNativeRefused(t *testing.T) {
	skipUnsupportedNative(t)
	before := nativeBundle(t)
	hashA, err := treeFingerprint(before)
	if err != nil || hashA == "" {
		t.Fatal(err)
	}
	after := nativeBundle(t)
	hashB, err := treeFingerprint(after)
	if err != nil || hashB == "" {
		t.Fatal(err)
	}
	tx := recoveryTransaction()
	tx.Native = &NativeChange{
		Before: NativeRecord{Path: before, SHA256: hashA},
		After:  NativeRecord{Path: after, SHA256: hashB},
	}
	tx.Before.Native = &NativeRecord{Path: before, SHA256: hashA}
	tx.After.Native = &NativeRecord{Path: after, SHA256: hashB}
	if err := os.WriteFile(filepath.Join(after, "Contents", "MacOS", "terminal-notifier-modern"), []byte("mutated"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := reverseTransaction(tx.After, tx); err == nil {
		t.Fatal("mutated published native rolled back")
	}
}

func TestReverseUnpublishedNativeKeepsPredecessor(t *testing.T) {
	skipUnsupportedNative(t)
	before := nativeBundle(t)
	hashA, err := treeFingerprint(before)
	if err != nil || hashA == "" {
		t.Fatal(err)
	}
	afterPath := filepath.Join(t.TempDir(), "ClaudeNotifier.app")
	hashB := strings.Repeat("a", 64)
	tx := recoveryTransaction()
	tx.Native = &NativeChange{
		Before: NativeRecord{Path: before, SHA256: hashA},
		After:  NativeRecord{Path: afterPath, SHA256: hashB},
	}
	tx.Before.Native = &NativeRecord{Path: before, SHA256: hashA, DecoderFloor: 1}
	tx.After.Native = &NativeRecord{Path: afterPath, SHA256: hashB, DecoderFloor: 2}
	tx.Before.DecoderFloor, tx.After.DecoderFloor = 1, 2
	tx.Native.Before.DecoderFloor, tx.Native.After.DecoderFloor = 1, 2
	reverse, err := reverseTransaction(tx.After, tx)
	if err != nil {
		t.Fatal(err)
	}
	if reverse.After.Native == nil || reverse.After.Native.Path != before || reverse.After.Native.SHA256 != hashA {
		t.Fatalf("predecessor lost: %+v", reverse.After.Native)
	}
	if reverse.After.DecoderFloor != 1 || reverse.After.Native.DecoderFloor != 1 {
		t.Fatalf("rollback promoted an unpublished native decoder floor: ledger=%d native=%d",
			reverse.After.DecoderFloor, reverse.After.Native.DecoderFloor)
	}
	if reverse.Native == nil || reverse.Native.After.Path != before || reverse.Native.After.SHA256 != hashA {
		t.Fatalf("predecessor NativeChange not persisted: %+v", reverse.Native)
	}
}

func TestReversePublishedNativePersistsChange(t *testing.T) {
	skipUnsupportedNative(t)
	before := nativeBundle(t)
	hashA, err := treeFingerprint(before)
	if err != nil || hashA == "" {
		t.Fatal(err)
	}
	idA, err := nativeDirectoryID(before)
	if err != nil || idA == "" {
		t.Fatal(err)
	}
	after := nativeBundle(t)
	hashB, err := treeFingerprint(after)
	if err != nil || hashB == "" {
		t.Fatal(err)
	}
	idB, err := nativeDirectoryID(after)
	if err != nil || idB == "" {
		t.Fatal(err)
	}
	tx := recoveryTransaction()
	tx.Native = &NativeChange{
		Before: NativeRecord{Path: before, SHA256: hashA, DirectoryID: idA},
		After:  NativeRecord{Path: after, SHA256: hashB, DirectoryID: idB},
	}
	tx.Before.Native = &NativeRecord{Path: before, SHA256: hashA, DirectoryID: idA}
	tx.After.Native = &NativeRecord{Path: after, SHA256: hashB, DirectoryID: idB}
	reverse, err := reverseTransaction(tx.After, tx)
	if err != nil {
		t.Fatal(err)
	}
	if reverse.After.Native == nil || reverse.After.Native.Path != after || reverse.After.Native.SHA256 != hashB {
		t.Fatalf("published native lost: %+v", reverse.After.Native)
	}
	if reverse.Native == nil || reverse.Native.After.Path != after || reverse.Native.After.DirectoryID != idB || reverse.Native.Staged != after {
		t.Fatalf("published NativeChange not persisted: %+v", reverse.Native)
	}
}

func TestDiscardTransactionBlobsPreservesUnrecognizedFiles(t *testing.T) {
	control := t.TempDir()
	marker := filepath.Join(control, "transaction.json")
	dir := transactionBlobDir(marker)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	notes := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(notes, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	payload := bytes.Repeat([]byte("a"), maxInlineTransactionBytes+1)
	sum := sha256.Sum256(payload)
	name := hex.EncodeToString(sum[:])
	if err := os.WriteFile(filepath.Join(dir, name), payload, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := discardTransactionBlobs(marker); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(notes); err != nil || string(data) != "keep" {
		t.Fatalf("deleted unowned notes: %s %v", data, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
		t.Fatal("owned blob retained")
	}
}

func TestDiscardTransactionBlobsRefusesChangedBlob(t *testing.T) {
	control := t.TempDir()
	marker := filepath.Join(control, "transaction.json")
	dir := transactionBlobDir(marker)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	name := strings.Repeat("a", 64)
	changed := filepath.Join(dir, name)
	if err := os.WriteFile(changed, []byte("not-the-digest"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := discardTransactionBlobs(marker); err == nil {
		t.Fatal("changed blob deleted")
	}
	if data, err := os.ReadFile(changed); err != nil || string(data) != "not-the-digest" {
		t.Fatalf("changed blob mutated: %s %v", data, err)
	}
}

func TestReversePublishedReplacedNativeIdentityRefused(t *testing.T) {
	skipUnsupportedNative(t)
	before := nativeBundle(t)
	hashA, err := treeFingerprint(before)
	if err != nil || hashA == "" {
		t.Fatal(err)
	}
	idA, err := nativeDirectoryID(before)
	if err != nil || idA == "" {
		t.Fatal(err)
	}
	after := nativeBundle(t)
	hashB, err := treeFingerprint(after)
	if err != nil || hashB == "" {
		t.Fatal(err)
	}
	idB, err := nativeDirectoryID(after)
	if err != nil || idB == "" {
		t.Fatal(err)
	}
	replaceNativeTree(t, after)
	tx := recoveryTransaction()
	tx.Native = &NativeChange{
		Before: NativeRecord{Path: before, SHA256: hashA, DirectoryID: idA},
		After:  NativeRecord{Path: after, SHA256: hashB, DirectoryID: idB},
	}
	tx.Before.Native = &NativeRecord{Path: before, SHA256: hashA, DirectoryID: idA}
	tx.After.Native = &NativeRecord{Path: after, SHA256: hashB, DirectoryID: idB}
	if _, err := reverseTransaction(tx.After, tx); err == nil {
		t.Fatal("replaced published native identity rolled back")
	}
}

func TestReverseUnpublishedReplacedPredecessorRefused(t *testing.T) {
	skipUnsupportedNative(t)
	before := nativeBundle(t)
	hashA, err := treeFingerprint(before)
	if err != nil || hashA == "" {
		t.Fatal(err)
	}
	idA, err := nativeDirectoryID(before)
	if err != nil || idA == "" {
		t.Fatal(err)
	}
	replaceNativeTree(t, before)
	afterPath := filepath.Join(t.TempDir(), "ClaudeNotifier.app")
	tx := recoveryTransaction()
	tx.Native = &NativeChange{
		Before: NativeRecord{Path: before, SHA256: hashA, DirectoryID: idA},
		After:  NativeRecord{Path: afterPath, SHA256: strings.Repeat("a", 64)},
	}
	tx.Before.Native = &NativeRecord{Path: before, SHA256: hashA, DirectoryID: idA}
	tx.After.Native = &NativeRecord{Path: afterPath, SHA256: strings.Repeat("a", 64)}
	if _, err := reverseTransaction(tx.After, tx); err == nil {
		t.Fatal("replaced predecessor identity rolled back")
	}
}

func replaceNativeTree(t *testing.T, path string) {
	t.Helper()
	replica := filepath.Join(t.TempDir(), filepath.Base(path))
	if err := copyTree(path, replica); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replica, path); err != nil {
		t.Fatal(err)
	}
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer func() { _ = in.Close() }()
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0755)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		closeErr := out.Close()
		if err != nil {
			return err
		}
		return closeErr
	})
}

// Public first-journal crash must refuse malformed write sets without durable effects.
// Only public Commit/Recover and the existing first-journal Fault seam are used.
func TestSchema4PublicRecoveryIntegrity(t *testing.T) {
	for _, kind := range []string{
		"valid", "valid-policy-only", "valid-empty-changes", "legacy-v1", "legacy-v2", "legacy-v3",
		"unsupported-schema-before-blob", "schema5-v4-carrier-before-blob", "unsupported-floor-before-blob",
		"duplicate-changes-before-blob", "casefold-changes-before-blob",
		"unknown-changes-before-blob", "extra-carrier-before-blob",
		"missing-changes-before-blob", "null-changes-before-blob", "null-files-before-blob", "object-changes-before-blob",
		"casefold-files-before-blob", "duplicate-envelope-before-blob",
	} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			root, run := filepath.Join(base, "TEST-control"), filepath.Join(base, "TEST-runtime")
			if err := os.Mkdir(run, 0700); err != nil {
				t.Fatal(err)
			}
			initial := Request{ControlRoot: root, RuntimeRoot: run,
				Owner: "existing-installer", ConsumerID: "TEST-sibling", Consumer: Consumer{Registration: "TEST-sibling"}}
			ledger, err := Commit(ctx, initial)
			if err != nil {
				t.Fatal(err)
			}
			if kind == "valid-empty-changes" {
				ledger, err = Commit(ctx, Request{ControlRoot: root, RuntimeRoot: run,
					Owner: ledger.Owner, ConsumerID: "TEST-sibling", RefreshOnly: true, ExpectedGeneration: &ledger.Generation,
					PolicyFields: map[string]json.RawMessage{"route": json.RawMessage(`{"copilotVSCodeNotifications":{"desktop":false}}`)}})
				if err != nil {
					t.Fatal(err)
				}
			}
			payload := bytes.Repeat([]byte("TEST"), 300000)
			path := filepath.Join(run, "TEST-payload")
			files := []File{{Path: path, Data: payload, Mode: 0600}}
			if kind == "valid-policy-only" || kind == "valid-empty-changes" {
				files = nil
			}
			policyFields := map[string]json.RawMessage{"route": json.RawMessage(`{"copilotVSCodeNotifications":{"desktop":false}}`)}
			if strings.HasPrefix(kind, "legacy-") || kind == "valid-empty-changes" {
				policyFields = nil
			}
			crash := errors.New("TEST first journal crash")
			_, err = Commit(ctx, Request{ControlRoot: root, RuntimeRoot: run,
				Owner: ledger.Owner, ConsumerID: "TEST-sibling", RefreshOnly: true, ExpectedGeneration: &ledger.Generation,
				Files:        files,
				PolicyFields: policyFields,
				Fault: func(phase string) error {
					if phase == "transaction" {
						return crash
					}
					return nil
				}})
			if !errors.Is(err, crash) {
				t.Fatalf("first journal crash: %v", err)
			}
			marker := filepath.Join(root, "transaction.json")
			raw, err := os.ReadFile(marker)
			if err != nil {
				t.Fatal(err)
			}
			var envelope struct {
				SHA256      string
				Transaction json.RawMessage
			}
			if err := json.Unmarshal(raw, &envelope); err != nil {
				t.Fatal(err)
			}
			var tx map[string]json.RawMessage
			if err := json.Unmarshal(envelope.Transaction, &tx); err != nil {
				t.Fatal(err)
			}
			legacy := strings.HasPrefix(kind, "legacy-")
			if !legacy && string(tx["Schema"]) != "4" {
				t.Fatalf("expected schema4 journal: %s", tx["Schema"])
			}
			malformed := kind != "valid" && kind != "valid-policy-only" && kind != "valid-empty-changes" && !legacy
			if malformed || legacy {
				var changes struct{ Changes json.RawMessage }
				if !legacy {
					if err := json.Unmarshal(tx["Files"], &changes); err != nil {
						t.Fatal(err)
					}
				}
				switch kind {
				case "legacy-v1", "legacy-v2", "legacy-v3":
					tx["Schema"] = json.RawMessage(strings.TrimPrefix(kind, "legacy-v"))
				case "unsupported-schema-before-blob":
					tx["Schema"] = json.RawMessage("7")
				case "schema5-v4-carrier-before-blob":
					// Schema5 supports orphan metadata decisions only.
					tx["Schema"] = json.RawMessage("5")
				case "unsupported-floor-before-blob":
					var after map[string]json.RawMessage
					if err := json.Unmarshal(tx["After"], &after); err != nil {
						t.Fatal(err)
					}
					after["WriterFloor"] = json.RawMessage(fmt.Sprintf("%d", SupportedWriterFloor+1))
					tx["After"], err = json.Marshal(after)
					if err != nil {
						t.Fatal(err)
					}
				case "duplicate-changes-before-blob":
					tx["Files"] = json.RawMessage(`{"Changes":` + string(changes.Changes) + `,"Changes":[]}`)
				case "casefold-changes-before-blob":
					tx["Files"] = json.RawMessage(`{"Changes":` + string(changes.Changes) + `,"changes":[]}`)
				case "unknown-changes-before-blob":
					tx["Files"] = json.RawMessage(`{"PendingChanges":` + string(changes.Changes) + `}`)
				case "extra-carrier-before-blob":
					tx["Files"] = json.RawMessage(`{"Changes":` + string(changes.Changes) + `,"PendingChanges":[]}`)
				case "missing-changes-before-blob":
					tx["Files"] = json.RawMessage(`{}`)
				case "null-changes-before-blob":
					tx["Files"] = json.RawMessage(`{"Changes":null}`)
				case "null-files-before-blob":
					tx["Files"] = json.RawMessage(`null`)
				case "object-changes-before-blob":
					tx["Files"] = json.RawMessage(`{"Changes":{}}`)
				case "casefold-files-before-blob":
					tx["files"] = json.RawMessage(`{"Changes":[]}`)
				}
				compact, err := json.Marshal(tx)
				if err != nil {
					t.Fatal(err)
				}
				sum := sha256.Sum256(compact)
				envelope.SHA256, envelope.Transaction = hex.EncodeToString(sum[:]), compact
				raw, err = json.Marshal(envelope)
				if err != nil {
					t.Fatal(err)
				}
				if kind == "duplicate-envelope-before-blob" {
					raw = []byte(`{"SHA256":"` + envelope.SHA256 + `","Transaction":` + string(compact) + `,"Transaction":` + string(compact) + `}`)
				}
				if err := os.WriteFile(marker, raw, 0600); err != nil {
					t.Fatal(err)
				}
				if malformed {
					blobs := filepath.Join(root, "transaction.blobs")
					if err := os.Rename(blobs, blobs+"-held"); err != nil {
						t.Fatal(err)
					}
				}
			}
			if kind == "valid-empty-changes" && string(tx["Files"]) != `{"Changes":[]}` {
				var empty struct{ Changes json.RawMessage }
				if json.Unmarshal(tx["Files"], &empty) != nil || string(empty.Changes) != "[]" {
					t.Fatalf("public empty journal did not encode an array: %s", tx["Files"])
				}
			}
			before := recoveryFilesystemSnapshot(t, base)
			after, err := Recover(ctx, root)
			if !malformed {
				if err != nil {
					t.Fatal(err)
				}
				if kind != "valid-policy-only" && kind != "valid-empty-changes" {
					got, err := os.ReadFile(path)
					if err != nil || !bytes.Equal(got, payload) {
						t.Fatalf("valid recovery lost payload: %v", err)
					}
				}
				if !legacy && (after.WriterFloor != 3 || after.Schema != 3) {
					t.Fatalf("valid recovery lost barrier: floor=%d schema=%d", after.WriterFloor, after.Schema)
				}
				if _, err := ReadInstalledSnapshot(root); err != nil {
					t.Fatal(err)
				}
				return
			}
			unchanged := reflect.DeepEqual(before, recoveryFilesystemSnapshot(t, base))
			if err == nil || !unchanged {
				_, payloadErr := os.Stat(path)
				_, markerErr := os.Stat(marker)
				_, readinessErr := ReadInstalledSnapshot(root)
				t.Fatalf("malformed schema4 recovery: err=%v unchanged=%v floor=%d generation=%d->%d payload=%v journal=%v readiness=%v",
					err, unchanged, after.WriterFloor, ledger.Generation, after.Generation, payloadErr, markerErr, readinessErr)
			}
			if strings.Contains(err.Error(), "no such file") {
				t.Fatalf("malformed journal reached unavailable blobs: %v", err)
			}
			if kind == "unsupported-schema-before-blob" && !strings.Contains(err.Error(), "unsupported transaction schema") {
				t.Fatalf("unknown schema reached unavailable blobs: %v", err)
			}
			if kind == "schema5-v4-carrier-before-blob" && !strings.Contains(err.Error(), "schema5 requires an orphan metadata decision") {
				t.Fatalf("schema5 accepted an ordinary publication carrier: %v", err)
			}
			if kind == "unsupported-floor-before-blob" && !strings.Contains(err.Error(), "unsupported transaction writer floor") {
				t.Fatalf("unknown floor reached unavailable blobs: %v", err)
			}
		})
	}
}

func recoveryFilesystemSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		out[rel] = info.Mode().String()
		if !entry.IsDir() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out[rel] += fmt.Sprintf(":%x", sha256.Sum256(data))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
