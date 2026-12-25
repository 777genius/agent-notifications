package installruntime

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/777genius/agent-notifications/internal/managedfile"
)

// The v1.51.8 and v1.51.9 Windows executables were larger than 32 MiB, so the
// installer refused its own official release binary.
func TestReleaseSizedBinaryStagesAndCommits(t *testing.T) {
	const windowsV1519 = 33_762_304
	const entry = "claude-notifications-windows-amd64.exe"
	root, err := CanonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stage, target := filepath.Join(root, "stage"), filepath.Join(root, "bin")
	for _, dir := range []string{stage, target} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	source := filepath.Join(stage, entry)
	if err := os.WriteFile(source, []byte("TEST "+WriterProtocolMarker), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(source, windowsV1519); err != nil {
		t.Fatal(err)
	}
	allow := func(rel string) bool { return rel == entry }
	files, err := StageFiles(stage, target, allow)
	if err != nil || len(files) != 1 {
		t.Fatalf("release-sized binary refused: %v (%d files)", err, len(files))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := Commit(ctx, Request{ControlRoot: filepath.Join(root, "control"), RuntimeRoot: target,
		Owner: "existing-installer", ConsumerID: "TEST", Files: files}); err != nil {
		t.Fatal(err)
	}
	want, err := Fingerprint(source)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Fingerprint(filepath.Join(target, entry))
	if err != nil || got.SHA256 != want.SHA256 {
		t.Fatalf("installed bytes differ: %v", err)
	}

	if err := os.Truncate(source, managedfile.MaxBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := StageFiles(stage, target, allow); err == nil {
		t.Fatal("oversized staged file accepted")
	}
}
