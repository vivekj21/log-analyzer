# Accuracy cases

Each file in `accuracy/cases/` is one small broken app with a known cause. `make accuracy` starts them on a throwaway k3d cluster, asks the analyzer what is wrong, and compares the answer with the known cause. The scorecard is `RESULTS.md`.

## What the analyzer may answer (one category)

The list lives in `internal/llm/model.go`. `make ci` fails if the Go code, the prompt and this file disagree.

| Category | Meaning |
|---|---|
| `OOM_KILLED` | A container used more memory than its limit and was killed. |
| `CRASHLOOP_BAD_CONFIG` | The app starts, then exits because of wrong settings, a wrong command, or an invalid file. |
| `IMAGE_PULL_FAIL` | The image cannot be pulled (wrong name or tag, registry not reachable, no permission). |
| `READINESS_PROBE_FAIL` | The container runs, but its readiness probe fails, so it gets no traffic. |
| `LIVENESS_PROBE_KILL` | A liveness probe fails, so Kubernetes keeps killing and restarting the container. |
| `DB_LOCK` | Database queries wait on, or time out on, locks. |
| `DEPENDENCY_DOWN` | A service the app needs has no running pods or refuses connections, and that broke first. |
| `DNS_FAIL` | A name lookup fails (wrong service name, wrong namespace in the name, DNS down). |
| `QUOTA_EXCEEDED` | A ResourceQuota or LimitRange stops pods from being created. |
| `RBAC_DENIED` | The Kubernetes API answers "forbidden" to the app's service account. |
| `UNSCHEDULABLE` | A pod stays Pending because no node fits it. |
| `STORAGE_FAIL` | A volume claim cannot be bound or mounted. |
| `SERVICE_MISROUTE` | A Service does not send traffic to healthy pods (selector or port does not match). |
| `MISSING_CONFIG_OBJECT` | A pod cannot start because a ConfigMap or Secret it references does not exist. |
| `NO_FAULT` | Nothing is wrong. A normal, correct answer. |
| `CANNOT_DETERMINE` | The evidence does not show the cause. Never means "healthy". |

## The two sets

- **dev**: used while writing and tuning the prompt and the code.
- **held-out**: never used for tuning. If a result on a held-out case is bad, that is a finding to report, not a case to fix the prompt for. Look at the scorecard's held-out numbers first.

Held-out cases are written by the same author as the dev cases, so they are not fully independent. Real past incidents are the next step.

## A case file

Comment lines at the top, then ordinary Kubernetes YAML. Every object lives in the namespace `la-acc-<case name>` (or one that starts with it). Cluster-wide objects are not allowed. Every pod carries the label `app: <name>`.

| Line | Meaning |
|---|---|
| `# expect:` | The known cause (a category). If two things are broken, the one behind the reported symptom. |
| `# symptom:` | What the user says. It describes the problem, not the cause. |
| `# set:` | `dev` or `heldout`. |
| `# service:` | Optional. The service name given to the analyzer (default: the case name). `-` gives none, for cases with several apps. |
| `# verify:` | A shell condition that is true once the fault is really visible. Helpers: `logs_have`, `reasons_have`, `has_event`, `phase`, `restarts` (see `scripts/case-lib.sh`). |
| `# must-mention:` | A pattern required in the explanation or eligible evidence. Repeatable. |
| `# must-not-claim:` | A pattern identifying a prohibited affirmative claim. Repeatable. |
| `# simulated:` | Optional. What is printed text instead of real behaviour. It is listed on the scorecard. |
| `# note:` | Optional. Why the case exists. |

## How a case is scored

1. **Is the fault visible?** After the wait, `# verify:` is checked. A case whose fault did not show up is **not scored** and listed as such. A broken test app never counts against a model.
2. **Category.** Right only if the answer's category equals `# expect:`. `CANNOT_DETERMINE` is "unsure": not right, not a wrong diagnosis.
3. **Explanation.** For right answers only, the cluster scorecard checks required terms and prohibited assertions as described below.

## Rescore saved cluster reports offline

From the checkout root with a local Go toolchain, run the synthetic example below. Use a new output directory each time.

```sh
GOTOOLCHAIN=local GOPROXY=off go run ./accuracy/rescore \
  -input accuracy/rescore/testdata -out /tmp/la011-synthetic
```

For a real archive, replace the input with the path to a copy of the cells directory. Use `-cases path/to/cases` for another case set or a frozen historical checkout. This standard-library command reads files only and never runs case verification, kubectl, the analyzer or a provider. Keep the archive and outputs private. The normal `make accuracy` target still runs a cluster and can call configured providers.

Each top-level `NAME.md` is one observation. The optional extensionless `NAME` holds the original category and checklist verdict on its first two lines. Extensionless files without Markdown count as missing. Hidden files and subdirectories are ignored. Use a dedicated directory. There is no way to count cells with neither file present. Reports must have a unique incident title, a Why section, an investigation footer with namespace `la-acc-CASE` and a matching final category. The Git postmortem wrapper and trailing log excerpt are optional. Use `-case CASE` to require a specific case. Older formats lacking these anchors, conflicting categories, invalid UTF-8 and files over 2 MiB are ineligible. Structural checks cannot detect every edit or truncation of optional content.

`results.json` and `results.md` give per-report results in filename order. Category correctness compares the parsed category with current ground truth. Compare categories only for rows with a known expectation and a valid report. The offline checklist runs independently, even for a wrong category. The live scorecard still counts checklist passes over **all category matches**, including unassessed explanations in that denominator. The offline counts partition all observed inputs as follows.

