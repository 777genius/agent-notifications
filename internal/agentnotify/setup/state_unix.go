//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/777genius/agent-notifications/internal/agentnotify/journal"
	"github.com/777genius/agent-notifications/internal/installruntime"
	"golang.org/x/sys/unix"
)

// The kernel-owned explicit policy carries this durable ownership marker, outside
// journal/state/cache. Started is written BEFORE Initialize can run. A retry of
// Started only calls Open, never Initialize. Ready pins the retained namespace.
// Directory identity is retained by the no-clobber stage -> state rename.
type ownership struct {
	Schema         int    `json:"schema"`
	InstallationID string `json:"installationID"`
	Token          string `json:"token"`
	DirectoryID    string `json:"directoryID"`
	Phase          string `json:"phase"`
	Namespace      string `json:"namespace"`
	Volume         string `json:"volume,omitempty"`
}

const stageName = ".setup-state"

func provision(ctx context.Context, o Options, s installruntime.PolicySnapshot, pre installruntime.Identity, result *Result) (installruntime.PolicySnapshot, installruntime.Identity, string, error) {
	root, e := openRoot(o.ControlRoot)
	if e != nil {
		return s, pre, "", fail("unsafe_state", e)
	}
	defer func() { _ = root.Close() }()
	var owner ownership
	raw, exists := s.Fields["setupState"]
	if exists {
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		if d.Decode(&owner) != nil || owner.Schema != 1 || owner.InstallationID != s.Installation.Ledger.ID || len(owner.Token) != 64 || owner.DirectoryID == "" || (owner.Phase != "started" && owner.Phase != "ready") || (owner.Phase == "ready" && len(owner.Namespace) != 64) {
			return s, pre, "", fail("initialization_recovery_required", fmt.Errorf("invalid durable setupState ownership marker; preserve policy and state"))
		}
		if _, e = hex.DecodeString(owner.Token); e != nil {
			return s, pre, "", fail("initialization_recovery_required", e)
		}
	} else {
		if s.Policy.Enabled || s.Installation.Ledger.Enabled {
			return s, pre, "", fail("initialization_recovery_required", fmt.Errorf("enabled installation has no initialization ownership evidence"))
		}
		for _, name := range []string{"state", stageName} {
			if e = absent(root, name); e != nil {
				return s, pre, "", fail("initialization_recovery_required", fmt.Errorf("unowned %s: %w; preserve it for recovery", name, e))
			}
		}
		// A new directory inherits its parent's subvolume. Resolve it before
		// creating the stage so a failure here cannot leave an unowned empty
		// stage that would block every retry.
		volume, e := volumeID(root)
		if e != nil {
			return s, pre, "", e
		}
		stage, e := mkdir(root, stageName)
		if e != nil {
			return s, pre, "", fail("unsafe_state", e)
		}
		id, e := directoryID(stage)
		_ = stage.Close()
		if e != nil {
			return s, pre, "", e
		}
		if e = o.fault("stage_created"); e != nil {
			return s, pre, "", fail("initialization_interrupted", e)
		}
		var token [32]byte
		if _, e = rand.Read(token[:]); e != nil {
			return s, pre, "", e
		}
		owner = ownership{Schema: 1, InstallationID: s.Installation.Ledger.ID, Token: hex.EncodeToString(token[:]), DirectoryID: id, Volume: volume, Phase: "started"}
		s, pre, e = recordOwner(ctx, o, s, pre, owner, result)
		if e != nil {
			return s, pre, "", e
		}
		if e = o.fault("ownership_started"); e != nil {
			return s, pre, "", fail("initialization_interrupted", e)
		}
		// Only this uninterrupted invocation owns first initialization. The durable
		// marker prevents retries after any of the following partial/lost writes.
		stage, e = openChild(root, stageName)
		if e != nil {
			return s, pre, "", fail("unsafe_state", e)
		}
		if e = matches(stage, root, owner.DirectoryID, owner.Volume); e != nil {
			_ = stage.Close()
			return s, pre, "", fail("unsafe_state", e)
		}
		j, e := mkdir(stage, "journal")
		if e != nil {
			_ = stage.Close()
			return s, pre, "", fail("initialization_interrupted", e)
		}
		_ = j.Close()
		spool, e := mkdir(stage, "native-spool")
		if e != nil {
			_ = stage.Close()
			return s, pre, "", fail("initialization_interrupted", e)
		}
		e = createLock(spool)
		_ = spool.Close()
		_ = stage.Close()
		if e != nil {
			return s, pre, "", fail("initialization_interrupted", e)
		}
		if e = o.fault("before_initialize"); e != nil {
			return s, pre, "", fail("initialization_interrupted", e)
		}
		if _, e = journal.Initialize(ctx, journal.Options{Root: filepath.Join(o.ControlRoot, stageName, "journal"), Clock: o.JournalClock}); e != nil {
			return s, pre, "", fail("initialization_interrupted", e)
		}
		if e = o.fault("journal_initialized"); e != nil {
			return s, pre, "", fail("initialization_interrupted", e)
		}
	}
	// Once a marker exists, loss of the expected directory/journal is never a
	// first install. A complete interrupted journal can be recovered via Open.
	location := "state"
	state, e := openChild(root, location)
	if os.IsNotExist(e) {
		location = stageName
		state, e = openChild(root, location)
	}
	if e != nil {
		return s, pre, "", fail("initialization_recovery_required", fmt.Errorf("expected owned state is missing or unsafe: %w", e))
	}
	defer func() { _ = state.Close() }()
	if e = matches(state, root, owner.DirectoryID, owner.Volume); e != nil {
		return s, pre, "", fail("initialization_recovery_required", e)
	}
	if location == "state" {
		if e = absent(root, stageName); e != nil {
			return s, pre, "", fail("initialization_recovery_required", fmt.Errorf("unexpected provisioning stage: %w", e))
		}
	}
	spool, e := openChild(state, "native-spool")
	if e != nil {
		return s, pre, "", fail("initialization_recovery_required", e)
	}
	e = checkLock(spool)
	_ = spool.Close()
	if e != nil {
		return s, pre, "", fail("initialization_recovery_required", e)
	}
	store, e := journal.Open(ctx, journal.Options{Root: filepath.Join(o.ControlRoot, location, "journal"), Clock: o.JournalClock})
	if e != nil {
		return s, pre, "", fail("initialization_recovery_required", fmt.Errorf("expected journal cannot be opened; retain ownership marker and recover original state: %w", e))
	}
	ns := store.Namespace()
	if owner.Phase == "ready" && owner.Namespace != ns {
		return s, pre, "", fail("initialization_recovery_required", fmt.Errorf("journal namespace differs from durable ownership evidence"))
	}
	if owner.Phase == "started" {
		owner.Phase = "ready"
		owner.Namespace = ns
		s, pre, e = recordOwner(ctx, o, s, pre, owner, result)
		if e != nil {
			return s, pre, "", e
		}
		if e = o.fault("ownership_ready"); e != nil {
			return s, pre, "", fail("initialization_interrupted", e)
		}
	}
	if location == stageName {
		if e = absent(root, "state"); e != nil {
			return s, pre, "", fail("initialization_recovery_required", e)
		}
		named, e := openChild(root, stageName)
		if e != nil {
			return s, pre, "", fail("unsafe_state", e)
		}
		e = matches(named, root, owner.DirectoryID, owner.Volume)
		_ = named.Close()
		if e != nil {
			return s, pre, "", fail("unsafe_state", e)
		}
		if e = renameExclusive(int(root.Fd()), stageName, "state"); e != nil {
			return s, pre, "", fail("initialization_recovery_required", e)
		}
		if e = root.Sync(); e != nil {
			return s, pre, "", fail("initialization_interrupted", e)
		}
	}
	if e = o.fault("state_published"); e != nil {
		return s, pre, "", fail("initialization_interrupted", e)
	}
	return s, pre, ns, nil
}
func recordOwner(ctx context.Context, o Options, s installruntime.PolicySnapshot, pre installruntime.Identity, owner ownership, result *Result) (installruntime.PolicySnapshot, installruntime.Identity, error) {
	// Initialization metadata must never restore eligibility before publication,
	// even if a manual policy edit opted in during an interrupted first setup.
	if s.Policy.Enabled || s.Installation.Ledger.Enabled {
		return s, pre, fail("initialization_recovery_required", fmt.Errorf("disable inconsistent intent before resuming first initialization"))
	}
	raw, _ := json.Marshal(owner)
	k := o.kernel(s.Installation.Ledger.Generation)
	k.ExpectedPolicy = &pre
	k.PolicyFields = map[string]json.RawMessage{"setupState": raw}
	// Reservation preserves disabled intent and passes normal writer-floor/CAS.
	l, e := installruntime.Commit(ctx, k)
	if e != nil {
		return s, pre, commitError(e)
	}
	result.Generation = l.Generation
	next, id, e := readSnapshot(ctx, o.ControlRoot)
	if e == nil && next.Installation.Ledger.Generation != l.Generation {
		e = fmt.Errorf("installation changed during provisioning; reread setup status")
	}
	if e != nil {
		return s, pre, fail("generation_changed", e)
	}
	return next, id, nil
}

