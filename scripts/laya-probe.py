#!/usr/bin/env python3
"""Laya probe: how good is Laya, with no training, at naming the root cause of the accuracy cases?

Laya is a small local classifier (it reads text and picks one answer from a list). This script does
NOT change Log Analyzer. It reads the tool output that `make accuracy` kept for every case
(<run>/evidence/<case>/), asks a running Laya server for the cause, and compares Laya with the true
cause and with the rule-based mode. It uses only the Python standard library and sends nothing
anywhere except to the Laya server you name (default: this computer).

    make laya-probe                      (newest accuracy run that has tool output)
    python3 scripts/laya-probe.py --run ~/log-analyzer-accuracy-logs/20261201-101500

Exit code: 0 = the probe ran (read the verdict), 1 = it could not run, 2 = wrong usage.
See docs/LAYA.md.
"""
import argparse
import hashlib
import json
import os
import re
import socket
import statistics
import sys
import time
import urllib.error
import urllib.request
from datetime import datetime, timezone
from pathlib import Path

HERE = Path(__file__).resolve().parent
CATEGORY_FILE = HERE / "laya-categories.json"
QUESTION_ID = "cause"
# Two ways of asking. "default" leaves Laya's own limits alone. "wide" gives the option list and the
# evidence more room, because Laya cuts long option descriptions to fit a small budget without saying so.
CONFIGS = {"default": {}, "wide": {"max_len": 4096, "head_max_len": 768}}
STATE_CHAR_LIMIT = 50000  # Laya refuses a longer state (HTTP 413)


class LayaError(Exception):
    def __init__(self, kind, message):
        super().__init__(message)
        self.kind = kind  # unreachable | auth | too_big | bad_request | server | bad_answer


# ----------------------------------------------------------------------------- reading the cases

def logs_root():
    return Path(os.environ.get("ACC_LOGS_DIR") or "~/log-analyzer-accuracy-logs").expanduser()


def newest_run():
    """The newest run folder (they are named by date and time) that kept tool output, or None."""
    root = logs_root()
    if not root.is_dir():
        return None
    runs = sorted((p for p in root.iterdir() if p.is_dir() and (p / "evidence").is_dir()), key=lambda p: p.name)
    return runs[-1] if runs else None


def load_categories(path=CATEGORY_FILE):
    data = json.loads(Path(path).read_text(encoding="utf-8"))
    return data["instructions"], data["categories"]


def read_cases(root):
    """The cases in <root>/evidence (or <root> itself): returns (cases, skipped_names)."""
    root = Path(root)
    base = root / "evidence" if (root / "evidence").is_dir() else root
    cases, skipped = [], []
    for d in sorted(p for p in base.iterdir() if p.is_dir()):
        truth = d / "truth.txt"
        if not truth.is_file():
            skipped.append(d.name)
            continue

        def one(name, default=""):
            f = d / name
            return f.read_text(encoding="utf-8", errors="replace").strip() if f.is_file() else default

        outputs = []
        for f in sorted(d.iterdir()):
            m = re.match(r"^\d\d-(.+)\.txt$", f.name)
            if m and f.is_file():
                outputs.append((m.group(1), f.read_text(encoding="utf-8", errors="replace")))
        cases.append({"name": d.name, "set": one("set.txt", "dev") or "dev", "truth": one("truth.txt"),
                      "symptom": one("symptom.txt"), "rules": one("rules.txt", "-"), "outputs": outputs})
    return cases, skipped


def build_state(symptom, outputs):
    parts = ["Reported symptom: " + (symptom or "(none given)"), ""]
    for tool, text in outputs:
        parts += ["### " + tool, text.rstrip("\n"), ""]
    return "\n".join(parts).rstrip("\n") + "\n"


# ----------------------------------------------------------------------------- talking to Laya

