package main

// TEMPORARY CI timing diagnostics for the Windows Cursor dual-channel Stop.
// Scratch branch only; never merged.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/777genius/agent-notifications/internal/config"
	"github.com/777genius/agent-notifications/internal/cursorevent"
	"github.com/777genius/agent-notifications/internal/notification"
	"github.com/777genius/agent-notifications/internal/notification/observation"
	"github.com/777genius/agent-notifications/internal/webhook"
)

type diagLog struct {
	mu       sync.Mutex
	start    time.Time
	clock    observation.Clock
	deadline notification.Deadline
	lines    []string
}

func newDiagLog(clock observation.Clock, d notification.Deadline) *diagLog {
	return &diagLog{start: time.Now(), clock: clock, deadline: d}
}

func (l *diagLog) mark(format string, args ...any) {
	if l == nil {
		return
	}
	remaining, ok := observation.Remaining(l.clock, l.deadline)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf("+%6dms rem=%6dms ok=%t %s", time.Since(l.start).Milliseconds(), remaining.Milliseconds(), ok, fmt.Sprintf(format, args...)))
}

func (l *diagLog) flush() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	body, _ := json.Marshal(l.lines)
	f, err := os.OpenFile(filepath.Join(os.TempDir(), "TEST-hook-timing.stdout"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(body, '\n'))
}

type diagGate struct {
	inner cursorevent.Gate
	log   *diagLog
}

func (g diagGate) Channels(ctx context.Context, b cursorevent.Binding) cursorevent.Channels {
	t := time.Now()
	c := g.inner.Channels(ctx, b)
	g.log.mark("gate.Channels %dms -> %+v", time.Since(t).Milliseconds(), c)
	return c
}

func (g diagGate) Recheck(ctx context.Context, b cursorevent.Binding, ch cursorevent.Channel) bool {
	t := time.Now()
	ok := g.inner.Recheck(ctx, b, ch)
	g.log.mark("gate.Recheck(%s) %dms -> %t ctxErr=%v", ch, time.Since(t).Milliseconds(), ok, ctx.Err())
	return ok
}

type diagPort struct {
	name  string
	inner notification.DeliveryPort
	log   *diagLog
}

func (p diagPort) Deliver(ctx context.Context, r notification.Request) notification.Receipt {
	t := time.Now()
	p.log.mark("%s.Deliver begin", p.name)
	out := p.inner.Deliver(ctx, r)
	p.log.mark("%s.Deliver %dms -> %+v ctxErr=%v", p.name, time.Since(t).Milliseconds(), out, ctx.Err())
	return out
}

func diagSender(name string, inner cursorevent.WebhookSender, log *diagLog) cursorevent.WebhookSender {
	return func(ctx context.Context, c *config.Config, m webhook.SendContext) error {
		t := time.Now()
		log.mark("%s begin", name)
		err := inner(ctx, c, m)
		log.mark("%s %dms -> err=%v ctxErr=%v", name, time.Since(t).Milliseconds(), err, ctx.Err())
		return err
	}
}
