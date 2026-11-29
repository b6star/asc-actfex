package tool

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// ProcessTrace observes a command's streams without replacing its regular output.
type ProcessTrace interface {
	Output(stream string, chunk []byte)
	Finish(exitCode *int, err error)
}

type processObserverKey struct{}

// WithProcessObserver installs an optional process observer for this run.
func WithProcessObserver(ctx context.Context, observe func(toolUseID string, args []string) ProcessTrace) context.Context {
	return context.WithValue(ctx, processObserverKey{}, observe)
}

// ObserveProcess wires a command's existing combined output and an optional
// side channel. Call the returned function once after Start fails or Wait returns.
func ObserveProcess(ctx context.Context, toolUseID string, cmd *exec.Cmd, combined io.Writer) func(error) error {
	cmd.Stdout, cmd.Stderr = combined, combined
	observe, _ := ctx.Value(processObserverKey{}).(func(string, []string) ProcessTrace)
	if observe == nil || toolUseID == "" {
		return func(err error) error { return err }
	}
	trace := observe(toolUseID, cmd.Args)
	if trace == nil {
		return func(err error) error { return err }
	}
	env := cmd.Environ()
	hasBufferingOverride := false
	for _, entry := range env {
		if strings.HasPrefix(strings.ToUpper(entry), "PYTHONUNBUFFERED=") {
			hasBufferingOverride = true
			break
		}
	}
	if !hasBufferingOverride {
		cmd.Env = append(env, "PYTHONUNBUFFERED=1")
	}
	var mu sync.Mutex
	writer := func(stream string) io.Writer {
		return processWriter(func(p []byte) (int, error) {
			mu.Lock()
			n, err := combined.Write(p)
			mu.Unlock()
			if n > 0 {
				trace.Output(stream, p[:n])
			}
			return n, err
		})
	}
	cmd.Stdout, cmd.Stderr = writer("stdout"), writer("stderr")
	// A descendant may keep the pipes open after the shell exits.
	cmd.WaitDelay = time.Second
	return func(err error) error {
		if errors.Is(err, exec.ErrWaitDelay) {
			err = nil // the command itself exited successfully
		}
		var code *int
		if cmd.ProcessState != nil {
			value := cmd.ProcessState.ExitCode()
			code = &value
		}
		trace.Finish(code, err)
		return err
	}
}

type processWriter func([]byte) (int, error)

func (w processWriter) Write(p []byte) (int, error) { return w(p) }
