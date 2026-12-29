#!/usr/bin/env bash
set -eu
source "$(dirname "$0")/k3d-faults.sh"

pending='config-demo Error Error <none>
image-demo <none> <none> ContainerCreating
oom-demo <none> <none> ContainerCreating'
ready='config-demo <none> Error CrashLoopBackOff
image-demo <none> <none> ImagePullBackOff
oom-demo <none> OOMKilled CrashLoopBackOff'

reject() {
  if demo_faults_ready <<<"$1"; then
    echo "Accepted incomplete demo setup: $1" >&2
    exit 1
  fi
}
reject ""
reject "$pending"
reject "${ready/OOMKilled/Error}"
reject "${ready/config-demo/other}"
reject "${ready/ImagePullBackOff/ContainerCreating}"
demo_faults_ready <<<"$ready"
demo_faults_ready <<'ROWS'
oom-demo OOMKilled <none> <none>
image-demo <none> <none> ErrImagePull
config-demo Error <none> <none>
ROWS

# Exercise polling without a cluster or real delays.
attempt=0
sleep() { attempt=$((attempt + 1)); }
kubectl() {
  case "$attempt" in
    0) return 1 ;;
    1) echo "$pending" ;;
    *) echo "$ready" ;;
  esac
}
wait_for_demo_faults 10 >/dev/null
test "$attempt" = 2
if wait_for_demo_faults 0 2>/dev/null; then exit 1; fi
