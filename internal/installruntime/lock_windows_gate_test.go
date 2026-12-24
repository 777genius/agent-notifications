//go:build windows

package installruntime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/777genius/agent-notifications/internal/windowscallback"
	"golang.org/x/sys/windows"
)

// While the retained callback is unqualified, the lock directory keeps the
// pre-callback behaviour: a pre-existing directory is not refused for its ACL.
func TestWindowsLockDirectoryUnqualifiedKeepsLegacyAdmission(t *testing.T) {
	root, _ := windowsTestDirectoryWithForeignACE(t, "OICI", windows.FILE_WRITE_DATA)
	windowscallback.Qualified = false
	t.Cleanup(func() { windowscallback.Qualified = true })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := ensureLockDirectory(ctx, root, 0700); err != nil {
		t.Fatalf("unqualified gate must not apply private-DACL custody: %v", err)
	}
}

// With the directory custody gated off, a pre-existing lock that inherited a
// foreign mutation ACE from its parent must not block an upgrade. Read-only
// acquisition still refuses it.
func TestWindowsLockAdoptsInheritedForeignMutationACE(t *testing.T) {
	root, _ := windowsTestDirectoryWithForeignACE(t, "OICI", windows.FILE_WRITE_DATA)
	windowscallback.Qualified = false
	t.Cleanup(func() { windowscallback.Qualified = true })
	path := filepath.Join(root, "legacy.lock")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	before := lockDirectorySecurity(t, path)
	if release, err := LockExisting(ctx, path); err == nil {
		release()
		t.Fatal("read-only acquisition admitted an inherited foreign mutation ACE")
	}
	if !reflect.DeepEqual(before, lockDirectorySecurity(t, path)) {
		t.Fatal("read-only acquisition rewrote the lock DACL")
	}
	release, err := Lock(ctx, path)
	if err != nil {
		t.Fatalf("writable claim rejected an inherited foreign mutation ACE: %v", err)
	}
	release()
	assertLockDACLProtected(t, path)
}

// Adoption must stay limited to empty locks with inherited-only grants: an
// explicit grant is tampering, and content means the file is not a lock.
func TestWindowsLockRefusesForeignMutationACEWithoutRepair(t *testing.T) {
	windowscallback.Qualified = false
	t.Cleanup(func() { windowscallback.Qualified = true })
	for _, tc := range []struct {
		name     string
		explicit bool
		content  string
	}{
		{name: "explicit grant", explicit: true},
		{name: "inherited grant on a non-empty file", content: "keep"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := windowsTestDirectoryWithForeignACE(t, "OICI", windows.FILE_WRITE_DATA)
			path := filepath.Join(root, "install.lock")
			if err := os.WriteFile(path, []byte(tc.content), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.explicit {
				setExplicitForeignWriteACE(t, path)
			}
			before := lockDirectorySecurity(t, path)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			release, err := Lock(ctx, path)
			if err == nil {
				release()
				t.Fatal("foreign mutation ACE adopted")
			}
			var observed *admissionObservation
			if !errors.As(err, &observed) || observed.Classification != "foreign_mutation_ace" {
				t.Fatalf("lock refused for another reason: %v", err)
			}
			if !reflect.DeepEqual(before, lockDirectorySecurity(t, path)) {
				t.Fatal("refused lock DACL was rewritten")
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != tc.content {
				t.Fatalf("refused lock contents changed: %q %v", data, err)
			}
		})
	}
}

func setExplicitForeignWriteACE(t *testing.T, path string) {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString(fmt.Sprintf(
		"D:P(A;;FA;;;%s)(A;;FA;;;SY)(A;;FA;;;BA)(A;;0x%08X;;;WD)",
		user.User.Sid.String(), uint32(windows.FILE_WRITE_DATA)))
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
}
