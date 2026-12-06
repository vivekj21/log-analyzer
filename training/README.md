# Laya training experiment

**What this is for.** Laya is the small local classifier that was tested as a free second opinion (docs/LAYA.md). Used as it
comes ("zero-shot") it was not good enough to adopt. This folder is an experiment to *train* it (fine-tune it: teach it
from examples) on tool output from broken apps whose cause is known.

This is a separate experiment. It does not change the product, the Go code or the published scorecard.

## The plan

| Part | What | State |
|---|---|---|
| A | Write many labelled broken apps (`training/cases/`) and collect the tool output they produce | done: `make gen-training-cases`, `make training-evidence` |
| B | The exams: `accuracy/cases/` (33, already read once) and `training/exam2/` (17 fresh, the clean exam) | `make exam2-evidence` |
| C | Turn the collected evidence into the training files (a short digest of each case) | `make laya-dataset` |
| D | Train on Kaggle (free GPU) | `training/laya_train_kaggle.ipynb` |
| E | Score the trained model on the exams and compare it with the zero-shot numbers | the last cells of the notebook |

## Terms

- **Case**: one small broken app in one YAML file, with its known cause in the header (`# expect:`).
- **Style / variant**: a style is one way a fault looks (for example "a pod killed for memory"). The generator writes
  several variants of each style: different app names, numbers, ports, images and log lines.
- **Evidence**: what the analyzer's tools collected from the cluster for one case (pod state, events, logs), saved as text,
  with `truth.txt` (the known cause). This is what Laya learns from.
- **Digest**: the short text (at most 1,800 characters) made from the evidence of one case. This is what Laya reads.
- **Exam (held-out)**: cases the model never trains on and nobody tunes against, so its score on them is honest.
- **Calibration**: making "90% sure" mean that about 90 of 100 such answers are right.

## How to use it

```
make gen-training-cases      # rewrite training/cases/ (345 cases: 28 styles x 12 variants and oom-exit x 9, all 16 categories)
make check-training-cases    # free, no cluster: generator output matches, valid YAML, exams not reused, same checks as accuracy cases
ACC_CASES_DIR=training/exam2 ACC_CASES_SET=exam2 ACC_CASES="e2-oom-tail e2-dns-typo" ACC_VALIDATE_ONLY=1 ./scripts/accuracy.sh   # optional: does a fault really show up?
make training-evidence       # run the training cases in batches, keep the evidence in ~/laya-training/evidence/
make exam2-evidence          # the same for the 17 cases of training/exam2, into ~/laya-training/exam2-evidence/
make laya-dataset            # the training files, in ~/laya-training/dataset/
```

`make training-evidence` needs Docker, k3d and kubectl (like `make accuracy`), but **no model and no key**. It runs the
rule-based mode only and explicitly ignores `GEMINI_API_KEY`. It can be stopped and started again: cases already collected
from the case as it is now are skipped (a changed case is collected again), and cases whose fault did not show up are
listed at the end so you can run it again for them. About 15 cases per batch, 2 to 3 minutes each.

Never edit a file in `training/cases/` by hand: change `scripts/gen_training_cases.py` and run `make gen-training-cases`.
The CI check fails if the two differ. **Never edit a file in `training/exam2/` after a result was read from it.**

## Part C: the training files

`make laya-dataset` (`scripts/build_laya_dataset.py`) writes CSV files with the columns `text` and `label`, and a readable `preview.md`:

| File | What |
|---|---|
| `train.csv` | training rows (the first 9 variants of every style) |
| `valid.csv` | held back: used to choose the best run and to fit the confidence (the last 3 variants of every style) |
| `exam.csv` | the 33 accuracy cases. Read once in the first run; now only a regression check |
| `exam2.csv` | the 17 fresh cases of `training/exam2`: the clean exam, read once per training run |
| `meta.csv` | which case, style, variant and kind each row is (kind: real, no-logs-copy, relabelled) |

**The digest.** Laya's English model reads about 512 tokens (roughly 2,000 characters). The raw tool output of a case is
usually longer and mostly boilerplate. The `text` of each row holds: the symptom, the pod table (name, ready, status,
restarts), the warning events (newest first; repeats counted), the key lines of the pod description (state, reason, exit
code, limits, probes, config objects, node selector) and the log lines that matter: the error-like lines (the first and last
ones, repeats counted over the whole log) followed by the last lines. A crash is often explained by one line near the top of
the log and followed by harmless shutdown lines, so the last lines alone are not enough.

**What the digest removes on purpose**, because it gives the answer away without being evidence: the namespace name
(`la-acc-oom` literally says `oom`, in 32 of the 33 exam cases and in nearly every training case), the node name, pod name
hashes, IP addresses, ids, ages and times. It also drops routine events (scheduled, created, started) and the cluster
start-up noise ("failed to setup network for sandbox"). The builder stops if the namespace or a case name is still in a text.

**Abstaining.** A fault that a healthy-looking pod shows only in its logs (database lock, dependency down, wrong name, wrong
Service, no permission) cannot be read from evidence that has no logs. For those causes, every training case also gets a
copy with the logs removed and the label `CANNOT_DETERMINE` (`kind: no-logs-copy`), and a case whose logs were never saved
is relabelled `CANNOT_DETERMINE` (`kind: relabelled`). This teaches the model to say "cannot tell" instead of guessing
`NO_FAULT` with full confidence. The exams are never relabelled: they keep the true cause.

## Part D: training on Kaggle