// Descriptor-relative traversal excludes symlinks, special files, foreign owners
// and writable ancestors. Setup never chmods/adopts an existing foreign path.
func openRoot(path string) (*os.File, error) {
	fd, e := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, e
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for i, name := range parts {
		next, err := unix.Openat(fd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		_ = unix.Close(fd)
		if err != nil {
			return nil, err
		}
		fd = next
		var st unix.Stat_t
		if e = unix.Fstat(fd, &st); e != nil {
			_ = unix.Close(fd)
			return nil, e
		}
		own := st.Uid == uint32(os.Geteuid())
		trusted := own || st.Uid == 0
		if !trusted || (st.Mode&0022 != 0 && st.Mode&unix.S_ISVTX == 0) || (i == len(parts)-1 && (!own || st.Mode&07777 != 0700)) {
			_ = unix.Close(fd)
			return nil, fmt.Errorf("unsafe setup directory")
		}
	}
	return os.NewFile(uintptr(fd), path), nil
}
func openChild(parent *os.File, name string) (*os.File, error) {
	fd, e := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(fd), name)
	var st unix.Stat_t
	if e = unix.Fstat(fd, &st); e != nil {
		_ = f.Close()
		return nil, e
	}
	if st.Uid != uint32(os.Geteuid()) || st.Mode&07777 != 0700 {
		_ = f.Close()
		return nil, fmt.Errorf("unsafe private directory %s", name)
	}
	return f, nil
}
func mkdir(parent *os.File, name string) (*os.File, error) {
	if e := unix.Mkdirat(int(parent.Fd()), name, 0700); e != nil {
		return nil, e
	}
	if e := parent.Sync(); e != nil {
		return nil, e
	}
	return openChild(parent, name)
}
func absent(parent *os.File, name string) error {
	var st unix.Stat_t
	e := unix.Fstatat(int(parent.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if e == unix.ENOENT {
		return nil
	}
	if e == nil {
		return fmt.Errorf("path already exists")
	}
	return e
}
func directoryID(f *os.File) (string, error) {
	var st unix.Stat_t
	e := unix.Fstat(int(f.Fd()), &st)
	return fmt.Sprintf("%d:%d", st.Dev, st.Ino), e
}
func matches(f, parent *os.File, want, volume string) error {
	id, e := directoryID(f)
	if e != nil {
		return e
	}
	var parentStat unix.Stat_t
	if e = unix.Fstat(int(parent.Fd()), &parentStat); e != nil {
		return e
	}
	match := installruntime.MatchPersistedDirectory(want, id, fmt.Sprintf("%d", parentStat.Dev))
	if volume == "" {
		// No durable Btrfs subvolume identity was recorded or is available.
		// Keep the platform's existing matcher: Linux remains exact-only,
		// while Darwin retains its separate parent-device-bound renumber rule.
		// Never infer Btrfs evidence from the current path or ioctl result.
		if match {
			return nil
		}
		return fmt.Errorf("owned directory identity changed; no recorded volume identity")
	}
	current, e := volumeID(f)
	if e != nil {
		return e
	}
	// Check the durable volume even when dev:ino happens to match: otherwise
	// a replaced mount using colliding inode/device numbers could be adopted.
	if current != volume {
		return fmt.Errorf("owned directory volume changed")
	}
	if !match && !renumberedOnVolume(want, id, volume, current) {
		return fmt.Errorf("owned directory identity changed")
	}
	return nil
}
func createLock(dir *os.File) error {
	fd, e := unix.Openat(int(dir.Fd()), ".spool.lock", unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if e != nil {
		return e
	}
	f := os.NewFile(uintptr(fd), ".spool.lock")
	e = f.Sync()
	_ = f.Close()
	if e != nil {
		return e
	}
	return dir.Sync()
}
func checkLock(dir *os.File) error {
	fd, e := unix.Openat(int(dir.Fd()), ".spool.lock", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e != nil {
		return e
	}
	defer func() { _ = unix.Close(fd) }()
	var st unix.Stat_t
	if e = unix.Fstat(fd, &st); e != nil {
		return e
	}
	if st.Uid != uint32(os.Geteuid()) || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&07777 != 0600 || st.Nlink != 1 {
		return fmt.Errorf("unsafe existing spool lock")
	}
	return nil
}

// checkProvisioned performs only descriptor-relative structural reads under the
// final component/config locks. It never takes a journal lock or parses history.
// The full journal Open already completed under the separate setup lock.
func checkProvisioned(o Options, s installruntime.PolicySnapshot) error {
	var owner ownership
	if json.Unmarshal(s.Fields["setupState"], &owner) != nil || owner.Phase != "ready" {
		return fail("initialization_recovery_required", fmt.Errorf("durable ready ownership required"))
	}
	root, e := openRoot(o.ControlRoot)
	if e != nil {
		return fail("unsafe_state", e)
	}
	defer func() { _ = root.Close() }()
	state, e := openChild(root, "state")
	if e != nil {
		return fail("initialization_recovery_required", e)
	}
	defer func() { _ = state.Close() }()
	if e = matches(state, root, owner.DirectoryID, owner.Volume); e != nil {
		return fail("initialization_recovery_required", e)
	}
	j, e := openChild(state, "journal")
	if e != nil {
		return fail("initialization_recovery_required", e)
	}
	defer func() { _ = j.Close() }()
	for _, name := range []string{"namespace", "journal.json", "lock"} {
		f, e := privateFile(j, name, 8*1024*1024)
		if e != nil {
			return fail("initialization_recovery_required", e)
		}
		if name == "namespace" {
			b := make([]byte, 66)
			n, err := f.Read(b)
			if err != nil || string(b[:n]) != owner.Namespace+"\n" {
				_ = f.Close()
				return fail("initialization_recovery_required", fmt.Errorf("namespace changed before policy commit"))
			}
		}
		_ = f.Close()
	}
	spool, e := openChild(state, "native-spool")
	if e != nil {
		return fail("initialization_recovery_required", e)
	}
	defer func() { _ = spool.Close() }()
	if e = checkLock(spool); e != nil {
		return fail("initialization_recovery_required", e)
	}
	return nil
}
func privateFile(parent *os.File, name string, limit int64) (*os.File, error) {
	fd, e := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(fd), name)
	var st unix.Stat_t
	if e = unix.Fstat(fd, &st); e != nil {
		_ = f.Close()
		return nil, e
	}
	if st.Uid != uint32(os.Geteuid()) || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&07777 != 0600 || st.Nlink != 1 || st.Size > limit {
		_ = f.Close()
		return nil, fmt.Errorf("unsafe private file %s", name)
	}
	return f, nil
}
func checkPolicy(root string) error {
	dir, e := openRoot(root)
	if e != nil {
		return e
	}
	defer func() { _ = dir.Close() }()
	f, e := privateFile(dir, "agent-notifications.json", 64*1024)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	return f.Close()
}