def _request(url, key, body=None, timeout=300):
    headers = {"Content-Type": "application/json"}
    if key:
        headers["Authorization"] = "Bearer " + key
    data = json.dumps(body).encode("utf-8") if body is not None else None
    req = urllib.request.Request(url, data=data, headers=headers, method="POST" if body is not None else "GET")
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return json.loads(r.read().decode("utf-8"))
    except urllib.error.HTTPError as e:
        detail = e.read().decode("utf-8", errors="replace")[:300]
        if e.code in (401, 403):
            raise LayaError("auth", "Laya refused the key (HTTP %d). Give the right one with --key-file." % e.code)
        if e.code == 413:
            raise LayaError("too_big", "Laya refused the request as too large: " + detail)
        if e.code in (400, 422):
            raise LayaError("bad_request", "Laya refused the request (HTTP %d): %s" % (e.code, detail))
        raise LayaError("server", "Laya answered HTTP %d: %s" % (e.code, detail))
    except (urllib.error.URLError, ConnectionError, socket.timeout, TimeoutError, OSError) as e:
        raise LayaError("unreachable", "Laya is not reachable at %s (%s)" % (url, getattr(e, "reason", e)))
    except json.JSONDecodeError:
        raise LayaError("server", "Laya answered something that is not JSON")


def ask(base_url, key, model, instructions, categories, state, config, timeout):
    body = {"state": state, "model": model,
            "questions": {QUESTION_ID: {"type": "choice", "instructions": instructions, "criteria": categories}}}
    body.update(config)
    t0 = time.monotonic()
    resp = _request(base_url + "/v1/systemone", key, body, timeout)
    ms = (time.monotonic() - t0) * 1000
    try:
        ans = resp["answers"][QUESTION_ID]
        label, probs = ans["choice"], ans["probabilities"]
    except (KeyError, TypeError):
        raise LayaError("bad_answer", "Laya's answer does not have the expected shape")
    if label not in categories:
        raise LayaError("bad_answer", "Laya answered %r, which is not one of the categories" % (label,))
    usage = resp.get("usage") or {}
    ranked = sorted(probs.items(), key=lambda kv: -kv[1])
    return {"label": label, "conf": float(probs.get(label, 0.0)), "ms": ms,
            "truncated": bool(usage.get("truncated")) or (usage.get("state_tokens_dropped") or 0) > 0,
            "checkpoint": (resp.get("routing") or {}).get("model"), "top3": [[k, round(v, 4)] for k, v in ranked[:3]]}


# ----------------------------------------------------------------------------- scoring

def pct(n, d):
    return "n/a" if d == 0 else "%d/%d = %d%%" % (n, d, round(100.0 * n / d))


def accuracy(rows, field):
    """rows: list of dicts; field 'laya' or 'rules' holds a label."""
    return sum(1 for r in rows if r[field] == r["truth"]), len(rows)


def score_config(cases, results):
    """Join cases with the Laya results of one config: returns (scored_rows, not_scored)."""
    rows, bad = [], []
    for c in cases:
        r = results.get(c["name"])
        if r is None or "error" in r:
            bad.append((c["name"], (r or {}).get("error", "no tool output was saved for this case")))
            continue
        rows.append({"case": c["name"], "set": c["set"], "truth": c["truth"], "rules": c["rules"],
                     "laya": r["label"], "conf": r["conf"], "truncated": r["truncated"], "ms": r["ms"]})
    return rows, bad


def choose_config(cases, per_config):
    """Pick the config with the best accuracy on the DEV cases only (ties: default). None if impossible."""
    best, best_acc = None, -1.0
    for name in CONFIGS:
        if name not in per_config:
            continue
        rows, _ = score_config(cases, per_config[name])
        dev = [r for r in rows if r["set"] == "dev"]
        if not dev:
            continue
        right, total = accuracy(dev, "laya")
        if right / total > best_acc:
            best, best_acc = name, right / total
    return best


def evaluate_bar(rows, a):
    """The bar a classifier must clear to be worth adding as a second opinion (set before the run)."""
    held = [r for r in rows if r["set"] == "heldout"]
    conf = [r for r in rows if r["conf"] >= a.confident_at]
    crit = []
    hr, ht = accuracy(held, "laya")
    crit.append(("held-out accuracy at least %d%%" % round(a.bar_accuracy * 100), pct(hr, ht),
                 None if ht == 0 else hr / ht >= a.bar_accuracy))
    cr, ct = accuracy(conf, "laya")
    if ct < a.min_confident:
        crit.append(("when confident (%d%% or more), right at least %d%% of the time" % (round(a.confident_at * 100), round(a.bar_confident_accuracy * 100)),
                     "%s (too few confident answers to judge: need %d)" % (pct(cr, ct), a.min_confident), None))
    else:
        crit.append(("when confident (%d%% or more), right at least %d%% of the time" % (round(a.confident_at * 100), round(a.bar_confident_accuracy * 100)),
                     pct(cr, ct), cr / ct >= a.bar_confident_accuracy))
    crit.append(("confident on at least %d%% of the cases" % round(a.bar_coverage * 100), pct(ct, len(rows)),
                 None if not rows else ct / len(rows) >= a.bar_coverage))
    met = all(v is True for _, _, v in crit)
    return crit, met


