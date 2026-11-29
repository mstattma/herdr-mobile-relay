// Package processgroup runs commands in Unix process groups with bounded cancellation.
package processgroup

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"syscall"
	"time"
)

const (
	termGrace = 2 * time.Second
	// WaitDelay bounds how long Wait lingers on output pipes after the process exits.
	WaitDelay = 4 * time.Second
)

// Options controls the caller-specific cancellation policy.
type Options struct {
	PostKillWait         time.Duration
	ReturnOutputOnCancel bool
}

// Run collects stdout followed by stderr, terminating the process group on cancellation.
func Run(ctx context.Context, command *exec.Cmd, options Options) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	command.Stdout = stdout
	command.Stderr = stderr
	return run(ctx, command, options, func() []byte { return combinedCommandOutput(stdout, stderr) })
}

// RunWithWriters preserves caller-supplied bounded writers while using the
// same process-group cancellation as Run. It never collects raw error output.
func RunWithWriters(ctx context.Context, command *exec.Cmd, options Options) error {
	_, err := run(ctx, command, options, func() []byte { return nil })
	return err
}

func run(ctx context.Context, command *exec.Cmd, options Options, output func() []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.WaitDelay = WaitDelay
	if err := command.Start(); err != nil {
		return nil, err
	}

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- command.Wait()
	}()
	select {
	case err := <-waitCh:
		return output(), err
	case <-ctx.Done():
		// Wait joins os/exec's stream-copy goroutines. If it has not completed,
		// those goroutines may still write, so neither buffer may be read.
		if Terminate(command.Process.Pid, waitCh, options.PostKillWait) && options.ReturnOutputOnCancel {
			return output(), ctx.Err()
		}
		return nil, ctx.Err()
	}
}

func combinedCommandOutput(stdout, stderr *bytes.Buffer) []byte {
	output := make([]byte, 0, stdout.Len()+stderr.Len())
	output = append(output, stdout.Bytes()...)
	return append(output, stderr.Bytes()...)
}

// Terminate sends SIGTERM to the process group, escalates to SIGKILL after a grace
// period, and reports whether the leader's Wait completed (received on waitCh).
func Terminate(pgid int, waitCh <-chan error, postKillWait time.Duration) bool {
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	timer := time.NewTimer(termGrace)
	defer timer.Stop()
	waitCompleted := false
	select {
	case <-waitCh:
		waitCompleted = true
		if !processGroupAlive(pgid) {
			return true
		}
		<-timer.C
	case <-timer.C:
	}
	_ = syscall.Kill(-pgid, syscall.SIGKILL)

	if !waitCompleted {
		select {
		case <-waitCh:
			waitCompleted = true
		case <-time.After(postKillWait):
		}
	}
	deadline := time.Now().Add(termGrace)
	for processGroupAlive(pgid) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	return waitCompleted
}

func processGroupAlive(pgid int) bool {
	err := syscall.Kill(-pgid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
