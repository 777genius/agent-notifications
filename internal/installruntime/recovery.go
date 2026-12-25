package installruntime

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/777genius/agent-notifications/internal/strictjson"
	"github.com/777genius/agent-notifications/internal/windowscallback"
)

// A checksum detects valid-JSON corruption of the recovery record. It is not
// authentication against the user who owns the private control directory.
type transactionEnvelope struct {
	SHA256      string
	Transaction json.RawMessage
}

func writeTransaction(path string, tx transaction) error {
	files := make([]File, len(tx.Files))
	copy(files, tx.Files)
	tx.Files = files
	blobDir := transactionBlobDir(path)
	for i, file := range tx.Files {
		data, ref, err := persistTransactionBytes(blobDir, file.Data)
		if err != nil {
			return err
		}
		tx.Files[i].Data = data
		tx.Files[i].DataSHA256 = ref
		before, beforeRef, err := persistTransactionBytes(blobDir, file.BeforeData)
		if err != nil {
			return err
		}
		tx.Files[i].BeforeData = before
		tx.Files[i].BeforeDataSHA256 = beforeRef
	}
	data, err := marshalTransaction(tx)
	if err != nil {
		return err
	}
	if len(data) > maxStateDocument {
		return fmt.Errorf("transaction journal exceeds size limit")
	}
	digest := sha256.Sum256(data)
	envelope, err := json.MarshalIndent(transactionEnvelope{hex.EncodeToString(digest[:]), data}, "", "  ")
	if err != nil {
		return err
	}
	envelope = append(envelope, '\n')
	if len(envelope) > maxStateDocument {
		return fmt.Errorf("transaction journal exceeds size limit")
	}
	return durable(path, envelope, 0600)
}

const maxInlineTransactionBytes = 1 << 20

func transactionBlobDir(marker string) string {
	return filepath.Join(filepath.Dir(marker), "transaction.blobs")
}

func persistTransactionBytes(dir string, data []byte) ([]byte, string, error) {
	if len(data) == 0 {
		return nil, "", nil
	}
	if len(data) > maxManagedFile {
		return nil, "", fmt.Errorf("managed input exceeds size limit")
	}
	if len(data) <= maxInlineTransactionBytes {
		return data, "", nil
	}
	sum := sha256.Sum256(data)
	name := hex.EncodeToString(sum[:])
	if err := durable(filepath.Join(dir, name), data, 0600); err != nil {
		return nil, "", err
	}
	return nil, name, nil
}

func attachTransactionBlobs(tx *transaction, dir string) error {
	for i, file := range tx.Files {
		data, err := readTransactionBlob(dir, file.DataSHA256)
		if err != nil {
			return err
		}
		if data != nil {
			tx.Files[i].Data = data
		}
		before, err := readTransactionBlob(dir, file.BeforeDataSHA256)
		if err != nil {
			return err
		}
		if before != nil {
			tx.Files[i].BeforeData = before
		}
	}
	return nil
}

func readTransactionBlob(dir, name string) ([]byte, error) {
	if name == "" {
		return nil, nil
	}
	if !ownedTransactionBlobName(name) {
		return nil, fmt.Errorf("invalid transaction blob name")
	}
	data, err := readRegularFile(filepath.Join(dir, name))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != name {
		return nil, fmt.Errorf("transaction blob checksum mismatch")
	}
	return data, nil
}

