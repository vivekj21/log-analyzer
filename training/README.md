# Laya training experiment

**What this is for.** Laya is the small local classifier we tested as a free second opinion (docs/LAYA.md). Used as it
comes ("zero-shot") it was not good enough to adopt. This folder is the first part of an experiment to *train* it
(fine-tune it: teach it from examples) on tool output from broken apps whose cause we know.

This is a separate experiment. It does not change the product, the Go code or the published scorecard.

## The plan, in five parts

| Part | What | State |
|---|---|---|
| A | Write many labelled broken apps (`training/cases/`) and collect the tool output they produce | this folder |
| B | The exam: the existing 33 cases in `accuracy/cases/`, never trained on | already exists |
| C | Turn the collected evidence into one training file | later |
| D | Train on Kaggle (free GPU) | later |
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
make gen-training-cases      # rewrite training/cases/ (108 cases: 27 styles x 4 variants, all 16 categories)
make check-training-cases    # free, no cluster: generator output matches, valid YAML, exam not reused, same checks as accuracy cases
ACC_CASES_DIR=training/cases ACC_CASES="t-oom-01 t-dns-01" ACC_VALIDATE_ONLY=1 ./scripts/accuracy.sh   # optional: try a few cases first
make training-evidence       # run the cases in batches and keep the evidence in ~/laya-training/evidence/
```

`make training-evidence` needs Docker, k3d and kubectl (like `make accuracy`), but **no model and no key**. It runs the
rule-based mode only and explicitly ignores `GEMINI_API_KEY`. It can be stopped and started again: cases already collected
are skipped, and cases whose fault did not show up are listed at the end so you can run it again for them.
Something like 15 cases per batch, a few minutes each; the whole set takes roughly one to two hours.

Never edit a file in `training/cases/` by hand: change `scripts/gen_training_cases.py` and run `make gen-training-cases`.
The CI check fails if the two differ.

## What is deliberately not here yet

- Hard styles (a misleading log line, two faults at once, a very long noisy log). The exam has them; we first see how far
  the plain styles go, so the exam stays honest.
- Faults that need a real database. The lock and dependency styles are simulated (`# simulated:` in the case header).
