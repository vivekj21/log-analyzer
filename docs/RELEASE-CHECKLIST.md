# 0.5.0 release checklist

The feature baseline is 20d4f74. Record results against the exact candidate
SHA in GitHub Actions and the release report.

- [ ] Match the Makefile, chart version, appVersion, default image tag and
  Helm smoke test image to 0.5.0.
- [ ] Run the [offline rescoring example](../accuracy/README.md#rescore-saved-cluster-reports-offline)
  twice into separate directories. Compare the JSON and Markdown and check
  the single synthetic fail-to-pass transition.
- [ ] Review the [probe and evaluation limitations](../CHANGELOG.md#050).
- [ ] Confirm UID 10001, read-only root, writable temporary storage, dropped
  capabilities, seccomp and no privilege escalation. Check namespace scope,
  optional ConfigMap access and node policy. Verify no Secret reads or writes.
- [ ] Require green candidate CI including Helm lint, RBAC and masking checks,
  restricted Docker startup, five archive checks, portability, race and replay.
  Require main k3d e2e before tagging.
- [ ] Stop on scanner errors. For a reachable finding inspect the call path,
  update the affected dependency or Go toolchain and Docker builder as needed,
  then rerun CI. Go scanning excludes Alpine packages and external tools.
  Review image package advisories against the release SBOM.
- [ ] Follow [release steps](RELEASING.md). Check all five archives and SBOMs,
  verify [checksums, signature and provenance](INSTALL.md#verify-a-download)
  against the intended tag and SHA. Verify image signature, digest, attestation
  and startup on both architectures. Publication jobs can fail independently.
  If incomplete, warn users and fix forward with a new version. Never move a tag.
- [ ] Before production, test TLS, token handling, denied cross-namespace reads,
  masking with synthetic data, overload retries and restart recovery in staging.
  Confirm ratings volume access and report export. See [operations](PRODUCTION.md).
