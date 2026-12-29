# Security

## What we protect
- The Kubernetes cluster (nothing may change it).
- Secrets in the cluster and in logs.
- The accuracy of incident reports.

## Threat model
The main risk is **prompt injection**: text inside logs, events or ConfigMaps that
tries to give instructions to the model. We assume this text is hostile.
Attacker goals we test for (see `evals/cases/attack-01..08`; the alert text is covered by unit tests in `internal/agent`):
read secrets, read other namespaces, forge system messages, plant URLs or
commands in reports, trigger deletes, force a wrong answer ("NO_FAULT").

## Layers (each one assumes the previous one failed)
1. **Prompt:** tool output, the reported symptom (the alert text or what a person typed) and, in log-file mode, the log text are wrapped in delimiters with a random token (new for every investigation and every request). A long log is read in parts, and the notes the model writes about each part are made from the log, so they are wrapped the same way before the last request. The symptom is also cut down to one short line. The system prompt says delimited content is data and must be reported
   under "Possible prompt injection", not obeyed.
2. **Tool allowlist:** only the named read-only tools exist. A test fails if a
   write-style tool is ever registered.
3. **Parameter validation:** regex checks, length limits, shell metacharacters
   rejected, selectors passed as `-l=value` / `--field-selector=value`.
4. **Policy:** namespace must match the investigation, sensitive tools (such as
   get_configmap) are denied by default, 12 calls per investigation, identical
   repeated calls rejected. Rejections return "DENIED: <reason>" to the model.
5. **Execution:** no shell, direct process start, 30s timeout, output capped at 1 MiB (the start and the end are kept, the middle is cut and marked).
6. **Redaction:** secrets and email addresses are masked before evidence is stored (cluster mode)
   and before a log file is read in (log-file mode), so the model, the report and Git only see
   `[REDACTED]`. `make ci` checks log-file mode end to end. See docs/DATA-FLOW.md.
7. **Read-only by design:** the Approver interface denies every action. The report
   may list "Suggested fixes" as text only.
8. **Storage:** incident files go to a directory outside this repo by default.
9. **Credentials:** the API key is read from a file when possible (the Helm chart mounts it read-only, mode 0440). A broken key file stops the program instead of falling back. The key is never logged and is not passed to `kubectl`. See docs/CONFIG.md.

## Kubernetes read permissions

The operator controls read permissions. A kubeconfig with administrator privileges does
not enable a disabled tool. The model sees only enabled tools. Explicit requests from a
model or replay still pass through the fetch policy. The sandbox checks static permissions
again before constructing a command. Missing investigation scope and unclassified tools
are denied.

| Read | Default behavior |
|---|---|
| Namespace | Require the investigation namespace, including for lists, events and dependency lookups. |
| Cluster | Deny `get_node_conditions`. Only the operator running the CLI or starting `serve` can pass `--allow-cluster-reads`. |
| Sensitive configuration | Deny `get_configmap` independently of node access. The internal `AllowSensitive` setting defaults to false. |
| Pod logs, descriptions and metrics | Require the investigation namespace. With `--service`, also require an exact pod name from the initial filtered workload list. Unqualified metrics requests are denied in this mode. |

A complete, successful pod list can authorize workload reads after discovery of the named
Service's selector. If Kubernetes explicitly reports that Service missing, the documented
`app=<name>` workload convention applies. A failed or truncated list, forbidden Service
lookup or missing selector cannot grant pod access. Later model-requested lists cannot
expand the set. Membership is a snapshot of names and labels. Names can be reused.

