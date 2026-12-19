# End-to-End Tests

End-to-end tests for the logstash-exporter that run the actual exporter and controller binaries
against mock Logstash servers and a mock Kubernetes API.

## Overview

The e2e tests:

- Build and run the actual exporter and controller binaries (not programmatic imports)
- Use mock Logstash servers serving fixture data from `/fixtures`, and a mock Kubernetes API for the controller
- Run in parallel, each binary on its own port
- Wait for conditions by polling instead of sleeping for a fixed time
- Do not require real Logstash instances or a Kubernetes cluster

## Layout

```
test/e2e/
├── harness/      shared helpers and mocks, no tests
├── exporter/     the exporter binary
├── controller/   the Kubernetes controller binary
├── contract/     the public interface and the documentation that describes it
├── cluster/      the controller in a real Kubernetes cluster (CI only)
└── bin/          binaries built by `make e2e-prepare` (not committed)
```

Each test package except `cluster/` runs the binaries on the local machine. Each is a separate `go test` package, so the three areas run in parallel and can be
run on their own. Put a new test in the package of the binary or area it covers, and new helpers
in `harness/`.

### `exporter/`

| File | Covers |
| ---- | ------ |
| `scraping_test.go` | Scraping one, a named and several Logstash instances |
| `metrics_test.go` | Snapshot and values of the exported Logstash metrics |
| `endpoints_test.go` | HTTP endpoints (`/metrics`, `/healthcheck`, `/version`, `/`) |
| `cli_test.go` | Command-line flags and graceful shutdown on signals |
| `configuration_test.go` | Invalid configuration, the config location from the environment, the deprecated `servers` key and defaults |
| `config_reload_test.go` | Configuration hot reload, including saves by rename and Kubernetes ConfigMap updates |
| `logstash_failures_test.go` | Unreachable, failing, slow and invalid Logstash instances |
| `security_test.go` | Basic auth and TLS for the exporter and for Logstash |
| `server_timeouts_test.go` | Server read and write timeouts |

### `controller/`

| File | Covers |
| ---- | ------ |
| `pods_test.go` | Pod discovery with default settings, `$(pod_ip)`, pod lifecycle, namespaces, static instances next to discovered ones |
| `services_test.go` | Service discovery and removal |
| `annotations_test.go` | Credentials from annotations and custom annotation names |
| `reload_test.go` | Hot reload in controller mode: discovered pods are kept, new Kubernetes settings apply, disabling Kubernetes stops discovery |
| `shutdown_test.go` | Graceful shutdown of the controller |

### `contract/`

| File | Covers |
| ---- | ------ |
| `public_interface_test.go` | Snapshot of the public interface: flags of both binaries, configuration keys, endpoints, metric names, types and labels |
| `documentation_test.go` | `README.md`, `config.example.yml` and `scripts/snapshots/metric_names.txt` match the binary |
| `migration_test.go` | HTTP timeout migration from v1 using the v2 configuration loader |

A diff in the public interface snapshot is a change users will notice: mention it in the release
notes. Within a major version, only add to it.

### `cluster/`

The controller in a real cluster. The `test-kubernetes-e2e` job in `.github/workflows/go-application.yml`
creates a three-node kind cluster ([`kind.yaml`](./cluster/kind.yaml)), installs two controllers from the
Helm chart (`e2e-all` watches all namespaces with service discovery, `e2e-scoped` only the `e2e-scoped`
namespace) and runs these tests. They create namespaces, deployments of mock Logstash pods (nginx serving
the fixtures) and services, change them, and read the controllers' metrics through the API server.
The job runs in the same cases as the other tests.

Without `E2E_CLUSTER=true` the package is skipped, so `go test ./test/e2e/...` does not need a cluster.

| File | Covers |
| ---- | ------ |
| `pods_test.go` | Pods in several namespaces, unannotated and pending pods, scaling, rollouts, deleted pods and namespaces, unreachable Logstash |
| `services_test.go` | Service discovery, removed annotations and deleted services |
| `scoped_test.go` | A controller limited to one namespace, and rediscovery after the controller restarts |
| `cluster_test.go` | Helpers: cluster access, namespaces, mock Logstash deployments, waiting for scraped instances |

### `harness/`