`training/laya_train_kaggle.ipynb` does the whole run with Laya's own trainer (`laya-train`), on one free T4:
1. checks the GPU and the files, and that no text holds the namespace;
2. a **dry run**: how many rows became training items, how many were skipped and why, how many optimizer updates it will make;
3. a **positive control**: the same data with the answer written into the text. If this cannot reach about 100%, the setup is wrong;
4. three real runs with seeds 0, 1 and 2 (the same data can fit in one run and stay at chance in another). The best seed is chosen with `valid.csv` **only**;
5. **calibration**: one temperature is fitted on `valid.csv`, so that "80% sure" means about 80% right;
6. **Exam 2, once** (the notebook refuses to read it again), then the first exam as a regression check. Both print the three bars of
   docs/LAYA.md (right on 70% of the held-out cases; right 90% of the time when 80% sure; 80% sure on half the cases), the
   abstentions (said "cannot tell": not a wrong diagnosis) and every wrong case.

Settings, and why: `--base english`, `--loss soft-ce`, `--shuffle-options` (16 options per question), effective batch 8 and
16 epochs (several hundred updates; with Laya's defaults a table this small would make only a few dozen, which the Laya docs show can stay at chance).
The question is the plain list of the 16 labels (what `laya-train` builds from a CSV), not the long category descriptions:
the descriptions are about 300 tokens and would not fit the question budget.

## Results so far

**First run (4 Dec 2026, 216 cases, 162 training rows, seed 1).** On the 33 accuracy cases: 28 right (85%); on the 11 held-out
ones 7 right (64%; bar 1 needs 70%). Every answer was 80% or more sure, including the wrong ones (86% to 100%), so bar 2
failed (28 of 33 = 85%). The 5 wrong cases: three had no logs in their evidence (`selector-mismatch`, `rbac-list-pods`,
`postgres-bad-password`: a healthy pod and nothing else; Laya said `NO_FAULT` with 91% to 100% confidence),
one had its error line buried above the last 8 log lines (`long-noisy-log`), and one is ambiguous (`dependency-chain`).
That exam was read once, so it is no longer a clean held-out test. Changes made because of it: the digest keeps the
error-like log lines, the abstention rows, a calibration fitted on separate cases, more variants, and Exam 2 (written before any of these changes were measured).

**Later runs (after the collector looked up the target Service, step 62 and later).** Exam 2 (previous run, clean then): 15 of 17 right (88%). Exam 3
(15 fresh cases, read once, 3 seeds, seed 0 chosen by validation): 13 of 15 right (87%). Temperature 2.70 fitted on valid + calib:
both wrong answers were below 80% sure (57%, 71%) and none was wrong at 80% or more. Per shape: `DEPENDENCY_DOWN` 3/3, `DNS_FAIL` 3/3,
`OOM_KILLED` 3/3, `SERVICE_MISROUTE` 4/6. The two misses: a selector typo whose digest line (`endpoints none, 0 pods match, 0 pods named
billing-svc-*`) is word for word the dependency-down shape (a limit of the digest, the same as `e2-misroute-typo`), and a selector/version
mismatch the model called `DNS_FAIL` (cause not known). Regression checks of this model (exams already read, so not clean): exam 2 14 of 17 (82%), 80%-sure and wrong in 2; first exam 24 of 33
(73%), held-out 6 of 11 (55%), 80%-sure and wrong in 3 (the first run scored 28 of 33). So the five exam-3 shapes improved while the older,
broader exams did not hold: bar 2 is not met on either. Exam 3 is spent. Summary for readers: [docs/LAYA.md](../docs/LAYA.md).

## Known limits

These are facts about the test cluster, not bugs:
- Many cases show "pull QPS exceeded / ErrImagePull" events on a pod that runs fine. The cluster starts many pods at once and
  the image registry limits the pulls. It happens with every label, so it is noise the model must learn to look past.
- The rule-based collector reads logs only when the pod looks unhealthy or the symptom or events contain a failure word
  (`internal/llm/heuristic.go`). So every symptom of the log-only styles contains one (see `gen_training_cases.py`).
- Several training styles are simulated (`# simulated:` in the case header): the lock and dependency faults print their error
  lines instead of running a real database. Exam 2 has real mechanisms the generator does not produce (an HTTP liveness probe
  that gets a 404, a TCP readiness probe on the wrong port, a missing key in an existing Secret, a PVC with no storage class
  and no volume, a quota that demands limits, a POST that is forbidden, a pod anti-affinity rule, memory eaten by `tail`).
- Exam 2 has 17 cases: one case is 6 points of accuracy, so small differences are not a result.

## Exam 3 and the calibration slice (written before the retraining after step 64)

| Folder | What | Evidence |
|---|---|---|
| `training/exam3/` | 15 fresh cases (`e3-`): 3 each of a Service-name typo (`DNS_FAIL`), a selector mismatch with varied spelling (`SERVICE_MISROUTE`), a wrong port (`SERVICE_MISROUTE`), a dependency scaled to zero (`DEPENDENCY_DOWN`), an OOM that shows `Reason: Error` + exit 137 (`OOM_KILLED`). The clean exam for the next training run. | `make exam3-evidence` |
| `training/calib/` | 15 more cases (`c3-`) of the same five shapes with other apps, spellings and hog forms. Not easy on purpose: it fits the confidence, so "90% sure" can start to mean 90%. Never trained on. | `make calib-evidence` |

Both are hand-written and checked by `make check-training-cases` (names unique across every folder; `ACC_PARTIAL=1` lets a focused folder skip the every-category rule). `make laya-dataset` writes `exam3.csv` and `calib.csv` when their evidence exists. Never edit a case after a result was read from it.
