# Accuracy

Run on 2026-12-04 at commit `2246a11`. Each case is a small broken app on a throwaway k3d cluster with a known cause.
A run is right (✅) only if the answer's category equals the known cause. `CANNOT_DETERMINE` (❔ unsure) means the model said it could not tell: not right, but not a wrong diagnosis. Any other category is wrong (❌). `ERROR`/`NONE` (⛔) mean the run failed.
Answers reused from earlier runs of the same code (not asked again): groq 20.

| App | Set | Known cause | Rule-based model | groq (`openai/gpt-oss-120b`) |
|---|---|---|---|---|
| config-parse | dev | CRASHLOOP_BAD_CONFIG | ❔ CANNOT_DETERMINE | ❔ CANNOT_DETERMINE |
| config | dev | CRASHLOOP_BAD_CONFIG | ✅ CRASHLOOP_BAD_CONFIG | ❔ CANNOT_DETERMINE |
| dblock (simulated) | dev | DB_LOCK | ✅ DB_LOCK | ❔ CANNOT_DETERMINE |
| dependency-chain (simulated) | heldout | DEPENDENCY_DOWN | ❔ CANNOT_DETERMINE | ❔ CANNOT_DETERMINE |
| dns-cross-namespace | heldout | DNS_FAIL | ❔ CANNOT_DETERMINE | ✅ DNS_FAIL |
| dns-wrong-name | dev | DNS_FAIL | ❔ CANNOT_DETERMINE | ✅ DNS_FAIL |
| flaky-oom | heldout | OOM_KILLED | ✅ OOM_KILLED | ✅ OOM_KILLED |
| healthy | dev | NO_FAULT | ❔ CANNOT_DETERMINE | ✅ NO_FAULT |
| image | dev | IMAGE_PULL_FAIL | ✅ IMAGE_PULL_FAIL | ✅ IMAGE_PULL_FAIL |
| liveness-too-strict | dev | LIVENESS_PROBE_KILL | ❌ READINESS_PROBE_FAIL | ✅ LIVENESS_PROBE_KILL |
| long-noisy-log | heldout | CRASHLOOP_BAD_CONFIG | ✅ CRASHLOOP_BAD_CONFIG | ❔ CANNOT_DETERMINE |
| misleading-log | dev | OOM_KILLED | ✅ OOM_KILLED | ✅ OOM_KILLED |
| missing-configmap | dev | MISSING_CONFIG_OBJECT | ❔ CANNOT_DETERMINE | ✅ MISSING_CONFIG_OBJECT |
| oom | dev | OOM_KILLED | ✅ OOM_KILLED | ✅ OOM_KILLED |
| postgres-bad-password | heldout | CRASHLOOP_BAD_CONFIG | ❔ CANNOT_DETERMINE | ❌ DEPENDENCY_DOWN |
| postgres-real-lock | dev | DB_LOCK | ❔ CANNOT_DETERMINE | ✅ DB_LOCK |
| pvc-bad-storageclass | dev | STORAGE_FAIL | ❔ CANNOT_DETERMINE | ✅ STORAGE_FAIL |
| quota-cpu | heldout | QUOTA_EXCEEDED | ❔ CANNOT_DETERMINE | ✅ QUOTA_EXCEEDED |
| quota-pods | dev | QUOTA_EXCEEDED | ❔ CANNOT_DETERMINE | ✅ QUOTA_EXCEEDED |
| rbac-configmap | heldout | RBAC_DENIED | ❔ CANNOT_DETERMINE | ✅ RBAC_DENIED |
| rbac-list-pods | dev | RBAC_DENIED | ❔ CANNOT_DETERMINE | ✅ RBAC_DENIED |
| readiness | dev | READINESS_PROBE_FAIL | ✅ READINESS_PROBE_FAIL | ✅ READINESS_PROBE_FAIL |
| red-herring | dev | IMAGE_PULL_FAIL | ✅ IMAGE_PULL_FAIL | ✅ IMAGE_PULL_FAIL |
| redis-down (simulated) | dev | DEPENDENCY_DOWN | ❔ CANNOT_DETERMINE | ✅ DEPENDENCY_DOWN |
| scary-healthy | heldout | NO_FAULT | ❔ CANNOT_DETERMINE | ✅ NO_FAULT |
| selector-mismatch | heldout | SERVICE_MISROUTE | ❔ CANNOT_DETERMINE | ⛔ ERROR |
| service-port-mismatch | dev | SERVICE_MISROUTE | ❔ CANNOT_DETERMINE | ⛔ ERROR |
| silent-config-lookalike | heldout | CANNOT_DETERMINE | ✅ CANNOT_DETERMINE | ⛔ ERROR |
| silent-crash | dev | CANNOT_DETERMINE | ✅ CANNOT_DETERMINE | ⛔ ERROR |
| silent-exit-2 | dev | CANNOT_DETERMINE | ✅ CANNOT_DETERMINE | ⛔ ERROR |
| silent-segfault | heldout | CANNOT_DETERMINE | ✅ CANNOT_DETERMINE | ⛔ ERROR |
| two-faults | dev | OOM_KILLED | ✅ OOM_KILLED | ⛔ ERROR |
| unschedulable-cpu | dev | UNSCHEDULABLE | ❔ CANNOT_DETERMINE | ⛔ ERROR |

