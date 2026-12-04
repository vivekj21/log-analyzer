#!/usr/bin/env python3
"""Builds the Laya training files from the tool output that `make training-evidence` (and `make accuracy`) kept.
Plain Python 3, standard library only. Nothing is sent anywhere. See training/README.md.

    python3 scripts/build_laya_dataset.py                       (the usual way: make laya-dataset)
    python3 scripts/build_laya_dataset.py --train-evidence ~/laya-training/evidence \
        --exam-evidence ~/log-analyzer-accuracy-logs/<run>/evidence --out ~/laya-training/dataset

It writes, in --out:
  train.csv   text,label   the training rows
  valid.csv   text,label   rows held back to calibrate and to check the training (the highest-numbered variants of every style)
  exam.csv    text,label   the 33 accuracy cases. NEVER train on this file: it is the final exam
  meta.csv    one line per row: file, case, style, variant, characters, set (dev or heldout for the exam rows)
  preview.md  the digest of one case of every style, for a human to read

WHY A DIGEST. Laya's English model reads about 512 tokens (roughly 2,000 characters). The raw tool output of a case is
usually longer (median 3,400 characters) and is mostly boilerplate. The digest keeps what points at a cause (pod state and
restarts, warning events, exit codes, limits, probes, the config objects a pod names, the last distinct log lines) and drops the rest.
It is the same text at training time and at test time. It also removes what would give the answer away without being evidence:
  - the namespace name (la-acc-<case name>: "la-acc-oom" says "oom"), the node name, pod hashes, IP addresses, ages, times.
"""
import argparse
import csv
import os
import re
import sys
from pathlib import Path

TOTAL_CHARS = 1800            # about 500 tokens: what the English model reads
SECTION_CHARS = {"symptom": 130, "pods": 230, "events": 640, "details": 420, "logs": 380, "service": 110}

NODE_RE = re.compile(r"k3d-la-acc-[0-9]+-(?:server|agent)-[0-9]+")
NS_RE = re.compile(r"la-acc-[a-z0-9-]*[a-z0-9]")
IP_RE = re.compile(r"\b\d{1,3}(?:\.\d{1,3}){3}\b")
POD_SUFFIX_RE = re.compile(r"-(?=[0-9a-f]*[0-9])[0-9a-f]{8,10}-[0-9a-z]{5}\b")   # -b4667f598-ggqqm
RS_SUFFIX_RE = re.compile(r"-(?=[0-9a-f]*[0-9])[0-9a-f]{8,10}\b")                # -b4667f598
LONGHEX_RE = re.compile(r"\b[0-9a-f]{20,}\b")
UID_RE = re.compile(r"\([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\)")
POD_TAIL_RE = re.compile(r"-[0-9a-z]{5}_ns\b")                                   # pod-ggqqm_ns in a back-off message
TS_RE = re.compile(r"^\s*(?:\d{4}-\d\d-\d\dT[\d:.]+Z?|\d\d:\d\d:\d\d(?:\.\d+)?)\s*")
# Faults that a healthy-looking pod shows only in its logs. A case of these causes with no logs saved has no evidence at all:
# the label cannot be read from the text, so the row is left out (and listed) instead of teaching the model to guess.
NEEDS_LOGS = {"DB_LOCK", "DEPENDENCY_DOWN", "DNS_FAIL", "SERVICE_MISROUTE", "RBAC_DENIED"}
ROUTINE_NORMAL = {"Scheduled", "ScalingReplicaSet", "SuccessfulCreate", "Created", "Started", "Pulling", "Pulled"}


def norm(s):
    s = NODE_RE.sub("node", s)
    s = NS_RE.sub("ns", s)
    s = IP_RE.sub("<ip>", s)
    s = POD_SUFFIX_RE.sub("", s)
    s = RS_SUFFIX_RE.sub("", s)
    s = UID_RE.sub("", s)
    s = POD_TAIL_RE.sub("_ns", s)
    return LONGHEX_RE.sub("<id>", s)


def clip(s, n):
    s = " ".join(s.split())
    return s if len(s) <= n else s[: n - 1] + "…"


def collapse(lines):
    """['a','a','b'] -> ['a (x2)','b'] (only neighbours that are equal)."""
    out = []
    for l in lines:
        if out and out[-1][0] == l:
            out[-1][1] += 1
        else:
            out.append([l, 1])
    return [l if n == 1 else "%s (x%d)" % (l, n) for l, n in out]


