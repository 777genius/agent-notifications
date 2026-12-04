//go:build windows

package installruntime

import (
	"context"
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
