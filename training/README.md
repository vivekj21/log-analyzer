# Laya training experiment

**What this is for.** Laya is the small local classifier we tested as a free second opinion (docs/LAYA.md). Used as it
comes ("zero-shot") it was not good enough to adopt. This folder is the first part of an experiment to *train* it
(fine-tune it: teach it from examples) on tool output from broken apps whose cause we know.

This is a separate experiment. It does not change the product, the Go code or the published scorecard.

## The plan, in five parts

| Part | What | State |
|---|---|---|
| A | Write many labelled broken apps (`training/cases/`) and collect the tool output they produce | done: `make gen-training-cases`, `make training-evidence` |
| B | The exam: the existing 33 cases in `accuracy/cases/`, never trained on | already exists |
| C | Turn the collected evidence into the training files (a short digest of each case) | `make laya-dataset` |
| D | Train on Kaggle (free GPU) | `training/laya_train_kaggle.ipynb` |
| E | Score the trained model on the exam and compare it with the zero-shot numbers | later |

## Terms

- **Case**: one small broken app in one YAML file, with its known cause in the header (`# expect:`).
- **Variant / style**: a style is one way a fault looks (for example "a pod killed for memory"). The generator writes
  several variants of each style: different app names, numbers, ports, images and log lines.
- **Evidence**: what the analyzer's tools collected from the cluster for one case (pod state, events, logs), saved as text,
  with `truth.txt` (the known cause). This is what Laya will learn from.
- **Exam (held-out)**: cases the model never trains on, so its score on them is honest. Here the exam is `accuracy/cases/`
  (33 cases). A training case must never have the name of an exam case (`make check-training-cases` enforces it).

## How to use it

```
make gen-training-cases      # rewrite training/cases/ (216 cases: 27 styles x 8 variants, all 16 categories)
make check-training-cases    # free, no cluster: generator output matches, valid YAML, exam not reused, same checks as accuracy cases
ACC_CASES_DIR=training/cases ACC_CASES="t-oom-01 t-dns-01" ACC_VALIDATE_ONLY=1 ./scripts/accuracy.sh   # optional: try a few cases first
make training-evidence       # run the cases in batches and keep the evidence in ~/laya-training/evidence/
```

`make training-evidence` needs Docker, k3d and kubectl (like `make accuracy`), but **no model and no key**. It runs the
rule-based mode only and explicitly ignores `GEMINI_API_KEY`. It can be stopped and started again: cases already collected
are skipped, and cases whose fault did not show up are listed at the end so you can run it again for them.
About 15 cases per batch, 2 to 3 minutes each; the whole set takes roughly an hour.
A case whose file changed (a new generator) is collected again; the others are kept.

```
make laya-dataset            # the training files, in ~/laya-training/dataset/
```

## Part C: the training files

`make laya-dataset` (`scripts/build_laya_dataset.py`) turns the kept tool output into three CSV files with the columns
`text` and `label`, and a readable `preview.md`:

| File | What | Rows |
|---|---|---|
| `train.csv` | training rows (variants 1 to 6 of every style) | about 160 |
| `valid.csv` | held back to calibrate and to check the training (variants 7 and 8 of every style) | about 54 |
| `exam.csv` | the 33 accuracy cases. **Never train on it.** | 33 |
| `meta.csv` | which case, style and variant each row is | |

**The digest.** Laya's English model reads about 512 tokens (roughly 2,000 characters). The raw tool output of a case is
usually longer and mostly boilerplate. The `text` of each row is a digest of at most 1,800 characters: the symptom, the pod
table (name, ready, status, restarts), the warning events (newest first; repeats counted), the key lines of the pod
description (state, reason, exit code, limits, probes, config objects, node selector) and the last distinct log lines.
It is built the same way for training and for the exam, and it must be built the same way when the model is used.

**What the digest removes on purpose**, because it gives the answer away without being evidence: the namespace name
(`la-acc-oom` literally says `oom`, in 32 of the 33 exam cases and in nearly every training case), the node name, pod name
hashes, IP addresses, ids, ages and times. It also drops routine events (scheduled, created, started) and the
cluster start-up noise ("failed to setup network for sandbox"). The builder stops if the namespace or a training case name
is still in a text.

**Rows left out of training.** A fault that a healthy-looking pod shows only in its logs (database lock, dependency down,
wrong name, wrong Service, no permission) needs the logs in the evidence. A training row of those causes with no logs saved
is left out and listed, instead of teaching the model to guess. The exam is never filtered: it measures the product as it
collects today (`rbac-list-pods` and `selector-mismatch` have no logs saved, so no classifier can read their cause).

**Known limits.** These are facts about the test cluster, not bugs:
- Many cases show "pull QPS exceeded / ErrImagePull" events on a pod that runs fine. The cluster starts many pods at once and
  the image registry limits the pulls. It happens with every label, so it is noise the model must learn to look past.
- The rule-based collector reads logs only when the pod looks unhealthy or the symptom or events contain a failure word
  (`internal/llm/heuristic.go`). So every symptom of the log-only styles contains one (see `gen_training_cases.py`).
- 216 cases is more than the 35 Laya needs to adapt at all, and less than the few hundred its authors suggest before
  trusting its confidence numbers. Raise `--count` (up to 14) if the exam result asks for it.

Never edit a file in `training/cases/` by hand: change `scripts/gen_training_cases.py` and run `make gen-training-cases`.
The CI check fails if the two differ.

## Part D: training on Kaggle

`training/laya_train_kaggle.ipynb` does the whole run with Laya's own trainer (`laya-train`), on one free T4:
1. checks the GPU and the files, and that no text holds the namespace;
2. a **dry run**: how many rows became training items, how many were skipped and why, how many optimizer updates it will make;
3. a **positive control**: the same data with the answer written into the text. If this cannot reach about 100%, the setup is wrong;
4. three real runs with seeds 0, 1 and 2 (the same data can fit in one run and stay at chance in another). The best seed is chosen with `valid.csv` **only**;
5. the **exam, once**: `exam.csv` is read for the chosen checkpoint, and the notebook refuses to read it again. It prints the three bars of
   docs/LAYA.md (right on 70% of the held-out cases; right 90% of the time when 80% sure; 80% sure on half the cases) and every wrong case.

Settings, and why: `--base english`, `--loss soft-ce`, `--shuffle-options` (16 options per question), effective batch 8 and 16 epochs
(about 300 updates; with so few rows Laya's defaults would make about a dozen, which the Laya docs show can stay at chance).
The question is the plain list of the 16 labels (what `laya-train` builds from a CSV), not our long category descriptions: the
descriptions are about 300 tokens and would not fit the question budget.

## What is deliberately not here yet

- Hard styles (a misleading log line, two faults at once, a very long noisy log). The exam has them; we first see how far
  the plain styles go, so the exam stays honest.
- Faults that need a real database. The lock and dependency styles are simulated (`# simulated:` in the case header).