def d_pods(text):
    lines = [l for l in text.splitlines() if l.strip()]
    if not lines:
        return "pods: none"
    if lines[0].startswith("[error"):
        return "pods: " + clip(norm(lines[0]), 120)
    rows = []
    for l in lines[1:5]:
        p = re.split(r"\s{2,}", l.strip())
        if len(p) >= 4:
            restarts = re.sub(r"\s*\(.*?\)", "", p[3])
            rows.append("%s ready %s status %s restarts %s" % (norm(p[0]), p[1], p[2], restarts))
    return "pods: " + ("; ".join(collapse(rows)) if rows else "none")


def d_events(text):
    keep = []
    for l in text.splitlines()[1:]:
        p = re.split(r"\s{2,}", l.strip(), maxsplit=4)
        if len(p) < 5:
            continue
        _, typ, reason, obj, msg = p
        if typ == "Normal" and reason in ROUTINE_NORMAL and "rror" not in msg and "ail" not in msg:
            continue
        if reason == "FailedCreatePodSandBox" and "setup network" in msg:   # cluster start-up noise, no category is about it
            continue
        msg = norm(msg.replace("(combined from similar events): ", ""))
        keep.append("%s %s %s: %s" % (typ, reason, norm(obj), clip(msg, 200)))
    seen, out = set(), []
    for k in keep:                                   # drop exact repeats but remember how many
        if k not in seen:
            seen.add(k)
            out.append(k)
    counts = {k: keep.count(k) for k in out}
    lines = [k if counts[k] == 1 else "%s (x%d)" % (k, counts[k]) for k in out][:10]
    return "events:\n" + "\n".join("  " + l for l in lines) if lines else "events: nothing but routine start-up"


def d_details(text):
    out, mode, grab_next = [], None, False
    for raw in text.splitlines():
        s = raw.strip()
        if s.startswith("Events:"):
            break
        if grab_next:
            grab_next = False
            if s:
                out.append("env from: " + clip(norm(s), 80))
            continue
        if re.match(r"^Status:\s", s) and not raw.startswith(" "):
            out.append("pod " + clip(s, 40))
            continue
        if s in ("Limits:", "Requests:"):
            mode = s[:-1].lower()
            continue
        m = re.match(r"^(cpu|memory):\s*(\S+)", s)
        if m and mode:
            out.append("%s %s=%s" % (mode, m.group(1), m.group(2)))
            continue
        if not re.match(r"^(cpu|memory|ephemeral-storage):", s) and s.endswith(":"):
            mode = None
        if s.startswith("Environment Variables from:"):
            grab_next = True
            continue
        if "<set to the key" in s or ("config map" in s and "'" in s):
            out.append("env: " + clip(norm(s), 100))
            continue
        m = re.match(r"^(Image|State|Last State|Reason|Message|Exit Code|Restart Count|Ready|Liveness|Readiness|Startup|Node-Selectors|ClaimName):\s*(.*)$", s)
        if m:
            k, v = m.group(1), clip(norm(m.group(2)), 110)
            if k in ("Node-Selectors",) and v in ("<none>", ""):
                continue
            if k == "Image":
                v = v.split("@")[0]
            out.append("%s: %s" % (k, v))
    out = [o for i, o in enumerate(out) if i == 0 or o != out[i - 1]]
    return "pod details: " + " | ".join(out) if out else "pod details: none"


def d_logs(text):
    lines = []
    for l in text.splitlines():
        if not l.strip():
            continue
        if l.startswith("[error"):
            lines.append(clip(norm(l), 200))
            continue
        lines.append(clip(norm(TS_RE.sub("", l)), 180))
    lines = collapse(lines)[-8:]
    return "logs (last distinct lines):\n" + "\n".join("  " + l for l in lines) if lines else "logs: none"


def d_service(text):
    t = " ".join(text.split())
    return "service: " + (clip(norm(t), 120) if t else "none")


def trim_lines(block, limit, keep_end=False):
    """Cut a multi-line block to limit characters by dropping whole lines (from the end, or from the start for logs)."""
    if len(block) <= limit:
        return block
    lines = block.splitlines()
    head, body = lines[0], lines[1:]
    while body and len("\n".join([head] + body)) > limit:
        body = body[1:] if keep_end else body[:-1]
    out = "\n".join([head] + body)
    return out if len(out) <= limit else clip(out, limit)


