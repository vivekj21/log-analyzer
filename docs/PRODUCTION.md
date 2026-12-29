# Before you use it beyond your own computer

Back to the [README](../README.md).

Log Analyzer has been tested on local k3d clusters, not on a production cluster. This page is a checklist for the step after a demo: running the web service (`log-analyzer serve`, or `server.enabled=true` in the Helm chart) for a team. It says what exists today and what you must provide yourself.

## What is already in place

- **Read-only access.** The tools only read. The Helm chart creates one read-only Role in each namespace you list, with no secrets and no write verbs. Keep that list short.
- **A token.** The service needs a token whenever it is opened to the network. The chart makes a random one, or uses a Secret you name.
- **Masking.** Secrets and email addresses are masked before text is sent, saved or shown, and you can add your own rules with `--mask-file`. This is a safety net, not a guarantee ([DATA-FLOW.md](DATA-FLOW.md)). In the Helm chart, use `masking.rules` ([HELM.md](HELM.md)).
- **A safe default.** The chart uses the built-in rules, so nothing leaves the cluster until you switch to live mode on purpose.

## What you must provide

| Need | Today |
|---|---|
| **TLS (https)** | The service speaks plain http inside the cluster. Put it behind your ingress or service mesh, which ends TLS. |
| **Who can reach it** | One shared token, no per-user access. Limit who can reach the service with your own NetworkPolicy and keep it as a ClusterIP service. |
| **Keeping reports** | Server reports, queued work and alert deduplication state are in memory. Export needed reports before restart or expiry. `storage.persistence` applies to the Job. The service uses a separate PVC for `server.ratings.enabled`. |
| **An audit trail** | Not built. Reports and the ratings file are not a reviewable, tamper-resistant record. If you need one, send chat posts and your cluster's own audit logs to your logging system. |
| **Per-user permissions, single sign-on** | Not built. They are on the [roadmap](ROADMAP.md) and will be built when real teams ask. |

## Choose the mode for your data

Live mode sends masked log text to the model service you chose. If your logs can hold personal or confidential data that masking does not know, use the built-in rules or a model server you run yourself. Read the terms of the service you pick. Free tiers can allow human review of your data.

## Keep a human in the loop

Every report needs review before anyone acts on it. The tool suggests and never changes anything.

## Tell us what you find

Early testers are welcome. Open a "Wrong or unhelpful diagnosis" issue when a report misses ([SUPPORT.md](SUPPORT.md)). What teams ask for decides what is built next, for example more evidence types such as metrics or NetworkPolicies.

---
*This page describes how the code behaves. It is not a security certification.*

## Monitoring and recovery

Scrape `GET /metrics` over the same protected connection as the API. The shared
bearer token can also start investigations. Restrict scraper access and never
put the token in a URL. The endpoint returns Prometheus text without request
labels. Counters reset on restart. A successful `/healthz` only shows HTTP liveness.

- Compare `log_analyzer_queue_depth` (waiting only) with `log_analyzer_queue_capacity`.
  If `log_analyzer_rejected_total` rises, slow submissions. This counts rejected
  jobs, potentially several per webhook. Respect Retry-After on 429. On an
  Alertmanager 503 retry the whole group after that delay. A restart can
  cause duplicate work. Check existing jobs before resending after a lost response.
- Compare increases in `log_analyzer_failed_total`, `log_analyzer_partial_total`
  and `log_analyzer_timeouts_total` with `log_analyzer_finished_total` (all outcomes).
  Check the job status and masked evidence. For timeouts narrow the service or
  time window first. For failed reads check the service account in the intended
  namespace. For model errors check credentials, endpoint and budgets before
  retrying. Treat partial results as inconclusive.
