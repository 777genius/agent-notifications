package installruntime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// macOS silently denies Apple Events from an app bundle whose Info.plist has no
// usage description: no prompt is shown and the request is not recorded under
// Privacy & Security > Automation, so the user can never grant it (#113).
func TestNotifierInfoPlistDeclaresAppleEventsUsage(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("..", "..", "swift-notifier", "Resources", "Info.plist"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	key := "<key>NSAppleEventsUsageDescription</key>"
	at := strings.Index(text, key)
	if at < 0 {
		t.Fatalf("Info.plist is missing %s", key)
	}
	rest := strings.TrimSpace(text[at+len(key):])
	if !strings.HasPrefix(rest, "<string>") || strings.HasPrefix(rest, "<string></string>") {
		t.Fatalf("NSAppleEventsUsageDescription must be followed by a non-empty <string>, got %.40q", rest)
	}
}
