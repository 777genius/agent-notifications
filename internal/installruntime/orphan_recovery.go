package installruntime

import (
	"fmt"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

const transactionSchemaV5 = 5
const maxOrphanPaths = 4096

// OrphanRecoveryRequest fences a single observed consumer, never a guessed
// namespace. Registration and Commands must be the complete recorded values.
type OrphanRecoveryRequest struct {
	InstallationID     string
	ExpectedGeneration uint64
	ConsumerID         string
	RuntimeRoot        string
	Consumer           Consumer
}

// OrphanRecoveryPreview is an observation, not a lease. On conflict the bounded
// result and error both describe the failed admission; commit repeats admission.
type OrphanRecoveryPreview struct {
	InstallationID        string
	Generation            uint64
	ConsumerID            string
	RuntimeRoot           string
	SelectedPaths         []string
	SelectedCount         int
	Admissible            bool
	ConflictCode          string
	ConflictPath          string
	NativeValidated       bool
	NativeIdentityRefresh bool
	ExpectedPolicy        Identity
}

// OrphanRecoveryConflict permits an adapter to expose bounded categories.
type OrphanRecoveryConflict struct {
	Code, Path string
	Err        error
}

func (e *OrphanRecoveryConflict) Error() string {
	return fmt.Sprintf("orphan recovery %s at %q: %v", e.Code, e.Path, e.Err)
}
func (e *OrphanRecoveryConflict) Unwrap() error { return e.Err }
func orphanConflict(code, path string, err error) error {
	return &OrphanRecoveryConflict{Code: code, Path: path, Err: err}
}

type orphanAbsence struct {
	Path    string
	Missing string
	Parents []PathAnchor
}

// The full before-image and identities are in transaction.Before. Registration
// is a separate observation: it never expands Files or the publication set.
type orphanDecision struct {
	ControlRoot            string
	ControlParents         []PathAnchor
	ControlLocks           []PathAnchor
	Request                OrphanRecoveryRequest
	Files                  []string
	Identities             []Identity
	SourcePolicyGeneration uint64
	RuntimeAbsences        []orphanAbsence
	RegistrationAbsence    *orphanAbsence
	Policy                 Identity
}

func cleanPhysicalPath(path string) bool {
	if path == "" || len(path) > 4096 || !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Dir(path) == path || strings.ContainsAny(path, "\x00\r\n") {
		return false
	}
	physical, err := PhysicalPath(path)
	return err == nil && physical == path
}

func orphanOverlap(a, b string) bool {
	if runtime.GOOS == "windows" {
		a, b = strings.ToLower(a), strings.ToLower(b)
	}
	return a == b || pathWithinRoot(a, b) || pathWithinRoot(b, a)
}

func validateOrphanRequest(req OrphanRecoveryRequest) error {
	if req.InstallationID == "" || len(req.InstallationID) > 256 || req.ExpectedGeneration == 0 || req.ConsumerID == "" || len(req.ConsumerID) > 4096 || !cleanPhysicalPath(req.RuntimeRoot) || req.Consumer.RuntimeRoot != req.RuntimeRoot {
		return orphanConflict("selection", req.RuntimeRoot, fmt.Errorf("exact installation, generation, consumer and physical runtime required"))
	}
	return nil
}

// MissingProfiles returns, in stable order, the Codex profiles whose hooks
// registration and entire secondary runtime root are both absent: deleted, or
// on a volume that is not mounted. It only observes: such records still require
// an explicit OrphanRecoveryRequest for each consumer. Other consumers are not
// profiles: an absent Claude runtime is a cleaned cache that a reinstall restores.
func MissingProfiles(l Ledger) []string {
	var ids []string
	for id, c := range l.Consumers {
		if !strings.HasPrefix(id, "codex:") || c.Registration == "" || orphanOverlap(l.RuntimeRoot, c.RuntimeRoot) {
			continue
		}
		shared, owns := false, false
		for other, retained := range l.Consumers {
			shared = shared || other != id && orphanOverlap(c.RuntimeRoot, retained.RuntimeRoot)
		}
		for path := range l.Files {
			owns = owns || pathWithinRoot(c.RuntimeRoot, path)
		}
		if shared || !owns {
			continue
		}
		if _, err := observeOrphanAbsence(c.RuntimeRoot); err != nil {
			continue
		}
		if _, err := observeOrphanAbsence(c.Registration); err != nil {
			continue
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func inMissingProfile(l Ledger, missing []string, path string) bool {
	for _, id := range missing {
		if pathWithinRoot(l.Consumers[id].RuntimeRoot, path) {
			return true
		}
	}
	return false
}
