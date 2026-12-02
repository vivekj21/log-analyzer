# Laya probe

Date: 2026-12-02 06:00 UTC. Laya checkpoint asked for: typed-decisions (revision 44240c3b14f06c5559c20adeb61eb6aa89fa2007). Server: http://127.0.0.1:8000.
Category descriptions: scripts/laya-categories.json, fingerprint 1a5e74b55c5d (the same definitions the AI models are given, unchanged).
Way of asking used for the numbers below: **default** (Laya's own limits). Chosen automatically on the dev cases only (ties go to default), so the held-out numbers are not tuned.

## Answers, case by case

| case | set | true cause | rule-based | Laya | Laya sure |  |
|---|---|---|---|---|---|---|
| config | dev | CRASHLOOP_BAD_CONFIG | CRASHLOOP_BAD_CONFIG | CRASHLOOP_BAD_CONFIG | 19% | right, read only part of the text |
| config-parse | dev | CRASHLOOP_BAD_CONFIG | CANNOT_DETERMINE | SERVICE_MISROUTE | 14% | WRONG, read only part of the text |
| dblock | dev | DB_LOCK | DB_LOCK | SERVICE_MISROUTE | 15% | WRONG, read only part of the text |
| dns-wrong-name | dev | DNS_FAIL | CANNOT_DETERMINE | DEPENDENCY_DOWN | 14% | WRONG, read only part of the text |
| healthy | dev | NO_FAULT | CANNOT_DETERMINE | NO_FAULT | 26% | right, read only part of the text |
| image | dev | IMAGE_PULL_FAIL | IMAGE_PULL_FAIL | READINESS_PROBE_FAIL | 15% | WRONG |
| liveness-too-strict | dev | LIVENESS_PROBE_KILL | READINESS_PROBE_FAIL | LIVENESS_PROBE_KILL | 22% | right |
| misleading-log | dev | OOM_KILLED | DB_LOCK | DB_LOCK | 16% | WRONG, read only part of the text |
| missing-configmap | dev | MISSING_CONFIG_OBJECT | CANNOT_DETERMINE | CRASHLOOP_BAD_CONFIG | 12% | WRONG, read only part of the text |
| oom | dev | OOM_KILLED | CANNOT_DETERMINE | LIVENESS_PROBE_KILL | 20% | WRONG, read only part of the text |
| postgres-real-lock | dev | DB_LOCK | CANNOT_DETERMINE | DB_LOCK | 26% | right, read only part of the text |
| pvc-bad-storageclass | dev | STORAGE_FAIL | CANNOT_DETERMINE | READINESS_PROBE_FAIL | 16% | WRONG |
| quota-pods | dev | QUOTA_EXCEEDED | CANNOT_DETERMINE | QUOTA_EXCEEDED | 12% | right, read only part of the text |
| rbac-list-pods | dev | RBAC_DENIED | CANNOT_DETERMINE | NO_FAULT | 20% | WRONG |
| readiness | dev | READINESS_PROBE_FAIL | READINESS_PROBE_FAIL | READINESS_PROBE_FAIL | 28% | right |
| red-herring | dev | IMAGE_PULL_FAIL | IMAGE_PULL_FAIL | DEPENDENCY_DOWN | 13% | WRONG, read only part of the text |
| redis-down | dev | DEPENDENCY_DOWN | CANNOT_DETERMINE | DEPENDENCY_DOWN | 14% | right, read only part of the text |
| service-port-mismatch | dev | SERVICE_MISROUTE | CANNOT_DETERMINE | NO_FAULT | 13% | WRONG, read only part of the text |
| silent-crash | dev | CANNOT_DETERMINE | CANNOT_DETERMINE | LIVENESS_PROBE_KILL | 14% | WRONG, read only part of the text |
| silent-exit-2 | dev | CANNOT_DETERMINE | CANNOT_DETERMINE | CRASHLOOP_BAD_CONFIG | 15% | WRONG, read only part of the text |
| two-faults | dev | OOM_KILLED | CANNOT_DETERMINE | READINESS_PROBE_FAIL | 17% | WRONG, read only part of the text |
| unschedulable-cpu | dev | UNSCHEDULABLE | CANNOT_DETERMINE | UNSCHEDULABLE | 23% | right |
| dependency-chain | heldout | DEPENDENCY_DOWN | CANNOT_DETERMINE | SERVICE_MISROUTE | 15% | WRONG, read only part of the text |
| dns-cross-namespace | heldout | DNS_FAIL | CANNOT_DETERMINE | DEPENDENCY_DOWN | 14% | WRONG, read only part of the text |
| flaky-oom | heldout | OOM_KILLED | CANNOT_DETERMINE | READINESS_PROBE_FAIL | 19% | WRONG, read only part of the text |
| long-noisy-log | heldout | CRASHLOOP_BAD_CONFIG | CANNOT_DETERMINE | READINESS_PROBE_FAIL | 19% | WRONG, read only part of the text |
| postgres-bad-password | heldout | CRASHLOOP_BAD_CONFIG | CANNOT_DETERMINE | IMAGE_PULL_FAIL | 18% | WRONG |
| quota-cpu | heldout | QUOTA_EXCEEDED | CANNOT_DETERMINE | QUOTA_EXCEEDED | 25% | right, read only part of the text |
| rbac-configmap | heldout | RBAC_DENIED | CANNOT_DETERMINE | READINESS_PROBE_FAIL | 15% | WRONG, read only part of the text |
| scary-healthy | heldout | NO_FAULT | CANNOT_DETERMINE | SERVICE_MISROUTE | 13% | WRONG |
| selector-mismatch | heldout | SERVICE_MISROUTE | CANNOT_DETERMINE | NO_FAULT | 18% | WRONG |
| silent-config-lookalike | heldout | CANNOT_DETERMINE | CANNOT_DETERMINE | CRASHLOOP_BAD_CONFIG | 12% | WRONG, read only part of the text |
| silent-segfault | heldout | CANNOT_DETERMINE | CANNOT_DETERMINE | LIVENESS_PROBE_KILL | 18% | WRONG, read only part of the text |

## Numbers

- all cases: Laya 9/33 = 27%, rule-based 9/33 = 27%, always guessing the most common cause 4/33 = 12%
- dev cases (used to choose the way of asking): Laya 8/22 = 36%, rule-based 7/22 = 32%, always guessing the most common cause 3/22 = 14%
- held-out cases (never used to choose anything): Laya 1/11 = 9%, rule-based 2/11 = 18%, always guessing the most common cause 2/11 = 18%
- Laya and the rule-based mode together: both right 2, only Laya right 7, only rule-based right 7, both wrong 17
- They gave the same answer in 3/33 = 9%; that answer was right in 2/3 = 67%
- When Laya was sure (80% or more): right in n/a
- When Laya was fairly sure (50% to 80%): right in n/a
- When Laya was unsure (under 50%): right in 9/33 = 27%
- 24 cases were longer than Laya's reading window, so it saw only part of the text
- Time per answer: median 4353 ms, longest 5546 ms
- Sample size: 11 held-out cases, so one case moves a held-out percentage by about 9 points
- For comparison, the way of asking that was not chosen (wide): 5/33 = 15% on all cases (not used for any decision)

## The bar

Set before the run. Change it only before you look at results, never after.

1. held-out accuracy at least 70%: 1/11 = 9%, NOT met
2. when confident (80% or more), right at least 90% of the time: n/a (too few confident answers to judge: need 5), NOT ENOUGH DATA
3. confident on at least 50% of the cases: 0/33 = 0%, NOT met

**Bar met: NO.**

## What this does and does not tell you

- It measures Laya as it comes, with no training. A low result says Laya needs training for this job, not that the idea is wrong.
- The cases are the project's own, so they say little about other people's clusters.
- It compares Laya with the rule-based mode, which is free. Whether Laya agrees with an AI model's answer is measured later, only if this bar is met.
- Held-out rule: if you change scripts/laya-categories.json after seeing held-out results, those results no longer count.
