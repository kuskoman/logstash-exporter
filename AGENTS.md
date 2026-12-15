# AGENTS.md

Guidance for AI coding agents and human contributors working on logstash-exporter.
It complements [CONTRIBUTING.md](./CONTRIBUTING.md) and [docs/TESTING-STANDARDS.md](./docs/TESTING-STANDARDS.md).

## Project overview

logstash-exporter exports Logstash metrics (node info and node stats APIs) to Prometheus.
There are two binaries:

- **exporter** (`cmd/exporter`): scrapes a static list of Logstash instances from the config file.
- **controller** (`cmd/controller`): runs in Kubernetes and discovers Logstash pods and services
  from annotations (`logstash-exporter.io/url`), then scrapes them.

Both share the same HTTP server (`/metrics`, `/healthcheck`, `/version`) and startup code.

## Branching and releases

| Branch   | Releases | Status                          |
| -------- | -------- | ------------------------------- |
| `v1`     | `v1.x.y` | Maintained until further notice |
| `master` | `v2.x.y` | Current major version           |

- Fixes that apply to both lines need a separate PR for each branch. Never merge `master` into `v1`.
- v2 is stable. Breaking changes to the public interface (see below) require a new major version.
- Releases are created with `./scripts/release_tag.sh` on the release branch. It bumps the chart
  version, regenerates the chart README, commits and tags. It does not push.
- Pushing a tag runs the release jobs in `.github/workflows/go-application.yml`: binaries, Docker
  images (Docker Hub and ghcr.io), and a GitHub release whose notes come from
  `./scripts/create_release_notes.sh`.
- Both scripts only consider tags of the same major version (`v1.*` on `v1`, `v2.*` on `master`),
  because `master` still contains the old v1 tags.
- Scripts in `scripts/` must work with the bash 3.2 and BSD tools shipped with macOS
  (no `sed -i` without a suffix, no `\s` in sed, no associative arrays).

## Repository layout

| Path | Contents |
| ---- | -------- |
| `cmd/exporter`, `cmd/controller` | Entry points |
| `internal/startup_manager` | Lifecycle: config loading, hot reload, server start and graceful shutdown |
| `internal/file_watcher` | Config file watching for `-watch` (debounced, handles renames and ConfigMap symlink swaps) |
| `internal/collectors` | Prometheus collectors for node info and node stats |
| `internal/fetcher` | Logstash API client and response types |
| `internal/k8s_controller` | Kubernetes discovery for the controller |
| `internal/server` | HTTP server and endpoints |
| `internal/config`, `internal/tls`, `internal/collector_manager` | Configuration, TLS and auth, collector orchestration |
| `chart/` | Helm chart, with unit tests in `chart/tests` |
| `.helm/logstash-integration-test-chart` | Chart used by the kind integration test in CI |
| `test/e2e` | End-to-end tests that run the real binaries: `harness/` (shared helpers and mocks), `exporter/`, `controller/`, `contract/` (public interface), `cluster/` (controller in a real cluster) |
| `docs/` | Deployment, TLS and testing guides |
| `fixtures/` | Logstash API responses and TLS certificates used by tests |
| `scripts/` | Release, README and verification scripts |
| `docs/design/` | Design notes for changes that are not implemented yet |

All Go packages are under `internal/`. The module path has no `/v2` suffix, so Go cannot import
the module at a `v2.x.y` tag anyway, and the exporter is not meant to be used as a library. The
public interface of v2 is what users run and scrape: the command-line flags, the configuration
file, the HTTP endpoints, the metrics, the Kubernetes annotations and the Helm chart values.
`TestPublicInterface` in `test/e2e/contract` pins the flags, configuration keys,
endpoints and metrics in a snapshot, so any change to them shows up as a snapshot diff in review.

## Commands

| Task | Command |
| ---- | ------- |
| Unit tests | `make test` (uses `-race`, which needs cgo) or `go test ./...` without e2e |
| E2E tests | `make e2e` (builds `test/e2e/bin/logstash-exporter-e2e` first) |
| E2E with race detector, as in CI | `GOFLAGS=-race make e2e-prepare && go test -race -shuffle=on ./test/e2e/...` |
| Lint | `golangci-lint run ./...` (v2, CI uses `latest`) |
| Helm unit tests | `make helm-test` (plugin: `helm plugin install https://github.com/helm-unittest/helm-unittest --verify=false`) |
| Helm README and schema | `make install-helm-readme` once, then `make helm-readme` |
| Makefile section of the README | `make update-readme-descriptions` |
| Update unit test snapshots | `make update-snapshots` |
| Update the e2e metrics snapshot | `UPDATE_SNAPS=true go test ./test/e2e/exporter -run TestMetricsOutput` |
| Update the public interface snapshot | `UPDATE_SNAPS=true go test ./test/e2e/contract -run TestPublicInterface` |
| Controller in a kind cluster | CI only: the `test-kubernetes-e2e` job in `go-application.yml` |
| Full local stack (Logstash, Elasticsearch, Prometheus, Grafana) | `make wait-for-compose`, then `CI=true make verify-metrics` |

