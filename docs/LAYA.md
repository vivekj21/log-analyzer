# Laya: a free test of a second opinion

Back to the [README](../README.md).

**Status: a test only.** Log Analyzer does not use Laya yet. This page shows how to find out, for free and on your own computer, whether Laya would be a good second opinion. The answer decides whether we build it in.

## What is Laya, and why test it

Laya is a small program that reads a text and picks **one answer from a list**. It does not write text, and it runs on a normal computer without a graphics card. It also says how sure it is.

The idea: after the AI model names the cause of a problem, Laya names it too, from the same evidence. The report would then say "a second program agrees" or "a second program disagrees". It would be a hint to look closer. It would never change the model's answer.

Laya has not been trained for Kubernetes problems. So we do not guess. We test it on the project's own test apps, where the true cause is known, and compare it with the built-in rules.

## What the test costs

- **No money.** No AI service is called and no key is needed.
- **No data leaves your computer.** The test only talks to a Laya you start on your own computer. The one download is Laya's own model, from Hugging Face, the first time Laya starts. No account is needed.
- **Disk and memory.** Laya's own Docker guide asks for 8 GB of memory and 10 GB of free disk. Python 3.10 or newer is needed.
- **Time.** The first start takes several minutes (the model is downloaded). After that, one answer takes a moment.

## Step 1: Keep the tool output of the test apps

Run this in your `log_analyzer` folder. It starts the test apps on a throwaway k3d cluster and keeps what the built-in rules collected from each one:

```bash
env -u GEMINI_API_KEY ACC_SAVE=0 make accuracy
```

- `env -u GEMINI_API_KEY` makes sure no AI service is asked, so the run is free.
- `ACC_SAVE=0` keeps your committed scorecard (`accuracy/RESULTS.md`) untouched.
- It needs `k3d`, `docker` and `kubectl`, like any `make accuracy`.

At the end it prints where it saved the tool output: a folder named `evidence` inside the run folder. Each case has its own folder there. The text is masked, and the folder is private to you. Treat it as sensitive, because it describes the test cluster.

## Step 2: Start Laya

In a second terminal:

```bash
python3 -m venv ~/laya-venv
~/laya-venv/bin/pip install "laya[serve]==0.5.10"
LAYA_HOST=127.0.0.1 LAYA_MODELS=english ~/laya-venv/bin/laya-serve
```

- `0.5.10` is the Laya version this guide was written against. Another version may answer in another shape.
- `LAYA_HOST=127.0.0.1` makes Laya listen on this computer only.
- `LAYA_MODELS=english` loads only the English model. The test messages are English.
- Leave the terminal open. Laya is ready when it prints a line that holds `http://127.0.0.1:8000`. If you use another address, give it to the probe with `LAYA_ARGS="--url http://HOST:PORT"`.

## Step 3: Run the probe

Back in your `log_analyzer` folder:

```bash
make laya-probe
```

It uses the newest accuracy run that kept tool output. It asks Laya about every case, twice (two ways of asking, see below), and writes `laya-probe.md` and `laya-probe.json` into the run folder. It also prints the report.

To test another Laya model, restart Laya with `LAYA_MODELS=typed-decisions` and run:

```bash
make laya-probe LAYA_ARGS="--model typed-decisions"
```

The files are replaced each time, so copy `laya-probe.md` first if you want to keep both.

## How to read the result

The report has four parts:

1. **Case by case.** The true cause, the built-in rules' answer, Laya's answer and how sure Laya was.
2. **Numbers.** How often Laya, and the built-in rules, were right. Also how often Laya was right when it was sure, and whether it read the whole text.
3. **The bar.** Three plain conditions, written before the run: Laya must be right on enough held-out cases, right when it says it is sure, and sure often enough to be useful. The report says **Bar met: YES** or **NO**.
4. **What this does and does not tell you.** Read it. The test cases are few, so one case moves a percentage a lot.

The two ways of asking:

- **default** leaves Laya's own limits alone.
- **wide** gives Laya more room, because Laya cuts long option texts to fit a small budget and does not say so.

The probe chooses between them using the **dev** cases only, never the held-out ones. This keeps the held-out numbers honest. The same rule is in [accuracy/README.md](../accuracy/README.md): a bad held-out result is a finding, not a reason to tune.

## What happens next

- **Bar met.** We add Laya as an optional second program that you start yourself, behind a flag such as `--classifier-url`. The report would show "agrees" or "disagrees", and name Laya. Nothing changes for people who do not use it.
- **Bar not met.** We do not add it. We write the result in the [roadmap](ROADMAP.md). A test that says "not good enough yet" is a good result too. Laya can be trained for a job, and training needs many labelled examples. The tool output kept by this test, with the known causes beside it, is the start of such a set.

## Files

| File | What it is |
|---|---|
| `scripts/laya-probe.py` | The probe. Python standard library only. |
| `scripts/laya-categories.json` | The 16 causes, with the same descriptions the AI models get. A check fails if this file and the Go code drift apart. |
| `scripts/fake_laya_server.py`, `scripts/check-laya-probe.sh` | A fake Laya and the check that tests the probe with it (`make check-laya-probe`, part of `make ci`). |
| `--save-tool-output DIR` | The option that keeps the tool output of a cluster investigation. See [CONFIG.md](CONFIG.md). |

---

*Limits of this page.* The probe is tested against a fake Laya that answers in the shape Laya documents (its HTTP API page for version 0.5.10). It has not been run against a real Laya server by the project yet, so the first real run may show a difference. If it does, the probe says so plainly and stops. Laya is a separate project under the Apache 2.0 license; Log Analyzer is not affiliated with it. Check Laya's own pages for its current install steps.
