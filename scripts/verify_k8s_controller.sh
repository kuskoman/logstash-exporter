#!/usr/bin/env bash

# Verifies the exporter running in Kubernetes controller mode in a real
# cluster. The controller must:
#
#   1. discover an annotated Logstash pod and export its metrics,
#   2. discover a Service once it gets the URL annotation, and forget it
#      when the annotation is removed,
#   3. forget a deleted pod and discover the pod that replaces it.
#
# It expects the Logstash Deployment and Service of
# .helm/logstash-integration-test-chart in the current namespace, and the
# controller installed with service discovery enabled. It changes the
# cluster: it annotates the Service and deletes the Logstash pod.
#
# Usage: verify_k8s_controller.sh <controller service name> [timeout seconds]

set -euo pipefail

service_name="${1:?usage: $0 <controller service name> [timeout seconds]}"
timeout_seconds="${2:-300}"
annotation="logstash-exporter.io/url"
logstash_service="logstash"
local_port=19198

kubectl port-forward "service/$service_name" "$local_port:9198" >/dev/null 2>&1 &
port_forward_pid=$!
trap 'kill "$port_forward_pid" 2>/dev/null || true' EXIT

metrics=""

fetch_metrics() {
    metrics=$(curl -sf "http://127.0.0.1:$local_port/metrics" || true)
}

# is_up <instance>: logstash_info_up is 1 for the instance
is_up() {
    grep -Eq "^logstash_info_up\\{hostname=\"[^\"]*\",instance_name=\"$1\"\\} 1$" <<<"$metrics"
}

# is_scraped <instance>: the instance appears in any metric
is_scraped() {
    grep -q "instance_name=\"$1\"" <<<"$metrics"
}

is_not_scraped() {
    ! is_scraped "$1"
}

# annotated_pods: running, annotated pods that are not being deleted, as
# namespace/name
annotated_pods() {
    kubectl get pods -o json |
        jq -r --arg annotation "$annotation" '.items[]
            | select(.metadata.annotations[$annotation] != null)
            | select(.status.phase == "Running" and .metadata.deletionTimestamp == null)
            | "\(.metadata.namespace)/\(.metadata.name)"'
}

# wait_until <description> <command> [args...]: fetches the metrics until
# the command succeeds, and exits with an error after the timeout
wait_until() {
    local description="$1"
    shift
    local deadline=$((SECONDS + timeout_seconds))

    while [ "$SECONDS" -lt "$deadline" ]; do
        fetch_metrics
        if "$@"; then
            echo "OK: $description"
            return 0
        fi
        sleep 5
    done

    echo "FAILED: $description within ${timeout_seconds}s"
    echo "Last logstash_info_up values:"
    grep -E "^logstash_info_up" <<<"$metrics" || echo "(none)"
    exit 1
}

echo "--- Pod discovery"
logstash_pod=$(annotated_pods | head -n 1 || true)
if [ -z "$logstash_pod" ]; then
    echo "No running pod with the $annotation annotation found"
    exit 1
fi
wait_until "discovers the annotated pod $logstash_pod" is_up "$logstash_pod"

echo "--- Service discovery"
namespace="${logstash_pod%%/*}"
service_instance="$namespace/$logstash_service"
kubectl annotate --overwrite service "$logstash_service" "$annotation=http://$logstash_service.$namespace.svc:9600"
wait_until "discovers the annotated service $service_instance" is_up "$service_instance"

kubectl annotate service "$logstash_service" "$annotation-"
wait_until "forgets $service_instance after its annotation is removed" is_not_scraped "$service_instance"

echo "--- Pod replacement"
kubectl delete pod "${logstash_pod#*/}" --wait=false
wait_until "forgets the deleted pod $logstash_pod" is_not_scraped "$logstash_pod"

new_pod=""
replacement_is_up() {
    new_pod=$(annotated_pods | grep -vx "$logstash_pod" | head -n 1 || true)
    [ -n "$new_pod" ] && is_up "$new_pod"
}
wait_until "discovers the replacement pod" replacement_is_up
echo "Replacement pod: $new_pod"

echo "--- Exported instances"
grep -E "^logstash_info_up" <<<"$metrics"