def digest(symptom, outputs, with_symptom=True):
    """outputs: list of (tool, text). Returns the digest text."""
    by = {}
    for tool, text in outputs:
        by[tool] = text
    parts = []
    if with_symptom and symptom:
        parts.append(clip("symptom: " + norm(symptom), SECTION_CHARS["symptom"]))
    if "list_pods" in by:
        parts.append(clip(d_pods(by["list_pods"]), SECTION_CHARS["pods"]))
    if "get_events" in by:
        parts.append(trim_lines(d_events(by["get_events"]), SECTION_CHARS["events"], keep_end=True))
    if "describe_pod" in by:
        parts.append(clip(d_details(by["describe_pod"]), SECTION_CHARS["details"]))
    if "get_pod_logs" in by:
        parts.append(trim_lines(d_logs(by["get_pod_logs"]), SECTION_CHARS["logs"], keep_end=True))
    if "get_service_endpoints" in by:
        parts.append(clip(d_service(by["get_service_endpoints"]), SECTION_CHARS["service"]))
    text = "\n".join(parts)
    return text if len(text) <= TOTAL_CHARS else text[: TOTAL_CHARS - 1] + "…"


def read_cases(base):
    base = Path(base)
    if (base / "evidence").is_dir():
        base = base / "evidence"
    cases = []
    for d in sorted(p for p in base.iterdir() if p.is_dir()):
        if not (d / "truth.txt").is_file():
            continue
        one = lambda n: (d / n).read_text(encoding="utf-8", errors="replace").strip() if (d / n).is_file() else ""
        outs = []
        for f in sorted(d.iterdir()):
            m = re.match(r"^\d\d-(.+)\.txt$", f.name)
            if m and f.is_file():
                outs.append((m.group(1), f.read_text(encoding="utf-8", errors="replace")))
        cases.append({"name": d.name, "truth": one("truth.txt"), "symptom": one("symptom.txt"), "set": one("set.txt"), "outputs": outs})
    return cases


def style_and_variant(name):
    m = re.match(r"^t-(.+)-(\d+)$", name)
    return (m.group(1), int(m.group(2))) if m else (name, 0)


def leak_check(text):
    """The digest must not contain the namespace (la-acc-<case name>) or a training case name (t-<style>-NN): they give the answer away."""
    bad = []
    if "la-acc" in text:
        bad.append("la-acc")
    m = re.search(r"\bt-[a-z]+(?:-[a-z]+)*-\d{2}\b", text)
    if m:
        bad.append(m.group(0))
    return bad


def exam_names():
    d = Path(__file__).resolve().parent.parent / "accuracy" / "cases"
    return {p.stem for p in d.glob("*.yaml")}


