package harness

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	// StartupTimeout is how long the harness waits for a binary to serve HTTP
	StartupTimeout = 10 * time.Second
	// ShutdownTimeout is how long the harness waits for a binary to exit
	ShutdownTimeout = 5 * time.Second
	maxStartRetries = 3
)

// Exporter is a running exporter binary under test
type Exporter struct {
	Port       int
	ConfigPath string

	t        *testing.T
	scheme   string
	client   *http.Client
	cmd      *exec.Cmd
	logs     *syncBuffer
	exited   chan struct{}
	exitErr  error
	stopOnce sync.Once
}

// ExporterOption configures how the exporter is started
type ExporterOption func(*exporterSettings)

type exporterSettings struct {
	args   []string
	env    []string
	scheme string
	// binary is the name of the binary to run, the exporter if empty
	binary string
}

// WithController runs the Kubernetes controller binary instead of the
// exporter binary
func WithController() ExporterOption {
	return func(s *exporterSettings) { s.binary = controllerBinary }
}

// WithWatch enables configuration hot reload
func WithWatch() ExporterOption {
	return func(s *exporterSettings) { s.args = append(s.args, "-watch") }
}

// WithEnv adds environment variables in KEY=VALUE form
func WithEnv(env ...string) ExporterOption {
	return func(s *exporterSettings) { s.env = append(s.env, env...) }
}

// WithHTTPS makes the test client talk to the exporter over HTTPS
func WithHTTPS() ExporterOption {
	return func(s *exporterSettings) { s.scheme = "https" }
}

// StartExporter writes the configuration, starts the exporter and waits until
// it serves HTTP. It picks a free port and retries when the port is taken by
// another process before the exporter binds it. The exporter is stopped when
// the test ends, and its logs are printed if the test failed.
func StartExporter(t *testing.T, cb *ConfigBuilder, opts ...ExporterOption) *Exporter {
	t.Helper()

	configPath := filepath.Join(t.TempDir(), "config.yml")
	return StartExporterWithConfigFile(t, configPath, func(port int) {
		cb.WithServerPort(port)
		if err := os.WriteFile(configPath, []byte(cb.Build()), 0644); err != nil {
			t.Fatalf("failed to write config file: %v", err)
		}
	}, opts...)
}

// StartExporterWithConfigFile starts the exporter with the config file at
// configPath. writeConfig is called with the chosen port before every start
// attempt and must write a configuration that listens on it.
func StartExporterWithConfigFile(t *testing.T, configPath string, writeConfig func(port int), opts ...ExporterOption) *Exporter {
	t.Helper()

	settings := &exporterSettings{scheme: "http"}
	for _, opt := range opts {
		opt(settings)
	}

	var lastErr error
	for attempt := 1; attempt <= maxStartRetries; attempt++ {
		port, err := GetFreePort()
		if err != nil {
			t.Fatalf("failed to get free port: %v", err)
		}
		writeConfig(port)

		exporter := startProcess(t, configPath, port, settings)
		err = exporter.WaitUntilServing()
		if err == nil {
			t.Cleanup(exporter.cleanup)
			return exporter
		}

		exporter.Stop()
		lastErr = err
		if !strings.Contains(exporter.Logs(), "address already in use") {
			t.Fatalf("exporter did not start: %v\nexporter logs:\n%s", err, exporter.Logs())
		}
		t.Logf("port %d was taken, retrying (attempt %d/%d)", port, attempt, maxStartRetries)
	}

	t.Fatalf("exporter did not start after %d attempts: %v", maxStartRetries, lastErr)
	return nil
}

// LaunchExporter starts the binary without waiting for it to serve HTTP and
// without picking a port: the configuration must make it listen on port.
// Without a configPath the -config flag is left out. The exporter is stopped
// when the test ends. Most tests should use StartExporter instead.
func LaunchExporter(t *testing.T, configPath string, port int, opts ...ExporterOption) *Exporter {
	t.Helper()

	settings := &exporterSettings{scheme: "http"}
	for _, opt := range opts {
		opt(settings)
	}
	exporter := startProcess(t, configPath, port, settings)
	t.Cleanup(exporter.cleanup)
	return exporter
}

func startProcess(t *testing.T, configPath string, port int, settings *exporterSettings) *Exporter {
	t.Helper()

	var args []string
	if configPath != "" {
		args = append(args, "-config", configPath)
	}
	args = append(args, settings.args...)
	binary := settings.binary
	if binary == "" {
		binary = exporterBinary
	}
	cmd := exec.Command(binaryPath(binary), args...)
	cmd.Env = append(os.Environ(), settings.env...)

	logs := &syncBuffer{}
	cmd.Stdout = logs
	cmd.Stderr = logs

	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start exporter: %v", err)
	}

	exporter := &Exporter{
		Port:       port,
		ConfigPath: configPath,
		t:          t,
		scheme:     settings.scheme,
		client:     newTestHTTPClient(),
		cmd:        cmd,
		logs:       logs,
		exited:     make(chan struct{}),
	}

	go func() {
		exporter.exitErr = cmd.Wait()
		close(exporter.exited)
	}()

	return exporter
}

// WaitUntilServing waits until the binary answers on /version, and returns
// an error if it exits or does not answer within StartupTimeout
func (e *Exporter) WaitUntilServing() error {
	return poll(StartupTimeout, func() error {
		select {
		case <-e.exited:
			return fmt.Errorf("exporter exited: %v", e.exitErr)
		default:
		}

		resp, err := e.Get("/version")
		if err != nil {
			return err
		}
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("/version returned %d", resp.StatusCode)
		}
		return nil
	})
}

func (e *Exporter) cleanup() {
	e.Stop()
	if e.t.Failed() {
		e.t.Logf("exporter logs:\n%s", e.Logs())
	}
}

// Stop terminates the exporter. It sends SIGTERM and kills the process if it
// does not exit within the shutdown timeout.
func (e *Exporter) Stop() {
	e.stopOnce.Do(func() {
		select {
		case <-e.exited:
			return
		default:
		}

		_ = e.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-e.exited:
		case <-time.After(ShutdownTimeout):
			_ = e.cmd.Process.Kill()
			<-e.exited
		}
	})
}

// Signal sends a signal to the exporter process
func (e *Exporter) Signal(sig os.Signal) error {
	return e.cmd.Process.Signal(sig)
}

// WaitForExit waits for the exporter to exit and returns its exit code
func (e *Exporter) WaitForExit(timeout time.Duration) (int, error) {
	select {
	case <-e.exited:
		return exitCode(e.exitErr), nil
	case <-time.After(timeout):
		return 0, fmt.Errorf("exporter did not exit within %s", timeout)
	}
}

// Logs returns everything the exporter wrote to stdout and stderr
func (e *Exporter) Logs() string {
	return e.logs.String()
}

// WriteConfig replaces the configuration file in place. The exporter port is
// kept unless the builder sets a different one.
func (e *Exporter) WriteConfig(cb *ConfigBuilder) {
	e.t.Helper()

	if cb.serverPort == 0 {
		cb.WithServerPort(e.Port)
	}
	if err := os.WriteFile(e.ConfigPath, []byte(cb.Build()), 0644); err != nil {
		e.t.Fatalf("failed to write config file: %v", err)
	}
}

// GetFreePort asks the operating system for a free TCP port. Another process
// can still take it before the exporter binds it, which StartExporter handles
// by retrying.
func GetFreePort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = listener.Close() }()

	return listener.Addr().(*net.TCPAddr).Port, nil
}

// syncBuffer is a bytes.Buffer safe for concurrent writes and reads
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
