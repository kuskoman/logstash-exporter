package harness

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"
)

// RunResult is the outcome of running the exporter to completion
type RunResult struct {
	ExitCode int
	Output   string
}

// RunExporter runs the exporter binary with the given arguments until it
// exits, and fails the test if it does not exit within the timeout
func RunExporter(t *testing.T, timeout time.Duration, args ...string) RunResult {
	t.Helper()
	return runBinary(t, exporterBinary, timeout, args...)
}

// RunController runs the controller binary like RunExporter
func RunController(t *testing.T, timeout time.Duration, args ...string) RunResult {
	t.Helper()
	return runBinary(t, controllerBinary, timeout, args...)
}

func runBinary(t *testing.T, name string, timeout time.Duration, args ...string) RunResult {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, binaryPath(name), args...)
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("exporter did not exit within %s\noutput:\n%s", timeout, output)
	}

	return RunResult{ExitCode: exitCode(err), Output: string(output)}
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}
