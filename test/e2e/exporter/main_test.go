// Package exporter contains end-to-end tests of the exporter binary: it runs
// the binary built by `make e2e-prepare` against mock Logstash servers.
package exporter

import (
	"testing"

	"github.com/kuskoman/logstash-exporter/test/e2e/harness"
)

func TestMain(m *testing.M) {
	harness.Run(m)
}