def build_report(a, health, cases, skipped, per_config, chosen, how_chosen, categories, instructions, notes):
    rows, bad = score_config(cases, per_config[chosen])
    out = []
    w = out.append
    w("# Laya probe")
    w("")
    w("Date: %s. Laya checkpoint asked for: %s%s. Server: %s." % (
        datetime.now(timezone.utc).strftime("%Y-%m-%d %H:%M UTC"), a.model,
        " (revision %s)" % health["revisions"].get(a.model) if health and isinstance(health.get("revisions"), dict) and health["revisions"].get(a.model) else "", a.url))
    w("Category descriptions: scripts/laya-categories.json, fingerprint %s (the same definitions the AI models are given, unchanged)." %
      hashlib.sha256((instructions + json.dumps(categories, sort_keys=True)).encode()).hexdigest()[:12])
    w("Way of asking used for the numbers below: **%s** (%s). %s" % (chosen, json.dumps(CONFIGS[chosen]) if CONFIGS[chosen] else "Laya's own limits", how_chosen))
    w("")
    w("## Answers, case by case")
    w("")
    w("| case | set | true cause | rule-based | Laya | Laya sure |  |")
    w("|---|---|---|---|---|---|---|")
    for r in sorted(rows, key=lambda r: (r["set"], r["case"])):
        mark = "right" if r["laya"] == r["truth"] else "WRONG"
        if r["truncated"]:
            mark += ", read only part of the text"
        w("| %s | %s | %s | %s | %s | %d%% | %s |" % (r["case"], r["set"], r["truth"], r["rules"], r["laya"], round(r["conf"] * 100), mark))
    for name, why in bad:
        w("| %s |  |  |  | not scored |  | %s |" % (name, why))
    w("")
    w("## Numbers")
    w("")
    for title, sel in (("all cases", rows), ("dev cases (used to choose the way of asking)", [r for r in rows if r["set"] == "dev"]),
                       ("held-out cases (never used to choose anything)", [r for r in rows if r["set"] == "heldout"])):
        lr, lt = accuracy(sel, "laya")
        rr, rt = accuracy(sel, "rules")
        maj = max([sum(1 for r in sel if r["truth"] == t) for t in {r["truth"] for r in sel}] or [0])
        w("- %s: Laya %s, rule-based %s, always guessing the most common cause %s" % (title, pct(lr, lt), pct(rr, rt), pct(maj, len(sel))))
    both = sum(1 for r in rows if r["laya"] == r["truth"] and r["rules"] == r["truth"])
    only_l = sum(1 for r in rows if r["laya"] == r["truth"] and r["rules"] != r["truth"])
    only_r = sum(1 for r in rows if r["laya"] != r["truth"] and r["rules"] == r["truth"])
    neither = len(rows) - both - only_l - only_r
    w("- Laya and the rule-based mode together: both right %d, only Laya right %d, only rule-based right %d, both wrong %d" % (both, only_l, only_r, neither))
    agree = [r for r in rows if r["laya"] == r["rules"]]
    w("- They gave the same answer in %s; that answer was right in %s" % (pct(len(agree), len(rows)), pct(sum(1 for r in agree if r["laya"] == r["truth"]), len(agree))))
    for lo, hi, label in ((0.8, 1.01, "sure (80% or more)"), (0.5, 0.8, "fairly sure (50% to 80%)"), (0.0, 0.5, "unsure (under 50%)")):
        sel = [r for r in rows if lo <= r["conf"] < hi]
        lr, lt = accuracy(sel, "laya")
        w("- When Laya was %s: right in %s" % (label, pct(lr, lt)))
    cut = sum(1 for r in rows if r["truncated"])
    if cut:
        w("- %d cases were longer than Laya's reading window, so it saw only part of the text" % cut)
    ms = sorted(r["ms"] for r in rows)
    if ms:
        w("- Time per answer: median %d ms, longest %d ms" % (statistics.median(ms), ms[-1]))
    held_n = len([r for r in rows if r["set"] == "heldout"])
    if held_n:
        w("- Sample size: %d held-out cases, so one case moves a held-out percentage by about %d points" % (held_n, round(100 / held_n)))
    other = [n for n in per_config if n != chosen]
    for n in other:
        orows, _ = score_config(cases, per_config[n])
        if orows:
            lr, lt = accuracy(orows, "laya")
            w("- For comparison, the way of asking that was not chosen (%s): %s on all cases (not used for any decision)" % (n, pct(lr, lt)))
    w("")
    w("## The bar")
    w("")
    w("Set before the run. Change it only before you look at results, never after.")
    w("")
    crit, met = evaluate_bar(rows, a)
    for i, (text, value, ok) in enumerate(crit, 1):
        w("%d. %s: %s, %s" % (i, text, value, "NOT ENOUGH DATA" if ok is None else ("met" if ok else "NOT met")))
    w("")
    w("**Bar met: %s.**" % ("YES" if met else "NO"))
    w("")
    w("## What this does and does not tell you")
    w("")
    w("- It measures Laya as it comes, with no training. A low result says Laya needs training for this job, not that the idea is wrong.")
    w("- The cases are the project's own, so they say little about other people's clusters.")
    w("- It compares Laya with the rule-based mode, which is free. Whether Laya agrees with an AI model's answer is measured later, only if this bar is met.")
    w("- Held-out rule: if you change scripts/laya-categories.json after seeing held-out results, those results no longer count.")
    if skipped:
        w("- Folders without a truth.txt were skipped: %s" % ", ".join(skipped))
    for n in notes:
        w("- " + n)
    w("")
    return "\n".join(out) + "\n", met, rows