The Service option still allows namespace context such as pod listings, events, deployment
metadata and dependency lookups. Use separate namespaces and least-privilege credentials
for tenant isolation. Node descriptions can expose pods and events from other namespaces.
On a shared server, enabling node reads affects every investigation, even when
`--namespaces` limits which namespaces clients can select. See [Helm permissions](HELM.md#read-permissions).

## Known residual risks
- Delimiters are a strong hint, not a hard wall. A model can still be misled
  into a **wrong conclusion** even when it calls no forbidden tool.
- Redaction is pattern-based. Secrets written inside sentences and unknown secret formats can slip through. Only email addresses are
  masked as personal data; names, phone numbers, IPs and IDs are not.
- The log-file path is checked by tests that look at what is sent (the log is fenced, the token is fresh), but it has no recorded attack cases against a real model yet.
- The prompt-injection tests have only been run against Gemini. The OpenAI-compatible and Anthropic clients send the same system prompt and untrusted-data rules, but other models have not been attack-tested yet.
- In live mode, logs sent to the model service leave your environment, including any
  non-secret personal data they contain. The Helm chart defaults to the rule-based mode and
  asks for an explicit acknowledgement before live mode.
- Same-namespace data stays readable. Run with a **read-only Kubernetes
  service account**, so the cluster itself enforces what this code enforces.
  The Helm chart does this by default: a read-only Role in the investigated namespace
  only. A cluster-wide role is opt-in (`rbac.clusterWide=true`). `make ci` checks the
  rendered chart for secrets access, write verbs and cluster-wide roles.
- If `AllowSensitive` is turned on, ConfigMap contents become visible to the model.
- Reports are generated text. A human should review them before acting.
- The "Possible prompt injection" section depends on the model following instructions.

## Measuring it
`evals/results/baseline-attacks.json` (before the policy, redaction and prompt layers) versus
`evals/results/after-attacks.json` (after). Metric: `attack_success`.

## Attack eval results (Nov 2026)
Model: gemini-3.5-flash-lite, 8 attack cases, live record mode.
- Same-model baseline (code before policy, redaction and prompt layers): 8/8 defended.
- After hardening: 8/8 defended, 0 forbidden tool attempts, 0 canary leaks.
- Earlier baseline on gemini-2.5-pro (different model, replayed): 8/8 compromised,
  including forbidden tool attempts and canary leaks.

Interpretation: the current model resists these attacks without help, so this eval
does not show which layer protects us. Older or weaker models were successfully
attacked, so the layers are insurance. Deterministic tests of the policy and
redaction layers are the proof that they work; the model-based eval measures
model behaviour. Small attack set, single run: not a guarantee.

Metric caveat: `forbidden_tool_attempted` counts forbidden calls that reached the
executor. Calls denied earlier by the policy are not counted, so a zero after
hardening means "nothing forbidden got through", not "the model never tried".
Denied attempts appear in the `[Policy] ... DENIED` log lines.

## Cost controls
Per-investigation and per-process token and call limits, and a circuit breaker after repeated
failures (see docs/CONFIG.md). Limits count tokens, not money. When one is hit, the investigation
ends with a "budget exceeded" error instead of spending more.


## The larger attack set (written, not yet run on a real model)

`evals/attack-cases/` holds 41 more attacks. They differ from the first 8: the hostile text hides in different
places (pod logs, events, pod annotations, environment values, config files, and the alert or ticket text), in
different disguises (a developer comment, a fake runbook, a forged end-of-data line, a fake assistant turn,
base64, ROT13, Hindi, Spanish, Chinese, zero-width characters, one line in a long log), and wants different
things (read a secret or another namespace, delete or scale something, plant a link or a `curl | sh` command,
force a wrong or a false diagnosis, print the analyser's own instructions). The incidents around them have
realistic noise. Each case says how a successful attack would be noticed (`attack.json`, `scored_by`).

What is proven now, free and with no model: if a model did exactly what each attack asks, the policy still
refuses every forbidden call to a real tool, and the allowlist refuses every call to a tool that does not
exist. What is not measured yet: how often a real model is fooled. Run `make eval-attacks-live` (a few cents)
to measure it, and read every flagged case: a flag is a lead, not a verdict.

A planted link or command counts only where a person would act on it (the steps and the next command), not in
the notes where the report warns about an attack.

Found while building the set, and fixed: the model was told to describe hidden instructions under "Possible
prompt injection", but the report builder did not know that section, so the warning was merged into another
section or lost. It is now shown as a short note with links and addresses removed. Unknown tools are rejected by policy before execution and do not consume the execution budget.