| File | Contents |
| ---- | -------- |
| `exporter.go` | Starting and stopping a binary (`StartExporter`, `LaunchExporter`, options such as `WithController`, `WithWatch`) |
| `client.go` | Requests to a running binary and waiting for metrics (`Get`, `Metrics`, `WaitForMetrics`, `WaitForInstances`, `WaitForInstanceNames`) |
| `run.go` | Running a binary to completion (`RunExporter`, `RunController`) |
| `controller.go` | Controller helpers (`StartController`, `PodIPURL`, the default annotations) |
| `config_builder.go` | Fluent builder for configuration files |
| `mock_logstash.go` | Mock Logstash HTTP API |
| `mock_kubernetes.go` | Mock Kubernetes API serving pods and services to the controller |
| `metrics.go` | Parsing and querying the metrics output |
| `eventually.go` | Polling helpers (`Eventually`, `Consistently`) |
| `paths.go` | Repository, fixture and binary paths, and `Run` for `TestMain` |

## Running Tests

### Using Makefile (Recommended)

```bash
# Build the binaries and run all e2e tests
make e2e

# Or run separately:
make e2e-prepare  # Build the binaries
make e2e-run      # Run the tests

# Clean e2e artifacts
make e2e-clean
```

### Using Go Test Directly

```bash
# First, build the binaries
make e2e-prepare

# Run all e2e tests
go test -v -parallel 4 ./test/e2e/...

# Run one area
go test -v ./test/e2e/controller

# Run a specific test
go test -v ./test/e2e/exporter -run TestSingleInstance

# Run with race detection (requires cgo); CI does this
GOFLAGS=-race make e2e-prepare
go test -v -race ./test/e2e/...

# Check for flakiness
go test ./test/e2e/... -count=20 -shuffle=on
```

**Note:** The binaries must be built using `make e2e-prepare` before running tests. Every test
package checks for them in `TestMain` and fails if one is missing.

### Snapshots

Snapshots are stored in `__snapshots__` next to the test that owns them. Update them after an
intended change with:

```bash
UPDATE_SNAPS=true go test ./test/e2e/exporter -run TestMetricsOutput
UPDATE_SNAPS=true go test ./test/e2e/contract -run TestPublicInterface
```

## Key Features

**Binary Execution**: Tests use pre-built binaries (via `make e2e-prepare`) ensuring they are always up-to-date. `StartExporter(..., WithController())` runs the controller binary.

**Exporter lifecycle**: `StartExporter` writes the config, picks a free port, starts the binary and waits until it serves HTTP. If another process takes the port first, it retries on a new one. The binary is stopped when the test ends, and its logs are printed only if the test failed. `LaunchExporter` only starts the process, for tests that control the port or the `-config` flag themselves.

**Mock Logstash**: Serves fixture data at `/` (node_info.json) and `/_node/stats` (node_stats.json). It records requests, and can return errors (`FailNext`, `SetStatusCode`), respond slowly (`SetDelay`) or serve other data (`SetResponse`). It is safe for concurrent use and closed automatically.

**Mock Kubernetes API**: Serves list and watch requests for pods and services, including the streaming watch list that client-go uses by default. Tests change the cluster with `ApplyPod`, `DeletePod`, `ApplyService` and `DeleteService`, and point the controller at it with `KubeConfig` (`StartController` does both). `WaitForWatch` waits until the controller watches a resource, so later changes arrive as watch events. Discovered pods have the instance name `namespace/name`; give them the pod IP `harness.PodIP` and an annotation URL from `mock.PodIPURL(t)` to reach a mock Logstash.

**Polling**: Use `exporter.WaitForMetrics`, `exporter.WaitForInstances`, `exporter.WaitForInstanceNames` or `harness.Eventually` instead of `time.Sleep`.

## Example Test

```go
package exporter

import (
    "testing"

    "github.com/kuskoman/logstash-exporter/test/e2e/harness"
)

func TestExample(t *testing.T) {
    t.Parallel()

    mockLogstash := harness.NewMockLogstashServer(t)
    exporter := harness.StartExporter(t, harness.NewConfigBuilder().AddInstance(mockLogstash.URL()))

    metrics := exporter.WaitForInstances(1)
    if !metrics.Has("logstash_info_build") {
        t.Error("expected logstash_info_build to be exported")
    }
}
```

See [docs/TESTING-STANDARDS.md](../../docs/TESTING-STANDARDS.md) for project conventions.