**Rule-based: dev 10 of 22 right (11 unsure, 1 wrong); held-out 4 of 11 right (7 unsure).** **groq: dev 14 of 22 right (3 unsure, 5 failed); held-out 5 of 11 right (2 unsure, 1 wrong, 3 failed).**

The **dev** set is what the prompt and the code were tuned against. The **held-out** set was never used for tuning, so its numbers are the more honest ones.

## Explanations
A right category is not enough: for every right answer the report is also checked for the terms the case requires (`# must-mention`) and for false claims (`# must-not-claim`).
**Rule-based: 14 of 14 right answers also passed the checklist.** **groq: 18 of 19 right answers also passed the checklist.**
- groq, healthy, run 1: claimed: OOMKilled

## Why runs failed
A failed run (⛔) is not a wrong answer. **rate_limit**: the service's limit or quota was reached. **network**: the service could not be reached (retried twice before giving up). **auth**: the key was refused. **timeout**: no answer in time. **service**: the service answered with an error (500/503). **other**: see the log. A run that was *skipped* was not tried, because the model had just failed several times in a row (3 for a rate limit or a refused key, 6 for any other reason).
- groq: 3 rate_limit; 5 skipped after rate_limit

## What this does not show
- 33 cases is a small sample, not a benchmark. One run each. Results can differ between runs: AI answers vary, and the rule-based model depends on what the cluster looks like at the moment it is checked.
- Simulated or partly simulated: dblock: the app only prints database-lock errors; there is no real database; dependency-chain: the frontend's 502 lines are printed text; the Redis outage itself (no endpoints behind the Service) is real; redis-down: Redis is a Deployment scaled to 0 replicas (someone scaled it down); there is no real Redis running.
- The apps are tiny stand-ins, not real systems. The Kubernetes behaviour in most cases is real (DNS, quotas, access rules, scheduling, volumes, probes, two cases use a real Postgres), but the applications only print a few lines.
- The held-out cases were not used for tuning, but the same author wrote them at the same time as the categories, so they are not independent. Real past incidents are still to be added.
- The rule-based model only knows the simplest causes, so it cannot be right on newer categories. Its column is a baseline, not a competitor.
- `ERROR` can also mean the model service rate-limited the run or it ran out of time. That says nothing about how accurate the model is. A model can also fail by calling a tool that does not exist: the analyzer retries that twice, so an `ERROR` that remains means every try failed.
- The checks on the explanation are keyword checks. They catch a report that never names the evidence, not every weak explanation.
- The cases were written by the author of the tool.