- The four pass/fail transitions require comparable old and new verdicts. Old `ok` means pass. Old `claimed:` or `missing:` means failure.
- Missing or invalid reports and current unassessed explanations are separate groups, excluded from transitions.
- No baseline covers assessed reports without an original binary verdict, including the old `-` for a wrong category.

The synthetic example shows one failure changing to a pass because a denial and quoted observations no longer constitute an assertion. The original Groq reports for healthy, silent-config-lookalike, silent-crash and silent-exit-2 were unavailable for LA-011. Their historical verdicts remain as published in [RESULTS.md](RESULTS.md), which used whole-report regular expressions. No historical change can be inferred from the fixture.

### What cluster-2 measures

The checklist reads the existing case comments as case-insensitive Go regular expressions (up to 32 rules of 1024 bytes each). It uses English clause boundaries and local cues for assertions, denials, uncertainty, references and conditional advice. A later assertion overrides an earlier denial. It treats memory-limit kill, out-of-memory termination and exceeding the memory limit followed by being killed as OOMKilled equivalents. Exit 137 alone does not imply OOMKilled. Missing configuration and an unset DATABASE_URL are equivalents for the applicable prohibition.

- Required terms can come from Why or quoted Evidence marked verified by the renderer. The evaluator trusts that marker and cannot independently verify the original logs.
- Prohibited assertions are checked in Why, Notes, warnings and recommendations. Quoted observations, block quotes, ruled-out alternatives, suggested commands, symptoms and raw logs do not establish claims. A quoted label with explicit confirmation still counts.
- Missing required terms and recognized prohibited assertions fail. Unresolved prohibited mentions, ambiguous required evidence, incomplete explanations and oversized prose lines (over 4096 bytes) are unassessed. Unknown vocabulary outside the checklist can go undetected. Complex negation, attribution, Markdown and cross-sentence context can be misclassified. A pass establishes only that these bounded checks passed.

Bump the evaluator version in `accuracy/rescore/score.go` for semantic changes. JSON records SHA-256 hashes of input report and current case file. New markers append case, model label/provider/configured model, repetition, source revision, evaluator version and case hash. A blank model means the provider default was requested. Legacy identifiers unavailable from the archive remain empty. Preserve the original files for reproducibility.

The cluster runner checks legacy full-case keys and new keys excluding checklist comments. Evaluator source lives outside the analyzer cache key. A legacy key still needs the original case bytes for automatic lookup. Offline rescoring reads the files directly regardless of key changes. The runner publishes complete Markdown before the marker without replacing either file. A complete report alone is reusable. A marker with missing or invalid Markdown produces NONE and a logged reason. Each successful score records case, model label, repetition, version, case hash and fresh/reused status in `scoring.tsv`.

## Failed runs and kept answers

- A failed run (⛔) is **not** a wrong answer. The scorecard says why: `rate_limit` (limit or quota reached), `network` (service not reachable; retried twice, after 20 s and 60 s, before it counts), `auth` (key refused), `timeout`, or `other`. After 3 failed runs in a row a model is skipped for the rest of the run, and the skipped runs say what the last reason was.
- Answers are kept per version of the Go code (`internal/`, `cmd/`, `go.mod`, `go.sum`, which include the prompt and the tool definitions), case file, model and run number, in `~/log-analyzer-accuracy-logs/cells`. A later run of the same code reuses them and only asks for what is missing. So a partial run is not wasted: run `ACC_SET=heldout make accuracy`, then `ACC_SET=dev make accuracy`, then `make accuracy`, and the last one only fills the gaps and writes the full `RESULTS.md`. A change to scripts, docs or the Makefile keeps the answers. A change to the Go code, a changed investigation definition, or uncommitted Go changes starts fresh. Failed runs are never kept. `ACC_REUSE=0` turns this off.
- Only a full run, with every case, is written to `accuracy/RESULTS.md`. A partial run is printed and saved in its log folder, so the committed scorecard always compares like with like. After a full run, `make commit-results` commits and pushes only `accuracy/RESULTS.md`, and refuses if the run was partial, if any case was not scored, or if any cell failed (⛔).

## Tool output kept for later tests

Every run also keeps, for each case, the masked tool output the rule-based analysis collected, in `<run folder>/evidence/<case>/`, with `truth.txt` (the true cause), `symptom.txt`, `set.txt` (dev or heldout) and `rules.txt` (the rule-based answer) beside it. It costs nothing, because the rule-based mode sends nothing anywhere. `make laya-probe` reads it to test a local classifier for free (what was found: [docs/LAYA.md](../docs/LAYA.md)). `ACC_SAVE=0` makes a full run leave `accuracy/RESULTS.md` untouched (the table goes into the run folder), which is what you want when you run only to keep the tool output. The folder describes the test cluster, so treat it as sensitive.

## Commands

- `make validate-cases`: starts every case and checks that its fault shows up. No key, no model, no cost. Run it after adding or changing a case.
- `make accuracy`: the full scorecard. It first prints a plan (how many analyses are still to ask, and how long that usually takes, from earlier runs) and at the end the real timings. `ACC_PARALLEL=3` analyses three cases at the same time: good for Gemini, but not for a service with a low per-minute or per-day limit such as the Groq free plan. Options are at the top of `scripts/accuracy.sh` (`ACC_SET=heldout`, `ACC_CASES="oom image"`, `ACC_REPEAT=3`).
- `make check-cases`: static checks, part of `make ci`.

## Known gaps

- The analyzer's tools cannot read NetworkPolicies, Roles or ResourceQuotas directly. Cases that depend on them are answered from events and app logs. A network-policy case is left out until a tool can show policies.
- CPU throttling and slow latency need metrics, which the cases do not provide yet.
- Only a few categories have more than two cases, so one wrong answer moves their score a lot.
