package testenv

import (
	"context"
	"io"
	"strings"

	"github.com/777genius/plugin-kit-ai/install/integrationctl/adapters/process"
	pluginports "github.com/777genius/plugin-kit-ai/install/integrationctl/agentplugins/ports"
	"github.com/777genius/plugin-kit-ai/install/integrationctl/ports"
)

// NativeCodexRunner keeps mixed-client fixture commands and direct Codex
// observations on the same on-disk synthetic registry. Its named runner
// supplies the real bounded duplex transport for the synthetic app-server.
// Expose only the duplex methods explicitly: promoting OS one-shot grace
// methods would bypass Run and send Claude listing probes to the Codex fixture.
// Only tests that explicitly select a compiled native fixture should use it.
type NativeCodexRunner struct {
	OS       process.OS
	Fallback interface {
		Run(context.Context, ports.Command) (ports.CommandResult, error)
	}
}

var _ pluginports.CompletionCommandRunner = NativeCodexRunner{}

func (r NativeCodexRunner) Run(ctx context.Context, command ports.Command) (ports.CommandResult, error) {
	for _, value := range command.Env {
		if strings.HasPrefix(value, "CODEX_HOME=") {
			return r.OS.Run(ctx, command)
		}
	}
	return r.Fallback.Run(ctx, command)
}

func (r NativeCodexRunner) RunDuplex(ctx context.Context, command ports.Command, exchange func(io.Writer, io.Reader) error) error {
	return r.OS.RunDuplex(ctx, command, exchange)
}

func (r NativeCodexRunner) RunDuplexWithPlannedShutdown(ctx context.Context, command ports.Command, exchange func(io.Writer, io.Reader) error) error {
	return r.OS.RunDuplexWithPlannedShutdown(ctx, command, exchange)
}

// RunDuplexToCompletion preserves the finite discovery contract: the real
// supervisor requires natural process exit and owned cleanup, not just a reply.
func (r NativeCodexRunner) RunDuplexToCompletion(ctx context.Context, command ports.Command, exchange func(io.Writer, io.Reader) error) error {
	return r.OS.RunDuplexToCompletion(ctx, command, exchange)
}

func (r NativeCodexRunner) DuplexCapability() error {
	return r.OS.DuplexCapability()
}
