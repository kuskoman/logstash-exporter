package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

const (
	exporterBinary   = "logstash-exporter-e2e"
	controllerBinary = "logstash-exporter-controller-e2e"
)

// repoRoot is the repository root, found from the location of this file so
// that it does not depend on the directory of the test package
var repoRoot = func() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		panic("cannot find the location of the e2e harness")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "..")
}()

// RepoPath returns the path of a file relative to the repository root
func RepoPath(parts ...string) string {
	return filepath.Join(append([]string{repoRoot}, parts...)...)
}

// FixturePath returns the path of a file in the fixtures directory
func FixturePath(parts ...string) string {
	return RepoPath(append([]string{"fixtures"}, parts...)...)
}

// ReadFixture returns the content of a file in the fixtures directory
func ReadFixture(t *testing.T, name string) []byte {
	t.Helper()

	data, err := os.ReadFile(FixturePath(name))
	if err != nil {
		t.Fatalf("failed to read fixture %s: %v", name, err)
	}
	return data
}

// Run runs the tests of an e2e package after checking that the binaries
// were built. Call it from TestMain.
func Run(m *testing.M) {
	for _, name := range []string{exporterBinary, controllerBinary} {
		if _, err := os.Stat(binaryPath(name)); err != nil {
			fmt.Fprintf(os.Stderr, "e2e binary not found at %s. Please run 'make e2e-prepare' first\n", binaryPath(name))
			os.Exit(1)
		}
	}
	os.Exit(m.Run())
}

// binaryPath returns the path to a binary built by `make e2e-prepare`
func binaryPath(name string) string {
	return RepoPath("test", "e2e", "bin", name)
}
