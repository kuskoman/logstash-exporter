// Package contract pins the public interface of v2 (flags, configuration
// keys, endpoints and metrics) and checks that the documentation matches it.
package contract

import (
	"testing"

	"github.com/kuskoman/logstash-exporter/test/e2e/harness"
)

func TestMain(m *testing.M) {
	harness.Run(m)
}
