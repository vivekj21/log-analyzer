#!/usr/bin/env bash
# Checks the masking-rules setting of the Helm chart by rendering it (no cluster needed). Part of `make ci`.
# Rules are kept in a Secret (a rule can be a customer name), mounted read-only, and passed with --mask-file,
# for the one-off Job and for the web service. Without rules nothing changes.
set -u
cd "$(dirname "$0")/.."
command -v helm >/dev/null || { echo "check-helm-masking: helm not installed, skipped"; exit 0; }
FAIL=0; fail() { echo "CHECK FAILED: $*"; FAIL=1; }
render() { helm template t deploy/helm/log-analyzer --set gemini.existingSecret=x "$@" 2>&1; }
VALS=$(mktemp); trap 'rm -f "$VALS"' EXIT
printf 'masking:\n  rules: |\n    text: Acme Corp\n    regex: CUST-[0-9]{6}\n' > "$VALS"
SRV="--set server.enabled=true --set server.namespaces={shop}"

# 1. Not set: no flag, no Secret, no volume.
for MODE in "" "$SRV"; do
  OUT=$(render $MODE)
  echo "$OUT" | grep -q -e "--mask-file" && fail "default${MODE:+ (server)}: --mask-file must not appear"
  echo "$OUT" | grep -q "t-masking"       && fail "default${MODE:+ (server)}: no masking Secret expected"
  echo "$OUT" | grep -q "la-masking"      && fail "default${MODE:+ (server)}: no masking volume expected"
done

# 2. Set: a Secret with the rules, mounted read-only, passed with --mask-file; Job and service.
for MODE in "" "$SRV"; do
  OUT=$(render $MODE -f "$VALS")
  W="rules${MODE:+ (server)}"
  echo "$OUT" | grep -q '^kind: Secret$'                                  || fail "$W: expected a Secret"
  echo "$OUT" | grep -q 'name: t-masking'                                 || fail "$W: the Secret must be named t-masking"
  echo "$OUT" | grep -q 'Acme Corp'                                       || fail "$W: the rules must be in the Secret"
  echo "$OUT" | grep -q -e '--mask-file=/var/run/secrets/la-masking/rules' || fail "$W: --mask-file must point at the mounted file"
  echo "$OUT" | grep -q 'mountPath: /var/run/secrets/la-masking'          || fail "$W: the rules must be mounted"
  echo "$OUT" | grep -A2 'name: masking' | grep -q 'readOnly: true'       || fail "$W: the rules must be mounted read-only"
  echo "$OUT" | grep -q 'secretName: t-masking'                           || fail "$W: the volume must use the Secret"
done

# 3. A Secret you made yourself: used as it is, none created.
OUT=$(render --set masking.existingSecret=mine)
echo "$OUT" | grep -q 'secretName: mine'           || fail "existingSecret: the volume must use the Secret you named"
echo "$OUT" | grep -q 't-masking'                  && fail "existingSecret: no Secret must be created"
echo "$OUT" | grep -q -e '--mask-file='            || fail "existingSecret: --mask-file must be set"

# 4. Both: refused.
if helm template t deploy/helm/log-analyzer --set gemini.existingSecret=x --set masking.existingSecret=mine -f "$VALS" >/dev/null 2>&1; then
  fail "masking.rules together with masking.existingSecret must be refused"
fi

[ "$FAIL" = 0 ] && echo "check-helm-masking: OK (rules in a Secret, mounted read-only, --mask-file for the Job and the service; nothing changes without rules)" || exit 1
