# Checking accuracy

Back to the [README](../README.md). The published scorecard is [accuracy/RESULTS.md](../accuracy/RESULTS.md).

**To test without a cluster or a key**, run the [offline evaluation](../evals/README.md). It scores the diagnosis, quotes, safety and choice of tools separately. [Built-in rules](../evals/results/e3ac09d-local.json.md) and [recorded model answers](../evals/results/e3ac09d-replay.json.md) use different cases. Compare each run with its own expected answers.

For [independent offline rescoring](../accuracy/README.md#rescore-saved-cluster-reports-offline), use saved cluster reports. The published scorecard retains its original methodology. The [offline diagnostic and attack suites](../evals/README.md) have separate metrics.

## How accurate is it?

`make accuracy` runs small broken apps with known causes through the rule-based model and through each model service you list (`ACC_MODELS`, see the top of `scripts/accuracy.sh`), then writes the scorecard to [accuracy/RESULTS.md](../accuracy/RESULTS.md), including what it does not prove. It needs Docker, [k3d](https://k3d.io), `kubectl` and Go (the demo in [DEMO.md](DEMO.md) shows the setup); add `GEMINI_API_KEY` to include Gemini. The cases are split into a **dev** set (used while tuning) and a **held-out** set (never tuned against); the scorecard reports them separately. A case only counts if its fault really showed up in the cluster, and a right answer must also name the evidence. To run only some cases, one set, or to repeat each one and see how stable the answers are, set `ACC_CASES`, `ACC_SET` and `ACC_REPEAT` (also described at the top of `scripts/accuracy.sh`). `make validate-cases` checks the test apps themselves, without any model or key. How the cases work: [accuracy/README.md](../accuracy/README.md).

If the rule-based model has nothing to go on, it answers `CANNOT_DETERMINE` ("cannot tell"). That is not the same as "no fault".

## Silent failures: a finding, a rule, and new cases

In the run on 2026-11-25, one held-out case, `silent-crash`, went wrong every time. The app exits with code 1 and prints nothing, so the right answer is `CANNOT_DETERMINE`. Gemini answered `CRASHLOOP_BAD_CONFIG` 3 times out of 3. The quoted lines were real (an exit code, a restart loop), so the evidence check passed, but they only show that the pod crashes, not why.

What changed afterwards, in the order it happened:

- A report naming `CRASHLOOP_BAD_CONFIG` needs a verified quote from successful `get_pod_logs` output that shows an explicit configuration failure, such as an invalid configuration or a missing required setting. A startup message, restart count or generic panic alone is insufficient. The report keeps the original claim and says it cannot tell when support is missing. [Quotation and support checks](API.md#reading-the-evidence) are separate. This English pattern check can miss unusual wording and cannot establish which of several concurrent faults caused a restart. Other fault categories have no equivalent support rule yet.
- [Health findings](API.md#reading-the-evidence) require explicit pod and event observations. The checker may abstain on historical restarts, unfamiliar output formats, empty notices available only on stderr or failure terms in historical logs. Its bounded checks can miss unfamiliar failures. A clear snapshot cannot exclude intermittent faults.
- `silent-crash` moved from held-out to dev, because the rule was written after seeing its result. It no longer counts as a clean held-out test.
- Three new cases were added before any run: `silent-exit-2` (dev), `silent-segfault` (held-out) and `silent-config-lookalike` (held-out, with a config-looking environment variable that invites a bad-config guess).

The scorecard in `accuracy/RESULTS.md` includes these cases (`silent-crash`, `silent-exit-2`, `silent-segfault`, `silent-config-lookalike`). Read their rows first: they show whether a model says "cannot tell" when the logs hold no reason. How many correct answers the rule turns into "cannot tell" by mistake is read from the same table, in the `CRASHLOOP_BAD_CONFIG` rows.
