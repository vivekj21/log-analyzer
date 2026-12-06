# Laya: tried as shipped, then trained

Back to the [README](../README.md).

Laya is a small program that reads a text and picks one answer from a list. It runs on a normal computer and says how sure it is. In December 2026 it was tested as a possible **optional second opinion**: after the AI model names the cause of a problem, Laya names it too, and the report says whether they agree.

The bar was written down before the first run. Laya, used as it comes, did not reach it. It was then trained on labelled cases from this project: on a small fresh exam of five shapes it reached the bar, but on two older, broader exams it did not (see [Second try](#second-try-trained-on-cases-from-this-project)). **Status: Log Analyzer does not use Laya yet.** Nothing in the product calls it, and the trained weights are not published. This page records what was done, what was seen and why, so that anyone can check it, repeat it, or pick it up again.

## First try: result

| | all 33 cases | 11 held-out cases |
|---|---|---|
| Laya, `english` model | 5 right (15%) | 1 right (9%) |
| Laya, `typed-decisions` model | 9 right (27%) | 1 right (9%) |
| The built-in rule-based mode | 9 right (27%) | 2 right (18%) |
| Always guessing the most common cause | 4 right (12%) | 2 right (18%) |

The bar, written down before the first run:

1. Right on at least 70% of the held-out cases.
2. When Laya says it is at least 80% sure, right at least 90% of the time.
3. At least 80% sure on half of the cases or more.

Neither model met any of the three. Laya was never 80% sure: its highest confidence was 72% (`english`) and 28% (`typed-decisions`).

The full reports, case by case: [english](laya-results/2026-12-02-english.md), [typed-decisions](laya-results/2026-12-02-typed-decisions.md).

## First try: Laya as shipped, what was done

- The masked tool output that the rule-based mode collected from each of the 33 test apps of the [accuracy run](ACCURACY.md) was kept, with the known cause beside it.
- A Laya server (version 0.5.10, on a laptop CPU, no graphics card) was asked one question per case: which of the 16 causes explains the problem. The cause descriptions are the same ones the AI models get, unchanged.
- Two Laya models and two ways of asking were tried (Laya's own limits, and a wider reading window). The way of asking was chosen on the dev cases only, so the held-out numbers are not tuned.
- The code that did this is `scripts/laya-probe.py`, from commit `bf84160`.

## First try: why it did not work out

- **Laya was not trained for this job.** Its own pages say the shipped models work without training, but that accuracy rises when they are adapted with examples from your own area. They were used as shipped.
- **The answers collapsed onto a few causes.** With the `english` model, 22 of 33 answers were `DEPENDENCY_DOWN`. The `typed-decisions` model spread its answers over 11 causes, mostly wrongly. Laya was right most often where the text names the cause directly, for example an out-of-memory kill or an unschedulable pod.
- **It was not a question of text length.** With the wider window Laya read every case in full, and the result was no better.
- **It was never sure.** A second opinion is only useful if "agrees" and "disagrees" mean something, and with confidence this low they would not.
- **Few labelled cases existed.** Laya describes a lighter way to adapt it with labelled examples. Its pages give a floor of 35 rows for that to work at all, and a few hundred before a decision rule built on its confidence can be trusted. There were 33 cases, 22 of them dev. For scale: Laya's own `typed-decisions` model was fine-tuned on 6,000 labelled decisions, and a community fine-tune of Laya used about 43,000 items.

## First try: what it does not show

- It says nothing about Laya adapted with labelled examples or fine-tuned. This was not tried in the first round, because the labelled data it needs is far larger than the 33 cases. Laya ships its own tools for it (a command-line trainer, `laya-train`, and a notebook for Kaggle's free GPUs), so anyone with enough labelled cases can try.
- The 33 cases are the project's own small test apps, so the result may differ on other clusters.
- The server reported the same revision identifier for both models, so the reports alone cannot confirm that the second run used different weights. The answers did differ.
- Other classifiers were not tested. Whether Laya agrees with an AI model's answer was not measured, because the bar was not met.

## Second try: trained on cases from this project

**Where the data comes from.** Not from production, and not made-up text. A script (`scripts/gen_training_cases.py`) writes 345 small broken apps: 28 ways a fault looks, in several variants each (other names, numbers, ports, images, log lines), covering all 16 causes. Each app was deployed on a real k3d cluster, and the evidence is what Log Analyzer's own rule-based collector read from that cluster (pods, events, describe, logs, the Service a failing pod tried to reach). The cause of each case is known because the fault was put there on purpose. A few styles are simulated: a database lock or a dependency that is down is shown by an app that prints the error lines, not by a real database (marked `# simulated:` in the case file). The exams are written by hand, separately, and never trained on.

**Training.** Laya's own trainer (`laya-train`) on a free Kaggle GPU, 312 training rows and 105 validation rows, three seeds, the best seed chosen on validation only. Confidence was calibrated on separate cases, so that "80% sure" means about 80% right. Details: [training/README.md](../training/README.md).

**Result on the clean exam (15 cases, read once).**

| | |
|---|---|
| Right | 13 of 15 (87%) |
| Wrong and at least 80% sure | 0 (the two wrong answers were 57% and 71% sure) |
| The three bars above | all met |

By shape: `DEPENDENCY_DOWN` 3/3, `DNS_FAIL` 3/3, `OOM_KILLED` 3/3, `SERVICE_MISROUTE` 4/6. 
**The same model on the older exams.** Both were read before, so they are checks, not clean results.

| Exam | Right | 80%-sure answers right | Wrong and 80% sure |
|---|---|---|---|
| Exam 2 (17 cases) | 14 (82%) | 12 of 15 | 2 |
| First exam (33 cases) | 24 (73%); the 11 held-out: 6 (55%) | 23 of 28 | 3 |

Bar 2 is not met on either, and bar 1 is not met on the held-out cases of the first exam. The previous training run scored 15 of 17 on exam 2 and the first run 28 of 33 on the first exam, so training for the five exam-3 shapes did not carry over to the broader exams. The exam-3 result alone is therefore not enough to call the model good.

**What this does not show.**

- 15 cases is small: one case is 7 points. The exam covers five shapes, not all 16 causes. The broader older exams above are the better guide to how it does on shapes it was not tuned for.
- Both misses are a Service selector typo or version mismatch. In one, the evidence the collector keeps reads exactly like a dependency that is down, so no model could tell them apart from it. A fix would change the collector, not the model.
- The five shapes were chosen after an earlier exam showed them to be weak, and the training data was extended for them. The exam itself is fresh, but the project was not blind to those shapes.
- It was not tried on clusters other than the project's own test cluster, and it was not compared with an AI model's answer.

**What would make it usable.** A model that meets the bar on a broad, fresh exam (not only five shapes), then wiring it in as an optional second opinion and a way to ship the weights. None of these is done.

## What would change the decision

A second opinion that agrees with the AI model's answer is only worth adding if it is right on a larger exam from other clusters, with the same bar. The trained model met the bar on a narrow exam of 15 cases from the project's own test cluster and missed it on two broader older ones; that is a reason to keep working on the data, not yet a reason to ship. More labelled cases and cases from other clusters are the real limit. `--save-tool-output` keeps the same evidence for any cluster you investigate.

## Repeat or extend the test

It is free and runs on your own computer. Nothing is sent anywhere except to the Laya server you start. Laya itself downloads its model from Hugging Face the first time it starts, and its Docker guide asks for 8 GB of memory and 10 GB of disk. Python 3.10 or newer is needed.

1. Keep the tool output of the test apps (needs `k3d`, `docker` and `kubectl`):

   ```bash
   env -u GEMINI_API_KEY ACC_SAVE=0 make accuracy
   ```

   `env -u GEMINI_API_KEY` means no AI service is asked. `ACC_SAVE=0` leaves `accuracy/RESULTS.md` untouched. The run prints where it saved the tool output. That folder describes the test cluster, so treat it as sensitive.

2. Start Laya in a second terminal:

   ```bash
   python3 -m venv ~/laya-venv
   ~/laya-venv/bin/pip install "laya[serve]==0.5.10"
   LAYA_HOST=127.0.0.1 LAYA_MODELS=english ~/laya-venv/bin/laya-serve
   ```

   Laya is ready when it prints a line that holds `http://127.0.0.1:8000`. For the other model, start it with `LAYA_MODELS=typed-decisions`.

3. Run the probe:

   ```bash
   make laya-probe
   ```

   It uses the newest accuracy run that kept tool output and writes `laya-probe.md` and `laya-probe.json` into that run folder. Add `LAYA_ARGS="--model typed-decisions"` for the other model. The files are replaced each time, so copy them first if you want to keep both.

The probe is tested against a fake Laya server (`make check-laya-probe`, part of `make ci`), and it has also been run against a real Laya 0.5.10, which gave the results above.

## Files

| File | What it is |
|---|---|
| `scripts/laya-probe.py` | The probe. Python standard library only. |
| `scripts/laya-categories.json` | The 16 causes, with the same descriptions the AI models get. A check fails if this file and the Go code drift apart. |
| `scripts/fake_laya_server.py`, `scripts/check-laya-probe.sh` | A fake Laya and the check that tests the probe with it. |
| `laya-results/` | The two reports quoted above, unchanged. |
| `--save-tool-output DIR` | The option that keeps the tool output of a cluster investigation. See [CONFIG.md](CONFIG.md). |

---

*Laya is a separate project under the Apache 2.0 license, and Log Analyzer is not affiliated with it. Check Laya's own pages for its current install steps and for how to adapt it.*
