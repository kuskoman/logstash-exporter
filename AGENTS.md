# AGENTS.md

Guidance for AI coding agents and human contributors working on logstash-exporter.
It complements [CONTRIBUTING.md](./CONTRIBUTING.md) and [docs/TESTING-STANDARDS.md](./docs/TESTING-STANDARDS.md).

> The roadmap below reflects the state of `master` in December 2026. Update it as items are done.

## Project overview

logstash-exporter exports Logstash metrics (node info and node stats APIs) to Prometheus.
There are two binaries:

- **exporter** (`cmd/exporter`): scrapes a static list of Logstash instances from the config file.
- **controller** (`cmd/controller`): runs in Kubernetes and discovers Logstash pods and services
  from annotations (`logstash-exporter.io/url`), then scrapes them.

Both share the same HTTP server (`/metrics`, `/healthcheck`, `/version`) and startup code.

## Branching and releases

| Branch   | Releases               | Status                                    |
| -------- | ---------------------- | ----------------------------------------- |
| `v1`     | `v1.x.y`               | Maintained until further notice           |
| `master` | `v2.x.y`, `v2.x.y-preN` | v2, currently in pre-release (`-preN`)   |

- Fixes that apply to both lines need a separate PR for each branch. Never merge `master` into `v1`.
- Until v2.0.0 is released, v2 is not stable: breaking changes to metrics, configuration and the
  Helm chart are allowed on `master`, but must be called out in the release notes. After v2.0.0
  they require a new major version.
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
- Configuration keys are snake_case (`http_timeout`, `tls_server_config`). Do not add deprecated
  aliases for renamed or removed keys: list them in the "Migration" section of `README.md` instead.
  After v2.0.0, renaming or removing a key is a breaking change.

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
- Renaming or removing a metric, or changing its type, after v2.0.0 is a breaking change.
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
- Work on one issue or roadmap item per branch. When the branch completes a roadmap item, mark it
  done (`- [x]`) in the roadmap below in the same branch, so the roadmap is always up to date.
  If the branch is already frozen for review, mark it in a separate docs branch instead.

## Supported versions

- **Logstash:** only the latest 9.x is officially supported and tested (see `docker-compose.yml`).
  `fixtures/` holds the API responses of that single version, captured from the docker-compose
  setup without edits. Replace them when the supported version changes instead of adding more.
- **Go:** the version in `go.mod`.
- **Kubernetes and Helm:** whatever the kind job in CI uses (Helm 4).

## Roadmap to a stable v2.0.0

v2 has been in pre-release since December 2023 (`v2.0.0-pre1` … `v2.0.0-pre11`). The goals below
are what remains before v2 can be recommended over v1.

### Blockers for v2.0.0

- [x] **Kubernetes controller is production-ready.** It is part of v2.0.0, so it needs:
  - [x] Unit tests for `internal/k8s_controller` (currently 0% coverage), e.g. with
        `k8s.io/client-go/kubernetes/fake`: pod and service add, update and delete, annotation
        parsing, `$(pod_ip)` substitution, namespace filtering, non-running pods.
  - [x] Investigate and fix #455 (annotated Logstash ignored).
  - [x] Keep the kind CI check (`scripts/verify_k8s_controller.sh`) green, and extend it to cover
        pod removal and service discovery.
  - [x] End-to-end tests of the controller binary against a mock Kubernetes API
        (`test/e2e/controller`), including hot reload.
  - [x] Decide what happens to the static `logstash.instances` defaults in controller mode, where
        the default `http://localhost:9600` instance is scraped as well.
