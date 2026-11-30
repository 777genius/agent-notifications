package testenv

import (
	"context"
	"testing"
	"time"

	"github.com/777genius/plugin-kit-ai/install/integrationctl/ports"
)

type nativeCodexFallbackFunc func(context.Context, ports.Command) (ports.CommandResult, error)

func (f nativeCodexFallbackFunc) Run(ctx context.Context, command ports.Command) (ports.CommandResult, error) {
	return f(ctx, command)
}

func TestNativeCodexRunnerKeepsClaudeListingOnFallback(t *testing.T) {
	calls := 0
	runner := NativeCodexRunner{Fallback: nativeCodexFallbackFunc(func(_ context.Context, command ports.Command) (ports.CommandResult, error) {
		calls++
		if len(command.Argv) != 4 || command.Argv[1] != "plugin" || command.Argv[2] != "list" || command.Argv[3] != "--json" {
			t.Fatalf("unexpected fallback command: %+v", command)
		}
		return ports.CommandResult{Stdout: []byte("[]")}, nil
	})}
	type descendantGraceRunner interface {
		RunWithDescendantExitGrace(context.Context, ports.Command, time.Duration) (ports.CommandResult, error)
	}
	if _, ok := any(runner).(descendantGraceRunner); ok {
		t.Fatal("embedded one-shot runner bypasses Claude fallback")
	}
	result, err := runner.Run(context.Background(), ports.Command{
		Argv: []string{"TEST-claude", "plugin", "list", "--json"},
		Env:  []string{"AGENTPLUGINS_CLAUDE_PROFILE=TEST-profile"},
	})
	if err != nil || string(result.Stdout) != "[]" || calls != 1 {
		t.Fatalf("Claude listing did not use fallback: calls=%d result=%+v err=%v", calls, result, err)
	}
}
