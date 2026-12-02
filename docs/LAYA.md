# Laya: tried, not adopted

Back to the [README](../README.md).

Laya is a small program that reads a text and picks one answer from a list. It runs on a normal computer and says how sure it is. In December 2026 we tested it as a possible **optional second opinion**: after the AI model names the cause of a problem, Laya names it too, and the report says whether they agree.

We set the bar before running the test. Laya, used as it comes, did not reach it, so Log Analyzer does not use Laya. This page records what we did, what we saw and why, so that anyone can check it, repeat it, or pick it up again.

## Result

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

## What we did

- We kept the masked tool output that the rule-based mode collected from each of the 33 test apps of the [accuracy run](ACCURACY.md), with the known cause beside it.
- We asked a Laya server (version 0.5.10, on a laptop CPU, no graphics card) one question per case: which of the 16 causes explains the problem. The cause descriptions are the same ones the AI models get, unchanged.
- We tried two Laya models and two ways of asking (Laya's own limits, and a wider reading window). The way of asking was chosen on the dev cases only, so the held-out numbers are not tuned.
- The code that did this is `scripts/laya-probe.py`, from commit `bf84160`.

## Why it did not work out

- **Laya was not trained for this job.** Its own pages say the shipped models work without training, but that accuracy rises when they are adapted with examples from your own area. We used them as shipped.
- **The answers collapsed onto a few causes.** With the `english` model, 22 of 33 answers were `DEPENDENCY_DOWN`. The `typed-decisions` model spread its answers over 11 causes, mostly wrongly. Laya was right most often where the text names the cause directly, for example an out-of-memory kill or an unschedulable pod.
- **It was not a question of text length.** With the wider window Laya read every case in full, and the result was no better.
- **It was never sure.** A second opinion is only useful if "agrees" and "disagrees" mean something, and with confidence this low they would not.
- **We have few labelled cases.** Laya describes a lighter way to adapt it with labelled examples. Its pages give a floor of 35 rows for that to work at all, and a few hundred before a decision rule built on its confidence can be trusted. We have 33 cases, 22 of them dev. For scale: Laya's own `typed-decisions` model was fine-tuned on 6,000 labelled decisions, and a community fine-tune of Laya used about 43,000 items.

## What this does not show

- It says nothing about Laya adapted with labelled examples or fine-tuned. We did not try that, because the labelled data it needs is far larger than our 33 cases. Laya ships its own tools for it (a command-line trainer, `laya-train`, and a notebook for Kaggle's free GPUs), so anyone with enough labelled cases can try.
- The 33 cases are the project's own small test apps, so the result may differ on other clusters.
- The server reported the same revision identifier for both models, so the reports alone cannot confirm that the second run used different weights. The answers did differ.
- Other classifiers were not tested. Whether Laya agrees with an AI model's answer was not measured, because the bar was not met.

## What would change the decision

A classifier, Laya adapted with labelled examples or another one, that meets the same bar on the held-out cases. The needed data is what the accuracy run already keeps, and `--save-tool-output` keeps the same for any cluster you investigate. More labelled cases are the real limit.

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