CI fails if `go mod tidy`, `make helm-readme` or `make update-readme-descriptions` would change a file.

## Development practices

### Go code

- Follow the existing style. Return errors instead of panicking, wrap them with context, and log
  with `log/slog`.
- Inject dependencies through small interfaces or factory functions so that tests can replace them.
  `StartupManager` is the reference: config source, server factory and Prometheus registerer are injected.
- Avoid package-level side effects and global state. Register collectors through an injected
  `prometheus.Registerer`. The default registry is only used in production wiring.
- Keep behaviour for existing users: config keys that are removed must still load (unknown keys are ignored).
- Configuration keys are snake_case (`http_timeout`, `tls_server_config`). Renaming or removing a
  key is a breaking change.

### Tests

- Tests must exercise the real code. Do not copy production methods into test helpers or test a
  reimplementation of the logic. Mock the dependencies instead.
- When fixing a bug, add a test that fails without the fix and check that it does.
- Use `t.Parallel()` and per-test state (temporary directories, free ports via `127.0.0.1:0`,
  private Prometheus registries). Never bind fixed ports such as 9198 in tests.
- In e2e tests, poll with `Eventually` or `exporter.WaitForMetrics` instead of `time.Sleep`.
  Use the helpers in `test/e2e/harness` (`StartExporter`, `NewMockLogstashServer`, `ConfigBuilder`)
  and put new tests in the package of the binary or area they cover.
- Tests should pass with `-race -count=5 -shuffle=on`. CI runs a nightly flakiness check.
- Helm unit tests assert exact rendered values with `equal` (not only `isKind`), and use full
  YAML blocks instead of regexes for multi-line values.
- Kubernetes behaviour is tested in CI, not on local clusters. `go-application.yml` checks the chart
  in kind (`test-helm-integration`) and runs `test/e2e/cluster` against two installed controllers
  (`test-kubernetes-e2e`), like the other tests. The cluster tests are skipped unless
  `E2E_CLUSTER=true`, so the e2e suite does not need a cluster.

### Metrics

- Adding, renaming or removing a metric changes what users scrape. Update
  `scripts/snapshots/metric_names.txt`, the metrics table in `README.md`, the e2e metrics
  snapshot and the public interface snapshot, and mention it in the release notes.
  `TestDocumentation` in `test/e2e/contract` fails when the README table or `metric_names.txt` do not
  match the exported metrics.
- Renaming or removing a metric, or changing its type, is a breaking change.
- Use a counter for totals that Logstash reports since it started (events, durations in
  milliseconds, failures), and a gauge for current values, rates and info metrics (a constant `1`
  with the information in labels). The metric types are pinned in the public interface snapshot.
- There is no official Grafana dashboard for v2. Community dashboards are welcome, but metric
  changes do not need to keep any dashboard in sync.

### Helm chart

- After changing `chart/values.yaml`, regenerate `chart/README.md` and `chart/schema.json` with
  `make helm-readme`, and add tests in `chart/tests`.
- Chart values are camelCase, as usual for Helm, while the exporter configuration is snake_case.
  `logstash-exporter.kubernetesConfig` in `chart/templates/_helpers.tpl` renames the
  `logstash.kubernetes` values; add a new Kubernetes setting with two words to its mapping.
- Changes that affect existing installations (resource names, defaults) must be called out in the
  release notes.

### Commits and pull requests

- Small, focused commits with a message that explains the problem and the reason for the change.
- One logical change per commit: production fixes, their tests, and refactors in separate commits
  where practical.
- Work on one issue per branch.

## Supported versions

- **Logstash:** only the latest 9.x is officially supported and tested (see `docker-compose.yml`).
  `fixtures/` holds the API responses of that single version, captured from the docker-compose
  setup without edits. Replace them when the supported version changes instead of adding more.
- **Go:** the version in `go.mod`.
- **Kubernetes and Helm:** whatever the kind job in CI uses (Helm 4).
- Supporting several Logstash major versions at the same time is not planned. The design is recorded
  in [docs/design/multiple-logstash-versions.md](./docs/design/multiple-logstash-versions.md).
