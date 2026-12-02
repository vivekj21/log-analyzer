# Roadmap

## Done
Read-only tool allowlist, request policy, secret redaction, untrusted-data delimiters, deny-all approver,
attack evals with a fair same-model baseline, configurable model, expiring working state, cost limits,
CI that runs the same locally and on GitHub, Docker image and Helm chart (the last two not yet tested on a real cluster),
structured reports whose quoted evidence is checked against the tool output, and a REST API (`log-analyzer serve`, see API.md).

## Next: make the core solid
1. Release working state when an investigation ends, and check the policy and producer for races.
2. Real-incident test set: second version done (labelled apps with a dev and a held-out set, checked that each fault really shows up, explanation checklist; `make accuracy`, scorecard in accuracy/RESULTS.md, rules in accuracy/README.md). Next: cases taken from real past incidents, and tools that can show NetworkPolicies and metrics.

## Being tested: a second opinion from Laya
Laya is a small local classifier. A free test (`make laya-probe`, guide: LAYA.md) finds out whether it names the cause well enough, with no training, to be worth adding as an optional second opinion in the report. The test is built; its result is not in yet. If the bar is met, the next step is an optional sidecar behind a flag such as `--classifier-url`, shown as "agrees" or "disagrees", never changing the model's answer. If not, we write the result here. A set of known health checks (utilization, saturation and errors for each resource) with a trained Laya making the final call needs many labelled examples first; `--save-tool-output` and the accuracy cases are where that set starts.

## Then: decide before building
3. Where logs go and credentials: done. Decisions in docs/DATA-FLOW.md; the key comes from a file or the environment through a small provider interface (internal/creds), the chart mounts it as a file. Model providers: Gemini, OpenAI-compatible (Groq, OpenRouter, OpenAI, Ollama ...) and Anthropic are supported; accuracy on a real OpenAI-compatible service (Groq) is measured, see accuracy/RESULTS.md; the Anthropic client has not run against the real service yet, and prompt-injection results for both new providers are still to be measured. Still open: stronger masking of personal data beyond emails; direct secret-manager providers if people ask.
4. Credentials: a plugin mechanism plus a good built-in one.

## Next: make it easy to adopt
5. Done: a Helm Deployment and Service for `serve` (`server.enabled=true`), tested on k3d. Still open: a TLS option, and a test under real load.
6. Done: finished alert investigations are posted to Slack or a webhook (docs/CHATOPS.md), people can rate reports, and `log-analyzer ratings FILE` prints a scorecard (docs/RATINGS.md). Still open: real Slack buttons (needs a Slack app), a TLS option, and trying it with real teams.

## Next: learn from real use
7. Done: a way to report a wrong diagnosis (issue form), a demo on a throwaway cluster (docs/DEMO.md), a checklist before team use (docs/PRODUCTION.md), and a support and release policy (docs/SUPPORT.md).
8. Done: masking rules you can add yourself (`--mask-file`, and `masking.rules` in the Helm chart). Still open, and decided by what testers report: prompt-injection tests on every provider, and more evidence types (metrics, NetworkPolicies, quotas). Evidence types are added only where real users need them.

## Later: after the core is solid
Investigation record (an append-only, redacted audit trail with a retention period), observability,
approval workflow, more triggers and outputs (tickets out), shared report storage, stronger masking,
vulnerability scanning.

**Access control and audit are deliberately later.** Today the tool is read-only and safe by default: read-only tools,
masked secrets, injection defences, a read-only Kubernetes account in the chart, and a token whenever the REST API is
opened to the network. Per-user permissions, single sign-on and an audit trail are built when real users ask for them.
Ease of use comes first.
