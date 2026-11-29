package testenv

import (
	"context"
	"strings"

	"github.com/777genius/plugin-kit-ai/install/integrationctl/adapters/process"
	"github.com/777genius/plugin-kit-ai/install/integrationctl/ports"
)

// NativeCodexRunner keeps mixed-client fixture commands and direct Codex
// observations on the same on-disk synthetic registry. Its embedded runner
// supplies the real bounded duplex transport for the synthetic app-server.
// Only tests that explicitly select a compiled native fixture should use it.
type NativeCodexRunner struct {
	process.OS
	Fallback interface {
		Run(context.Context, ports.Command) (ports.CommandResult, error)
	}
}

func (r NativeCodexRunner) Run(ctx context.Context, command ports.Command) (ports.CommandResult, error) {
	for _, value := range command.Env {
		if strings.HasPrefix(value, "CODEX_HOME=") {
			return r.OS.Run(ctx, command)
		}
	}
	return r.Fallback.Run(ctx, command)
}