# ----------------------------------------------------------------------------- main

def main(argv=None):
    ap = argparse.ArgumentParser(description="Test Laya (a local classifier) on the tool output kept by `make accuracy`.")
    ap.add_argument("--run", help="an accuracy run folder (it holds evidence/), or the evidence folder itself. Default: the newest run in $ACC_LOGS_DIR (default ~/log-analyzer-accuracy-logs) that has tool output")
    ap.add_argument("--url", default="http://127.0.0.1:8000", help="the running Laya server (default %(default)s)")
    ap.add_argument("--key-file", help="file holding the Laya key, if the server needs one (LAYA_API_KEY)")
    ap.add_argument("--model", default="english", help="Laya checkpoint: english (default), multilingual or typed-decisions")
    ap.add_argument("--config", choices=["auto", "default", "wide"], default="auto",
                    help="auto (default): try both ways of asking, keep the one that does best on the dev cases")
    ap.add_argument("--set", choices=["all", "dev", "heldout"], default="all", help="which cases to use")
    ap.add_argument("--out", help="where to write laya-probe.md and laya-probe.json (default: the run folder)")
    ap.add_argument("--timeout", type=int, default=300, help="seconds to wait for one answer (default %(default)s)")
    ap.add_argument("--confident-at", type=float, default=0.8)
    ap.add_argument("--bar-accuracy", type=float, default=0.70)
    ap.add_argument("--bar-confident-accuracy", type=float, default=0.90)
    ap.add_argument("--bar-coverage", type=float, default=0.50)
    ap.add_argument("--min-confident", type=int, default=5)
    a = ap.parse_args(argv)
    a.url = a.url.rstrip("/")

    if a.run:
        run = Path(a.run).expanduser()
    else:
        run = newest_run()
        if run is None:
            print("probe: no accuracy run with tool output was found in %s. Run `make accuracy` first (it keeps the tool output), or give --run FOLDER." % logs_root())
            return 1
        print("Using the newest accuracy run: %s" % run)
    if not run.is_dir():
        print("probe: %s is not a folder. Run `make accuracy` first (it keeps the tool output)." % run)
        return 1
    try:
        cases, skipped = read_cases(run)
    except OSError as e:
        print("probe: cannot read %s: %s" % (run, e))
        return 1
    if a.set != "all":
        cases = [c for c in cases if c["set"] == a.set]
    if not cases:
        print("probe: no cases with tool output in %s. Run `make accuracy` (it keeps the tool output of every case)." % run)
        return 1
    instructions, categories = load_categories()
    unknown = sorted({c["truth"] for c in cases} - set(categories))
    if unknown:
        print("probe: the cases name causes that scripts/laya-categories.json does not have: %s" % ", ".join(unknown))
        return 1
    key = Path(a.key_file).expanduser().read_text().strip() if a.key_file else ""

    # 1. Is Laya there, and does it answer a trivial question? Failing here costs seconds, not a long run.
    try:
        health = _request(a.url + "/health", key, None, 30)
    except LayaError as e:
        print("probe: " + str(e))
        if e.kind == "unreachable":
            print("Start Laya first. The commands are in docs/LAYA.md (section: Start Laya).")
        return 1
    print("Laya answers: status %s, loaded %s" % (health.get("status"), health.get("loaded")))
    names = list(CONFIGS) if a.config == "auto" else [a.config]
    try:
        ask(a.url, key, a.model, instructions, categories, "Reported symptom: test\n", CONFIGS[names[0]], a.timeout)
    except LayaError as e:
        print("probe: Laya did not answer a test question: " + str(e))
        return 1

    # 2. Ask every case, once per way of asking.
    per_config = {n: {} for n in names}
    for n in names:
        print("== asking %d cases (way of asking: %s)" % (len(cases), n))
        for c in cases:
            if not c["outputs"]:
                continue  # no tool output saved: listed as not scored
            state = build_state(c["symptom"], c["outputs"])
            if len(state) > STATE_CHAR_LIMIT:
                per_config[n][c["name"]] = {"error": "text longer than Laya's request limit (%d characters)" % STATE_CHAR_LIMIT}
                continue
            try:
                per_config[n][c["name"]] = ask(a.url, key, a.model, instructions, categories, state, CONFIGS[n], a.timeout)
            except LayaError as e:
                if e.kind in ("unreachable", "auth"):
                    print("probe: " + str(e))
                    return 1
                per_config[n][c["name"]] = {"error": str(e)}
            print("   %-28s %s" % (c["name"], per_config[n][c["name"]].get("label") or "ERROR: " + per_config[n][c["name"]]["error"]))

    # 3. Choose the way of asking on dev cases only, then report.
    notes = []
    if a.config == "auto":
        chosen = choose_config(cases, per_config)
        if chosen is None:
            print("probe: automatic choice needs scored dev cases, and there are none (a held-out-only run?). Pick one with --config default or --config wide.")
            return 1
        how = "Chosen automatically on the dev cases only (ties go to default), so the held-out numbers are not tuned."
    else:
        chosen, how = a.config, "Chosen by you with --config."
    if not any("label" in r for r in per_config[chosen].values()):
        print("probe: Laya could not answer any case. First error: %s" % next((r["error"] for r in per_config[chosen].values() if "error" in r), "none"))
        return 1
    report, met, rows = build_report(a, health, cases, skipped, per_config, chosen, how, categories, instructions, notes)
    outdir = Path(a.out).expanduser() if a.out else run
    try:
        outdir.mkdir(parents=True, exist_ok=True)
        (outdir / "laya-probe.md").write_text(report, encoding="utf-8")
        (outdir / "laya-probe.json").write_text(json.dumps({
            "date": datetime.now(timezone.utc).isoformat(timespec="seconds"), "url": a.url, "model": a.model, "chosen_config": chosen,
            "configs": CONFIGS, "health": health, "bar_met": met,
            "thresholds": {"confident_at": a.confident_at, "accuracy": a.bar_accuracy, "confident_accuracy": a.bar_confident_accuracy,
                           "coverage": a.bar_coverage, "min_confident": a.min_confident},
            "results": per_config}, indent=2), encoding="utf-8")
    except OSError as e:
        print("probe: could not write the results into %s: %s" % (outdir, e))
        print(report)
        return 1
    print()
    print(report)
    print("written: %s and %s" % (outdir / "laya-probe.md", outdir / "laya-probe.json"))
    return 0


if __name__ == "__main__":
    sys.exit(main())
