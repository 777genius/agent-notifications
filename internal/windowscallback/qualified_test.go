package windowscallback

import "testing"

// Flipping the gate is a release decision that needs accepted installed
// evidence; this test makes that change deliberate.
func TestWindowsCallbackIsUnqualifiedByDefault(t *testing.T) {
	if Qualified {
		t.Fatal("windows callback must stay unqualified until installed shipping evidence is accepted")
	}
}
