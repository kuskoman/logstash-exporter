// Package controller contains end-to-end tests of the Kubernetes controller
// binary.
//
// The tests run the controller binary against a mock Kubernetes API, so
// they cover discovery from the outside: annotations in, scraped instances
// out. The kind job in CI checks the same in a real cluster.
package controller

import (
	"testing"

	"github.com/kuskoman/logstash-exporter/test/e2e/harness"
)

func TestMain(m *testing.M) {
	harness.Run(m)
}
