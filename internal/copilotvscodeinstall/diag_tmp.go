package copilotvscodeinstall

import (
	"fmt"
	"time"
)

// DiagMark is TEMPORARY scratch-branch instrumentation; never merged.
var DiagMark func(format string, args ...any)

type diagSpan struct {
	name string
	last time.Time
}

func newDiagSpan(name string) *diagSpan { return &diagSpan{name: name, last: time.Now()} }

func (s *diagSpan) step(label string) {
	if DiagMark == nil {
		return
	}
	now := time.Now()
	DiagMark("  %s.%s %dms", s.name, label, now.Sub(s.last).Milliseconds())
	s.last = now
}

var _ = fmt.Sprintf