- [x] **Build info is empty (#502).** `logstash_exporter_build_info` reads
      `github.com/prometheus/common/version`, but the build only sets `internal/config.Version` and
      `GitCommit`. Set the `prometheus/common/version` variables in the `Makefile` and
      `Dockerfile` ldflags, and add an e2e test that checks the labels.
- [x] **Chart and image versions are out of sync (#493).** The chart is published on every push
      to `master` (`publish-helm-chart.yml`), so chart 2.0.0 was released while no `v2.0.0` image
      exists. Publish the chart from release tags only, with `appVersion` matching the tag.
- [x] **End-to-end test of the controller in Kubernetes.** A test that deploys the controller into
      a kind cluster with multiple pods exposing Logstash or a Logstash mock, and checks discovery,
      scraping and removal in realistic scenarios (pods starting, restarting and being deleted,
      several namespaces, services). The `test-kubernetes-e2e` job in `go-application.yml` runs
      `test/e2e/cluster` in a three-node kind cluster, for now in the same cases as the other tests,
      and `create-release` waits for it.
- [ ] **Freeze the public interface.** Breaking changes are still allowed before v2.0.0, so this is
      the last chance to rename metrics, labels, config keys, chart values and chart resource names.
      Afterwards they are frozen until v3. `TestPublicInterface` in `test/e2e/contract` pins the
      flags, configuration keys, endpoints and metrics.
  - [x] Move the Go packages from `pkg/` to `internal/`: there is no Go API to freeze.
  - [x] Metric types: counters for totals, gauges for current values and info metrics.
  - [x] Configuration keys are snake_case. The deprecated `servers` key and the camelCase keys of
        the pre-releases were removed, and so were `kubernetes.scrape_interval` and
        `kubernetes.resources.*.annotation_prefix`, which had no effect.
  - [x] The exporter binary rejects `kubernetes.enabled: true` instead of scraping nothing.
  - [x] Unknown paths redirect to `/metrics`. This is intentional and stays.
  - [ ] Review the chart values and the chart resource names.
- [ ] **Release v2.0.0 (#519)**, update the README (remove "V2 is in beta") and the migration guide.
- [x] **Clarify the Grafana dashboard in the README.** The "Grafana Dashboard" section links a
      community dashboard built for v1 metrics. State that it is community-maintained and that v2
      has no official dashboard.

### Should do before or shortly after v2.0.0

- [x] **Organize the loose files in the repository root.** The guides moved to `docs/`
      (`HELM-DEPLOY.md`, `STANDALONE.md`, `TLS-CONFIGURATION.md`, `TESTING-STANDARDS.md`).
      `README.md`, `LICENSE`, `CONTRIBUTING.md`, `SECURITY.md`, `AGENTS.md`, `CLAUDE.md`,
      `config.example.yml`, the build and tool configuration and the Dockerfiles stay in the root,
      where GitHub, Docker and the tools expect them.

- [x] Verify that #447 (`Infinity` in node stats) is fixed on `master` and close it. All flow
      fields use `InfinityFloat` now.
- [x] `automountServiceAccountToken` option in the chart (#499).
- [x] Replace archived actions in the release jobs: `actions/create-release` and
      `actions/upload-release-asset` (for example with `softprops/action-gh-release`), and replace
      the deprecated `::set-output` in the prerelease step with `$GITHUB_OUTPUT`.
- [x] Replace the deprecated Elastic Logstash Helm chart (last version 8.5.1) in
      `.helm/logstash-integration-test-chart` with a plain Deployment.
- [x] Remove the `ndeloof/install-compose-action` legacy wrapper and use `docker compose`.
- [x] Replace the 8.15.2 fixtures in `fixtures/` with responses captured from Logstash 9.5.5.
- [x] Format the files `gofmt -l` reports and add a format check to the lint job.
- [x] Raise coverage in `internal/config` (56% → 100%), `internal/collector_manager` (65% → 90%) and
      `internal/fetcher/logstash_client` (67% → 95%). `internal/file_utils` (61%) only contains
      helpers for other tests, so its remaining lines (`t.Fatalf` branches) are not worth covering.

### Later

- [ ] Keep the discovered instances across a hot reload in controller mode. A reload restarts the
      controller with a new collector manager, so until the controller has listed the cluster again,
      scrapes can miss the discovered instances. Keeping one collector manager and only replacing
      the static instances would avoid the gap.
- [x] Export the plugin-level flow metrics (`worker_utilization`, `worker_millis_per_event`),
      see the TODO in `internal/collectors/nodestats/pipeline_subcollector.go`.
- [x] Export the per-pipeline settings that Logstash 9 reports in the node stats
      (`logstash_stats_pipeline_workers`, `logstash_stats_pipeline_batch_size`,
      `logstash_stats_pipeline_batch_delay`). The output plugins' `worker_millis_per_event` is
      covered by the plugin flow metrics.
- [ ] Export the per-pipeline batch statistics of Logstash 9 (`batch.byte_size`,
      `batch.event_count`). In `fixtures/node_stats.json` their `current` value is the string
      `"undefined"` and the averages are 0, which looks like batch metrics are not collected by
      default. Find out how Logstash enables them and treat `"undefined"` as missing before
      exporting them.
- [ ] Compatibility matrix of metrics across Logstash versions (#88).
- Not planned: support for Logstash 7, 8 and 9 at the same time. The design is recorded in
  [docs/design/multiple-logstash-versions.md](./docs/design/multiple-logstash-versions.md).
- [x] Clean up untagged images in the GitHub package registry (#302).
- [ ] `/healthcheck` only checks that Logstash answers with HTTP 200; consider also checking that
      the response is valid.
