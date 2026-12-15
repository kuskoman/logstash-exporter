// Package cluster tests the Kubernetes controller in a real cluster: it
// deploys mock Logstash pods and services, changes them the way users and
// Kubernetes do, and checks which instances the installed controllers scrape.
//
// The tests need a cluster with two controllers installed from the Helm
// chart, which the test-kubernetes-e2e job in go-application.yml sets up in
// kind. They are skipped unless E2E_CLUSTER=true, so `go test ./...` does not
// need a cluster. The settings are read from environment variables, see
// clusterConfig.
package cluster

import (
	"fmt"
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv("E2E_CLUSTER") != "true" {
		fmt.Println("skipping the cluster tests: set E2E_CLUSTER=true to run them against the current kubectl context")
		os.Exit(0)
	}
	os.Exit(m.Run())
}