def newest_accuracy_evidence(expected):
    """The newest accuracy run whose saved tool output covers every exam case (a run of a few cases is not the exam)."""
    root = Path(os.environ.get("ACC_LOGS_DIR", str(Path.home() / "log-analyzer-accuracy-logs")))
    if not root.is_dir():
        return None
    for run in sorted((p for p in root.iterdir() if p.is_dir() and (p / "evidence").is_dir()), key=lambda p: p.name, reverse=True):
        have = {d.name for d in (run / "evidence").iterdir() if d.is_dir() and (d / "truth.txt").is_file()}
        if not expected or expected <= have:
            return run / "evidence"
    return None


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--train-evidence", default=str(Path.home() / "laya-training" / "evidence"))
    ap.add_argument("--exam-evidence", default=None, help="default: the newest accuracy run that kept tool output")
    ap.add_argument("--out", default=str(Path.home() / "laya-training" / "dataset"))
    ap.add_argument("--valid-variants", type=int, default=None, help="the highest-numbered N variants of every style go to valid.csv (default: a quarter of the variants, at least 1)")
    ap.add_argument("--no-symptom", action="store_true", help="leave the reported symptom out of the text (to see whether the model leans on its wording)")
    ap.add_argument("--no-exam-check", action="store_true", help="do not require the exam evidence to hold exactly the cases of accuracy/cases (for tests)")
    ap.add_argument("--text-col", default="text")
    ap.add_argument("--label-col", default="label")
    a = ap.parse_args(argv)

    expected = set() if a.no_exam_check else exam_names()
    exam_dir = a.exam_evidence or newest_accuracy_evidence(expected)
    if not exam_dir:
        sys.exit("no accuracy run with tool output for all %d exam cases found. Run: make accuracy  (or give --exam-evidence)" % len(expected))
    train_cases, exam_cases = read_cases(a.train_evidence), read_cases(exam_dir)
    if not train_cases:
        sys.exit("no training evidence in %s. Run: make training-evidence" % a.train_evidence)
    if expected and {c["name"] for c in exam_cases} != expected:
        sys.exit("the exam evidence in %s does not hold exactly the cases of accuracy/cases (missing: %s; extra: %s)" % (
            exam_dir, ", ".join(sorted(expected - {c["name"] for c in exam_cases})) or "none",
            ", ".join(sorted({c["name"] for c in exam_cases} - expected)) or "none"))
    overlap = {c["name"] for c in train_cases} & {c["name"] for c in exam_cases}
    if overlap:
        sys.exit("these cases are in both the training and the exam evidence: %s" % ", ".join(sorted(overlap)))

    no_evidence = lambda c: c["truth"] in NEEDS_LOGS and not any(t == "get_pod_logs" and x.strip() and not x.startswith("[error") for t, x in c["outputs"])
    skipped = [c["name"] for c in train_cases if no_evidence(c)]
    train_cases = [c for c in train_cases if not no_evidence(c)]
    exam_hard = [c["name"] for c in exam_cases if no_evidence(c)]     # the exam stays complete: it measures the product as it collects today

    maxv = {}
    for c in train_cases:
        s, v = style_and_variant(c["name"])
        maxv[s] = max(maxv.get(s, 0), v)

    nvalid = a.valid_variants if a.valid_variants is not None else max(1, max(maxv.values()) // 4)
    rows = {"train": [], "valid": [], "exam": []}
    meta = []
    problems = []
    for c in train_cases + exam_cases:
        is_exam = c in exam_cases
        s, v = style_and_variant(c["name"])
        split = "exam" if is_exam else ("valid" if v > maxv[s] - nvalid else "train")
        text = digest(c["symptom"], c["outputs"], with_symptom=not a.no_symptom)
        bad = leak_check(text)
        if bad:
            problems.append("%s: the text still contains %s" % (c["name"], ", ".join(bad)))
        rows[split].append((c["name"], text, c["truth"]))
        meta.append((split, c["name"], s, v, len(text), c["set"] if is_exam else "train"))
    if problems:
        sys.exit("a digest would give the answer away:\n  " + "\n  ".join(problems))

    out = Path(a.out)
    out.mkdir(parents=True, exist_ok=True)
    for split, rs in rows.items():
        with open(out / (split + ".csv"), "w", newline="", encoding="utf-8") as fh:
            w = csv.writer(fh)
            w.writerow([a.text_col, a.label_col])
            for _, text, label in rs:
                w.writerow([text, label])
    with open(out / "meta.csv", "w", newline="", encoding="utf-8") as fh:
        w = csv.writer(fh)
        w.writerow(["file", "case", "style", "variant", "characters", "set"])
        for split, name, s, v, n, st in meta:
            w.writerow([split + ".csv", name, s, v, n, st])
    seen, prev = set(), []
    for split, rs in rows.items():
        for name, text, label in rs:
            s, _ = style_and_variant(name)
            key = s if split != "exam" else name
            if key not in seen:
                seen.add(key)
                prev.append("## %s  (%s, truth: %s)\n\n```\n%s\n```\n" % (name, split, label, text))
    (out / "preview.md").write_text("# One digest per style, and every exam case\n\n" + "\n".join(prev), encoding="utf-8")

    print("wrote %s" % out)
    for split in ("train", "valid", "exam"):
        rs = rows[split]
        labels = {}
        for _, _, l in rs:
            labels[l] = labels.get(l, 0) + 1
        sizes = sorted(len(t) for _, t, _ in rs)
        print("  %-5s %3d rows, %2d labels, text length median %d, longest %d" % (split, len(rs), len(labels), sizes[len(sizes) // 2] if sizes else 0, sizes[-1] if sizes else 0))
    if exam_hard:
        print("  exam rows with no logs saved (the text cannot show the cause; they stay in the exam): " + ", ".join(sorted(exam_hard)))
    if skipped:
        print("  left out (the cause shows only in logs and no logs were saved): " + ", ".join(sorted(skipped)))
    cut = sum(1 for _, _, _, _, n, _ in meta if n >= TOTAL_CHARS)
    print("  rows cut at the %d-character limit: %d of %d" % (TOTAL_CHARS, cut, len(meta)))
    missing = sorted(set(l for _, _, l in rows["exam"]) - set(l for _, _, l in rows["train"] + rows["valid"]))
    if missing:
        print("  WARNING: exam labels with no training row: " + ", ".join(missing))


if __name__ == "__main__":
    main()
