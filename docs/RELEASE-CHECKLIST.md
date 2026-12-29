# 0.4.0 release checklist

Review baseline is e9adbaf. Repeat automated checks on the exact candidate.
Record results against its SHA in GitHub Actions and the release report.

- [x] Local formatting, vet, build, sample-backed unit and race suites and
  eight recorded attack replays passed on the baseline. Replay cannot measure live model drift.
- [x] Local reachable Go vulnerability scan and race test of the updated service passed.
- [x] Reviewed UID 10001, read-only Helm root, writable temporary storage,
  dropped capabilities, seccomp and no privilege escalation. Default Roles
  allow reads within selected namespaces. No Secret reads or writes.
  Review optional ConfigMap access separately. Cluster-wide RBAC widens all
  namespaced reads. Node reads also need policy consent.
- [x] Prior 0.3.0 macOS amd64 archive passed SHA-256 and GitHub attestation checks.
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