func ownedTransactionBlobName(name string) bool {
	if len(name) != 64 {
		return false
	}
	for _, c := range name {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func discardTransactionBlobs(marker string) error {
	return removePhysicalDirectory(transactionBlobDir(marker))
}

func readTransactionFile(path string) (transaction, error) {
	data, err := readRegularFile(path)
	if err != nil {
		return transaction{}, err
	}
	return decodeTransactionBlobs(data, transactionBlobDir(path))
}

func decodeTransaction(data []byte) (transaction, error) {
	return decodeTransactionBlobs(data, "")
}

func decodeTransactionBlobs(data []byte, blobDir string) (transaction, error) {
	var tx transaction
	// A valid checksum can still bind ambiguous JSON. Validate the entire
	// envelope, including its transaction, before interpreting either or reading blobs.
	if strictjson.Validate(data, strictjson.Budget{Bytes: maxStateDocument, Depth: 32, Entries: 100000}) != nil {
		return tx, fmt.Errorf("invalid transaction journal JSON")
	}
	var envelope transactionEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return tx, err
	}
	// MarshalIndent reformats embedded RawMessage; checksum canonical compact JSON.
	var compact bytes.Buffer
	if err := json.Compact(&compact, envelope.Transaction); err != nil {
		return tx, err
	}
	digest := sha256.Sum256(compact.Bytes())
	if envelope.SHA256 != hex.EncodeToString(digest[:]) {
		return tx, fmt.Errorf("transaction checksum mismatch")
	}
	var header struct{ Schema int }
	if json.Unmarshal(envelope.Transaction, &header) != nil || !acceptedTransactionSchema(header.Schema) {
		return tx, fmt.Errorf("unsupported transaction schema")
	}
	if header.Schema == transactionSchemaV5 {
		if err := validateOrphanEnvelope(data); err != nil {
			return tx, err
		}
	}
	if err := unmarshalTransaction(envelope.Transaction, header.Schema, &tx); err != nil {
		return tx, err
	}
	if tx.Before.WriterFloor > SupportedWriterFloor || tx.After.WriterFloor > SupportedWriterFloor {
		return tx, fmt.Errorf("unsupported transaction writer floor")
	}
	if tx.Schema == transactionSchemaV5 {
		if err := validateOrphanTransaction(tx); err != nil {
			return tx, err
		}
	} else if tx.OrphanRecovery != nil {
		return tx, fmt.Errorf("orphan decision requires schema5")
	}
	if blobDir != "" {
		if err := attachTransactionBlobs(&tx, blobDir); err != nil {
			return tx, err
		}
	} else {
		for _, f := range tx.Files {
			if f.DataSHA256 != "" || f.BeforeDataSHA256 != "" {
				return tx, fmt.Errorf("transaction payload stored out of band")
			}
		}
	}
	if !acceptedTransactionSchema(tx.Schema) || !acceptedLedgerSchema(tx.Before.Schema) || !acceptedLedgerSchema(tx.After.Schema) ||
		tx.After.Generation <= tx.Before.Generation || tx.After.PolicyGeneration <= tx.Before.PolicyGeneration || tx.After.ID == "" || tx.After.Consumers == nil || tx.After.Files == nil || tx.Before.Consumers == nil || tx.Before.Files == nil {
		return tx, fmt.Errorf("invalid transaction schema")
	}
	if validateWindowsRetained(tx.Before) != nil || validateWindowsRetained(tx.After) != nil {
		return tx, fmt.Errorf("invalid Windows retained journal")
	}
	if e := validateWindowsPayload(tx.Windows); e != nil {
		return tx, e
	}
	if tx.Schema == WindowsGenerationTransactionSchema {
		if err := validateWindowsTransaction(tx); err != nil {
			return tx, err
		}
	} else if tx.Windows != nil {
		return tx, fmt.Errorf("windows participant requires schema6")
	}
	seen := map[string]bool{}
	for _, f := range tx.Files {
		if !filepath.IsAbs(f.Path) || seen[f.Path] {
			return tx, fmt.Errorf("invalid transaction path")
		}
		seen[f.Path] = true
		if f.Before.Exists && f.Before.Link == "" && identity(f.BeforeData, f.Before.Mode) != f.Before {
			return tx, fmt.Errorf("invalid per-file recovery identity")
		}
	}
	return tx, nil
}

type runtimePolicy struct {
	Generation uint64
	Enabled    bool
}

func checkPolicyGeneration(root string, l Ledger) error {
	data, err := readRegularFile(filepath.Join(root, "policy-generation.json"))
	if os.IsNotExist(err) {
		if l.Generation != 0 {
			return fmt.Errorf("missing policy generation")
		}
		return nil
	}
	if err != nil {
		return err
	}
	var policy runtimePolicy
	if json.Unmarshal(data, &policy) != nil || policy.Enabled != l.Enabled || policy.Generation != l.PolicyGeneration {
		return fmt.Errorf("policy/ledger mismatch without transaction; refusing ambiguous repair")
	}
	return nil
}

// reverseTransaction builds a new durable decision from checked individual
// snapshots. It never restores an entire directory and never downgrades an
// already promoted callback reader. A foreign edit makes rollback refuse.
func reverseTransaction(current Ledger, tx transaction) (transaction, error) {
	if tx.Windows != nil {
		if err := validateWindowsTransaction(tx); err != nil {
			return transaction{}, err
		}
	}
	if tx.OrphanRecovery != nil {
		return reverseOrphanTransaction(current, tx)
	}
	if tx.OpenCodeInit != nil || tx.OpenCodePurge != nil {
		return transaction{}, fmt.Errorf("private registration/removal requires forward recovery")
	}
	// Prove the original journal's common volume mapping before capturing a
	// new reverse decision. Never normalize a contradictory source journal.
	if err := preflightTransactionAnchors(tx); err != nil {
		return transaction{}, err
	}
	if tx.Native != nil && len(tx.Native.Parents) != 0 {
		anchors, err := pathAnchors(tx.Native.After.Path, false)
		if err != nil {
			return transaction{}, err
		}
		if err := checkPersistedAnchors(tx.Native.Parents, anchors); err != nil {
			return transaction{}, err
		}
	}
	fileParents := make([][]PathAnchor, len(tx.Files))
	for i, f := range tx.Files {
		anchors, err := pathAnchors(f.Path, false)
		if err != nil {
			return transaction{}, err
		}
		if err := checkPersistedAnchors(f.Parents, anchors); err != nil {
			return transaction{}, err
		}
		// Native.Parents is freshly captured below. File chains in the new
		// decision must use the same observation epoch, while tx stays intact.
		fileParents[i] = anchors
	}
	if tx.Native != nil && tx.Native.Retire {
		return transaction{}, fmt.Errorf("retirement deletion must finish forward recovery before rollback")
	}
	after := tx.Before
	after.Enabled = false
	if after.WriterFloor < tx.After.WriterFloor {
		after.WriterFloor = tx.After.WriterFloor
	}
	if after.WriterFloor < tx.Before.WriterFloor {
		after.WriterFloor = tx.Before.WriterFloor
	}
	if after.Schema < tx.After.Schema {
		after.Schema = tx.After.Schema
	}
	if after.Schema < 4 && (after.PendingMutation != nil || tx.After.PendingMutation != nil || after.WriterFloor >= ReservationWriterFloor) {
		after.Schema = ledgerSchemaV3
		if after.WriterFloor < ReservationWriterFloor {
			after.WriterFloor = ReservationWriterFloor
		}
	}
	after.Generation = tx.After.Generation + 1
	after.PolicyGeneration = tx.After.PolicyGeneration + 1
	if after.ID == "" {
		after.ID = tx.After.ID
		after.Owner = tx.After.Owner
		after.RuntimeRoot = tx.After.RuntimeRoot
	}
	if tx.Native != nil {
		digest, err := treeFingerprint(tx.Native.After.Path)
		if err != nil {
			return transaction{}, err
		}
		if digest == tx.Native.After.SHA256 && tx.Native.After.SHA256 != "" && !tx.Native.Purge {
			if err := checkNativeDirectoryID(tx.Native.After.Path, tx.Native.After.DirectoryID); err != nil {
				return transaction{}, err
			}
			after.Native = tx.After.Native
			after.DecoderFloor = tx.After.DecoderFloor
		} else if digest != "" {
			return transaction{}, fmt.Errorf("cannot rollback an ambiguous or purged native callback")
		} else {
			beforeDigest := ""
			if tx.Native.Before.Path != "" {
				beforeDigest, err = treeFingerprint(tx.Native.Before.Path)
				if err != nil {
					return transaction{}, err
				}
			}
			if beforeDigest != tx.Native.Before.SHA256 {
				return transaction{}, fmt.Errorf("cannot rollback an ambiguous or purged native callback")
			}
			if tx.Native.Before.Path != "" {
				if err := checkNativeDirectoryID(tx.Native.Before.Path, tx.Native.Before.DirectoryID); err != nil {
					return transaction{}, err
				}
			}
		}
	}
	// Retain every charged Windows generation, including a private generation
	// from an interrupted setup. Absence/process exit never releases capacity.
	after.WindowsRetained = append([]windowscallback.Binding(nil), tx.After.WindowsRetained...)
	// Rollback retains the predecessor's native decoder floor when the new
	// native tree was never published. Only the confirmed replacement above
	// may promote DecoderFloor together with its matching Native record.
	reverseSchema := transactionSchemaFor(after, Request{})
	if tx.Windows != nil {
		reverseSchema = WindowsGenerationTransactionSchema
	}
	reverse := transaction{Schema: reverseSchema, Before: current, After: after, ConfigPaths: tx.ConfigPaths, Rollback: true}
	if tx.Windows != nil {
		if windowsCommitDecided(tx.Windows) {
			return transaction{}, ErrPolicyRecovery
		}
		w := *tx.Windows
		w.Phase = "rollback_decided"
		reverse.Windows = &w
	}
	if tx.Native != nil && after.Native != nil {
		parents, err := pathAnchors(after.Native.Path, false)
		if err != nil {
			return transaction{}, err
		}
		// Persist the selected callback identity so retry validates DirectoryID
		// and cannot reverse a reverse into the unpublished predecessor.
		reverse.Native = &NativeChange{
			Parents:  parents,
			Staged:   after.Native.Path,
			StagedID: after.Native.DirectoryID,
			Before:   *after.Native,
			After:    *after.Native,
		}
	}
	for i, f := range tx.Files {
		if err := checkReplacementRollback(f); err != nil {
			return transaction{}, err
		}
		actual, err := Fingerprint(f.Path)
		if err != nil {
			return transaction{}, err
		}
		if actual != f.Before && actual != desired(f) {
			return transaction{}, fmt.Errorf("rollback conflict; preserving foreign edit: %s", f.Path)
		}
		undo := File{Parents: fileParents[i], Path: f.Path, Before: actual, Data: f.BeforeData, Mode: f.Before.Mode, Link: f.Before.Link, Remove: !f.Before.Exists}
		if actual.Exists && actual.Link == "" {
			undo.WindowsReplacementID, err = windowsReplacementIdentity(f.Path)
			if err != nil {
				return transaction{}, err
			}
			undo.BeforeData, err = readRegularFile(f.Path)
			if err != nil {
				return transaction{}, err
			}
		}
		// A rollback to a pre-managed installation retains the compatible kernel
		// needed to maintain the callback/policy protocol. It is not an implicit reset.
		if managedWriter(f.Path) && undo.Remove && actual.Exists {
			after.Files[f.Path] = actual
			continue
		}
		reverse.Files = append(reverse.Files, undo)
	}
	if err := validateWriterFilesAtFloor(reverse.Files, after.WriterFloor); err != nil {
		return transaction{}, err
	}
	if err := preflightTransactionAnchors(reverse); err != nil {
		return transaction{}, err
	}
	return reverse, nil
}

// Schema4 uses a versioned Files container. A retained floor2 decoder refuses
// its type during unmarshal, BEFORE attaching any out-of-band blobs. Merely
// increasing Schema would let that old decoder read blobs before its schema gate.
// The checksum still binds exactly the compact transaction, and v1/v2/v3 keep
// their original wire representation.
type transactionV4 struct {
	*transaction
	Files struct{ Changes []File }
}

func marshalTransaction(tx transaction) ([]byte, error) {
	if tx.Schema == transactionSchemaV5 {
		return marshalOrphanTransaction(tx)
	}
	if tx.Schema == WindowsGenerationTransactionSchema {
		return marshalWindowsTransaction(tx)
	}
	if tx.Schema != transactionSchemaV4 {
		return json.Marshal(tx)
	}
	wire := transactionV4{transaction: &tx}
	wire.Files.Changes = tx.Files
	return json.Marshal(wire)
}

func unmarshalTransaction(data []byte, schema int, tx *transaction) error {
	if schema == transactionSchemaV5 {
		return unmarshalOrphanTransaction(data, tx)
	}
	if schema == WindowsGenerationTransactionSchema {
		return unmarshalWindowsTransaction(data, tx)
	}
	if schema != transactionSchemaV4 {
		return json.Unmarshal(data, tx)
	}
	if err := validateVersionedFiles(data, "schema4"); err != nil {
		return err
	}
	wire := transactionV4{transaction: tx}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	tx.Files = wire.Files.Changes
	if tx.After.WriterFloor < LocalPolicyWriterFloor {
		return fmt.Errorf("schema4 requires retained Local writer floor")
	}
	return nil
}

// Only the exact versioned carrier may supply the write set. Typed JSON
// decoding otherwise accepts case-folded aliases and ignores unknown carriers.
func validateVersionedFiles(data []byte, schemaName string) error {
	if strictjson.Validate(data, strictjson.Budget{Bytes: maxStateDocument, Depth: 32, Entries: 100000}) != nil {
		return fmt.Errorf("invalid %s transaction JSON", schemaName)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	known := map[string]bool{
		"Windows": true, "OrphanRecovery": true, "OpenCodeInit": true, "OpenCodePurge": true,
		"ConfigPaths": true, "Native": true, "Schema": true, "Before": true,
		"After": true, "Files": true, "Rollback": true,
	}
	for name := range fields {
		if !known[name] {
			return fmt.Errorf("unknown %s transaction field", schemaName)
		}
	}
	var files map[string]json.RawMessage
	if json.Unmarshal(fields["Files"], &files) != nil || len(files) != 1 {
		return fmt.Errorf("invalid %s Files container", schemaName)
	}
	for name := range files {
		if name != "Changes" {
			return fmt.Errorf("unknown %s Files field", schemaName)
		}
	}
	// writeTransaction always emits an array, including for an empty write set.
	// Null would silently discard changes just like an omitted carrier.
	changes := bytes.TrimSpace(files["Changes"])
	if len(changes) == 0 || changes[0] != '[' {
		return fmt.Errorf("invalid %s Changes shape", schemaName)
	}
	return nil
}
