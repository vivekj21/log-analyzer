# Sourced by k3d-e2e.sh. Match each fault to its own single-container demo.
demo_faults_ready() {
  awk '
    $1 == "oom-demo" && ($2 == "OOMKilled" || $3 == "OOMKilled") { oom = 1 }
    $1 == "config-demo" && ($2 == "Error" || $3 == "Error") { config = 1 }
    $1 == "image-demo" && ($4 == "ErrImagePull" || $4 == "ImagePullBackOff") { image = 1 }
    END { exit !(oom && config && image) }
  '
}

wait_for_demo_faults() {
  local deadline=$((SECONDS + $1)) snapshot
  local columns='APP:.metadata.labels.app,CURRENT:.status.containerStatuses[0].state.terminated.reason,LAST:.status.containerStatuses[0].lastState.terminated.reason,WAITING:.status.containerStatuses[0].state.waiting.reason'
  while (( SECONDS < deadline )); do
    if snapshot=$(kubectl get pods -n la-demo --request-timeout=10s --no-headers -o "custom-columns=$columns") &&
       demo_faults_ready <<<"$snapshot"; then
      echo "$snapshot"
      return 0
    fi
    sleep 3
  done
  echo "E2E setup timed out after ${1}s waiting for oom-demo OOMKilled, config-demo Error and image-demo pull failure" >&2
  kubectl get pods -n la-demo --request-timeout=10s -o wide >&2
  kubectl get events -n la-demo --request-timeout=10s --sort-by=.metadata.creationTimestamp >&2
  return 1
}
