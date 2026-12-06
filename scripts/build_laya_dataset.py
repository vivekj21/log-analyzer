#!/usr/bin/env python3
"""Builds the Laya training files from the tool output that `make training-evidence` (and `make accuracy`) kept.
Plain Python 3, standard library only. Nothing is sent anywhere. See training/README.md.

    python3 scripts/build_laya_dataset.py                       (the usual way: make laya-dataset)
    python3 scripts/build_laya_dataset.py --train-evidence ~/laya-training/evidence \
        --exam-evidence ~/log-analyzer-accuracy-logs/<run>/evidence --out ~/laya-training/dataset

It writes, in --out:
  train.csv   text,label   the training rows
  valid.csv   text,label   rows held back to calibrate and to check the training (the highest-numbered variants of every style)
  exam.csv    text,label   the 33 accuracy cases (the first exam: already read once, so no longer a clean held-out test)
  exam2.csv   text,label   the 17 fresh hand-made cases of training/exam2 (the clean exam). NEVER train on exam.csv or exam2.csv
  exam3.csv   text,label   the fresh hand-made cases of training/exam3 (written before the retraining; written only when its evidence exists)
  calib.csv   text,label   the harder calibration slice, training/calib (not easy on purpose; fits the confidence; never trained on)
  meta.csv    one line per row: file, case, style, variant, kind, characters, set (dev or heldout for the exam rows)
  preview.md  the digest of one case of every style, for a human to read

WHY A DIGEST. Laya's English model reads about 512 tokens (roughly 2,000 characters). The raw tool output of a case is
usually longer (median 3,400 characters) and is mostly boilerplate. The digest keeps what points at a cause (pod state and
restarts, warning events, exit codes, limits, probes, the config objects a pod names, the last distinct log lines) and drops the rest.
It is the same text at training time and at test time. It also removes what would give the answer away without being evidence:
  - the namespace name (la-acc-<case name>: "la-acc-oom" says "oom"), the node name, pod hashes, IP addresses, ages, times.

ABSTAINING. A fault that a healthy-looking pod shows only in its logs cannot be read from evidence that has no logs. For those
causes (NEEDS_LOGS) the builder adds, for every training case, a copy with the logs removed and the label CANNOT_DETERMINE, and a
case whose logs were never saved is relabelled CANNOT_DETERMINE. The exams are never relabelled: they keep the true cause.
"""
import argparse
import collections
import csv
import os
import re
import sys
from pathlib import Path

TOTAL_CHARS = 1800            # about 500 tokens: what the English model reads
SECTION_CHARS = {"symptom": 130, "pods": 230, "events": 640, "details": 420, "logs": 520, "service": 110, "target": 140}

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


ERR_RE = re.compile(r"fatal|error|panic|exception|refused|denied|forbidden|unauthori[sz]ed|time[d ]?-?out|failed|cannot|can't|no such host|bad address|lock|oom|killed|invalid|missing|not found|warn", re.I)


def d_logs(text):
    """The error-like lines (the first ones and the last ones, repeats counted over the whole log), then the last lines.
    A crash is often explained by one line near the top and followed by harmless shutdown lines: the last lines alone miss it."""
    seq = []
    for l in text.splitlines():
        if not l.strip():
            continue
        seq.append(clip(norm(l), 200) if l.startswith("[error") else clip(norm(TS_RE.sub("", l)), 180))
    if not seq:
        return "logs: none"
    first, count, order = {}, collections.Counter(), []
    for i, l in enumerate(seq):
        count[l] += 1
        if l not in first:
            first[l] = i
            order.append(l)
    errs = [l for l in order if ERR_RE.search(l)]
    errs = errs if len(errs) <= 5 else errs[:3] + errs[-2:]
    tail = []
    for l in reversed(seq):
        if l not in tail:
            tail.append(l)
        if len(tail) == 3:
            break
    picked = errs + [l for l in reversed(tail) if l not in errs]
    picked.sort(key=lambda l: first[l])
    lines = [l if count[l] == 1 else "%s (x%d)" % (l, count[l]) for l in picked]
    # most important first, so that cutting the end of the block loses the least: error lines, then the last lines
    imp = [l for l in lines if l.split(" (x")[0] in errs] + [l for l in lines if l.split(" (x")[0] not in errs]
    return "logs (error-like lines, then the last lines):\n" + "\n".join("  " + l for l in imp)


def d_service(text):
    t = " ".join(text.split())
    return "service: " + (clip(norm(t), 120) if t else "none")


ENDPOINT_RE = re.compile(r"\b\d{1,3}(?:\.\d{1,3}){3}(?::\d+)?\b")
POD_ROW_RE = re.compile(r"^\s*\S+\s+(\d+)/(\d+)\s+(\S+)\s+\d+", re.M)
POD_NAME_RE = re.compile(r"^\s*(\S+)\s+\d+/\d+\s+\S+\s+\d+", re.M)


def split_target(outputs):
    """(main outputs, the lookup of the Service the pod called). The lookup is the get_service_endpoints and list_pods
    that come AFTER the pod description and the pod logs (the collector asks for them only once it has read the logs);
    the caller's own Service and the pod list come before. Cases collected before the lookup existed have none."""
    first = {}
    for i, (t, _) in enumerate(outputs):
        first.setdefault(t, i)
    cut = max([first[t] for t in ("describe_pod", "get_pod_logs") if t in first], default=-1)
    main, target = [], {}
    for i, (t, x) in enumerate(outputs):
        if i > cut >= 0 and t in ("get_service_endpoints", "list_pods"):
            target.setdefault(t, x)
        else:
            main.append((t, x))
    return main, target


def namespace_pods(outputs):
    """The text of the pod list of the WHOLE namespace, if the evidence has one. With --service the collector lists the
    namespace first and then the pods of the Service's selector, so the first of two lists is the namespace; with no
    caller Service the one list is the namespace. Evidence from before that change (one list, made with a selector) has none."""
    lists = [x for t, x in outputs if t == "list_pods"]
    if len(lists) >= 2:
        return lists[0]
    if len(lists) == 1 and not any(t == "get_service_endpoints" for t, _ in outputs):
        return lists[0]
    return None


def d_target(svc_text, pods_text=None, ns_pods_text=None):
    """The Service that the failing pod tried to reach (the collector looks it up when the logs name a host):
    'target translator: service found, endpoints none, 0 pods match, 1 pod named translator-* in the namespace'.
    pods_text is the pod list made with that Service's selector. ns_pods_text is the list of every pod of the namespace:
    it tells a selector that matches nothing (pods named like the target exist) from a workload that is not there at all.
    The selector text itself is left out: it would only show how a made-up case spells its typo."""
    t = svc_text.strip()
    m = re.search(r'services? "([^"]+)" not found', t)
    if m or t.startswith("[error"):
        name, out = (m.group(1) if m else None), "target %s: service not found" % (norm(m.group(1)) if m else "?")
    else:
        nm = re.search(r"^Name:\s+(\S+)", t, re.M)
        name, out = (nm.group(1) if nm else None), "target %s: service found" % (norm(nm.group(1)) if nm else "?")
        sel = re.search(r"^Selector:\s+(\S+)", t, re.M)
        if not sel or sel.group(1) == "<none>":
            out += ", no selector"
        ep = re.search(r"^Endpoints:\s*(.*)$", t, re.M)
        if ep is not None:
            n = len(ENDPOINT_RE.findall(ep.group(1)))
            out += ", endpoints " + (str(n) if n else "none")
        if pods_text is not None:
            rows = POD_ROW_RE.findall(pods_text)
            ready = sum(1 for a, b, st in rows if a == b and st == "Running")
            out += ", %d pods match" % len(rows) + (", %d ready" % ready if rows else "")
    if ns_pods_text is not None and name:
        n = sum(1 for r in POD_NAME_RE.findall(ns_pods_text) if r.startswith(name + "-"))
        out += ", %d pod%s named %s-* in the namespace" % (n, "" if n == 1 else "s", norm(name))
    return out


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
    outputs, target = split_target(outputs)
    ns_pods = namespace_pods(outputs)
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
        parts.append(trim_lines(d_logs(by["get_pod_logs"]), SECTION_CHARS["logs"]))
    if "get_service_endpoints" in by:
        parts.append(clip(d_service(by["get_service_endpoints"]), SECTION_CHARS["service"]))
    if "get_service_endpoints" in target:
        parts.append(clip(d_target(target["get_service_endpoints"], target.get("list_pods"), ns_pods), SECTION_CHARS["target"]))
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


def folder_names(folder):
    d = Path(__file__).resolve().parent.parent / "training" / folder
    return {p.stem for p in d.glob("*.yaml")}


def exam2_names():
    return folder_names("exam2")


# Held-out splits that are written only when their evidence exists: (split, case folder, default evidence folder, make target)
OPTIONAL = (("exam2", "exam2", "exam2-evidence", "exam2-evidence"),
            ("exam3", "exam3", "exam3-evidence", "exam3-evidence"),
            ("calib", "calib", "calib-evidence", "calib-evidence"))


def strip_logs(outputs):
    """The same case as a collector would have seen it with no logs. The collector looks up the Service a pod called only
    because the logs name it, so the lookup goes with the logs."""
    main, _ = split_target(outputs)
    return [(t, x) for t, x in main if t != "get_pod_logs"]


CANNOT = "CANNOT_DETERMINE"


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--train-evidence", default=str(Path.home() / "laya-training" / "evidence"))
    ap.add_argument("--exam-evidence", default=None, help="default: the newest accuracy run that kept tool output")
    ap.add_argument("--exam2-evidence", default=str(Path.home() / "laya-training" / "exam2-evidence"), help="evidence of training/exam2 (make exam2-evidence)")
    ap.add_argument("--exam3-evidence", default=str(Path.home() / "laya-training" / "exam3-evidence"), help="evidence of training/exam3 (make exam3-evidence)")
    ap.add_argument("--calib-evidence", default=str(Path.home() / "laya-training" / "calib-evidence"), help="evidence of training/calib, the harder calibration slice (make calib-evidence)")
    ap.add_argument("--out", default=str(Path.home() / "laya-training" / "dataset"))
    ap.add_argument("--valid-variants", type=int, default=None, help="the highest-numbered N variants of every style go to valid.csv (default: a quarter of the variants, at least 1)")
    ap.add_argument("--no-symptom", action="store_true", help="leave the reported symptom out of the text (to see whether the model leans on its wording)")
    ap.add_argument("--no-exam-check", action="store_true", help="do not require the exam evidence to hold exactly the cases of accuracy/cases and training/exam2 (for tests)")
    ap.add_argument("--text-col", default="text")
    ap.add_argument("--label-col", default="label")
    a = ap.parse_args(argv)

    expected = set() if a.no_exam_check else exam_names()
    exam_dir = a.exam_evidence or newest_accuracy_evidence(expected)
    if not exam_dir:
        sys.exit("no accuracy run with tool output for all %d exam cases found. Run: make accuracy  (or give --exam-evidence)" % len(expected))
    train_cases, exam_cases = read_cases(a.train_evidence), read_cases(exam_dir)
    exam2_cases = read_cases(a.exam2_evidence) if Path(a.exam2_evidence).is_dir() else []
    if not train_cases:
        sys.exit("no training evidence in %s. Run: make training-evidence" % a.train_evidence)
    if expected and {c["name"] for c in exam_cases} != expected:
        sys.exit("the exam evidence in %s does not hold exactly the cases of accuracy/cases (missing: %s; extra: %s)" % (
            exam_dir, ", ".join(sorted(expected - {c["name"] for c in exam_cases})) or "none",
            ", ".join(sorted({c["name"] for c in exam_cases} - expected)) or "none"))
    expected2 = set() if a.no_exam_check else exam2_names()
    if exam2_cases and expected2 and {c["name"] for c in exam2_cases} != expected2:
        sys.exit("the exam 2 evidence in %s does not hold exactly the cases of training/exam2 (missing: %s). Run: make exam2-evidence" % (
            a.exam2_evidence, ", ".join(sorted(expected2 - {c["name"] for c in exam2_cases})) or "none"))
    exam3_cases = read_cases(a.exam3_evidence) if Path(a.exam3_evidence).is_dir() else []
    calib_cases = read_cases(a.calib_evidence) if Path(a.calib_evidence).is_dir() else []
    for cases_, folder_, dir_, make_ in ((exam3_cases, "exam3", a.exam3_evidence, "exam3-evidence"), (calib_cases, "calib", a.calib_evidence, "calib-evidence")):
        want = set() if a.no_exam_check else folder_names(folder_)
        if cases_ and want and {c["name"] for c in cases_} != want:
            sys.exit("the evidence in %s does not hold exactly the cases of training/%s (missing: %s). Run: make %s" % (
                dir_, folder_, ", ".join(sorted(want - {c["name"] for c in cases_})) or "none", make_))
    groups = [train_cases, exam_cases, exam2_cases, exam3_cases, calib_cases]
    names = [{c["name"] for c in grp} for grp in groups]
    overlap = set()
    for i in range(len(names)):
        for j in range(i + 1, len(names)):
            overlap |= names[i] & names[j]
    if overlap:
        sys.exit("these cases are in more than one of training, exam, exam 2, exam 3 and the calibration slice: %s" % ", ".join(sorted(overlap)))

    no_evidence = lambda c: c["truth"] in NEEDS_LOGS and not any(t == "get_pod_logs" and x.strip() and not x.startswith("[error") for t, x in c["outputs"])
    maxv = {}
    for c in train_cases:
        st, v = style_and_variant(c["name"])
        maxv[st] = max(maxv.get(st, 0), v)
    nvalid = a.valid_variants if a.valid_variants is not None else max(1, max(maxv.values()) // 4)

    items = []   # (split, case name, style, variant, kind, label, outputs, symptom, set)

    def add(split, c, kind, label, outputs, name=None, set_="train"):
        st, v = style_and_variant(c["name"])
        items.append((split, name or c["name"], st, v, kind, label, outputs, c["symptom"], set_))

    for c in train_cases:
        st, v = style_and_variant(c["name"])
        split = "valid" if v > maxv[st] - nvalid else "train"
        if c["truth"] in NEEDS_LOGS:
            if no_evidence(c):
                # no logs were saved, so the text cannot show the cause: teach "cannot tell" instead of a guess
                add(split, c, "relabelled", CANNOT, c["outputs"])
            else:
                add(split, c, "real", c["truth"], c["outputs"])
                # the same case without its logs: the answer is "cannot tell"
                add(split, c, "no-logs-copy", CANNOT, strip_logs(c["outputs"]), name=c["name"] + "-nologs")
        else:
            add(split, c, "real", c["truth"], c["outputs"])
    for c in exam_cases:
        add("exam", c, "real", c["truth"], c["outputs"], set_=c["set"])
    for c in exam2_cases:
        add("exam2", c, "real", c["truth"], c["outputs"], set_="heldout")
    for c in exam3_cases:
        add("exam3", c, "real", c["truth"], c["outputs"], set_="heldout")
    for c in calib_cases:
        add("calib", c, "real", c["truth"], c["outputs"], set_="heldout")
    exam_hard = [c["name"] for c in exam_cases + exam2_cases + exam3_cases + calib_cases if no_evidence(c)]     # the exams stay complete: they measure the product as it collects today

    SPLITS = ("train", "valid", "exam", "exam2", "exam3", "calib")
    OPT = {s: (d, m) for s, _, d, m in OPTIONAL}
    rows = {k: [] for k in SPLITS}
    meta, problems = [], []
    for split, name, st, v, kind, label, outputs, symptom, set_ in items:
        text = digest(symptom, outputs, with_symptom=not a.no_symptom)
        bad = leak_check(text)
        if bad:
            problems.append("%s: the text still contains %s" % (name, ", ".join(bad)))
        rows[split].append((name, text, label))
        meta.append((split, name, st, v, kind, len(text), set_))
    if problems:
        sys.exit("a digest would give the answer away:\n  " + "\n  ".join(problems))

    out = Path(a.out)
    out.mkdir(parents=True, exist_ok=True)
    for split, rs in rows.items():
        if split in OPT and not rs:
            continue
        with open(out / (split + ".csv"), "w", newline="", encoding="utf-8") as fh:
            w = csv.writer(fh)
            w.writerow([a.text_col, a.label_col])
            for _, text, label in rs:
                w.writerow([text, label])
    with open(out / "meta.csv", "w", newline="", encoding="utf-8") as fh:
        w = csv.writer(fh)
        w.writerow(["file", "case", "style", "variant", "kind", "characters", "set"])
        for split, name, st, v, kind, n, set_ in meta:
            w.writerow([split + ".csv", name, st, v, kind, n, set_])
    seen, prev = set(), []
    for split in SPLITS:
        for name, text, label in rows[split]:
            st, _ = style_and_variant(name)
            key = st if split in ("train", "valid") else name
            if key not in seen:
                seen.add(key)
                prev.append("## %s  (%s, truth: %s)\n\n```\n%s\n```\n" % (name, split, label, text))
    (out / "preview.md").write_text("# One digest per style, and every exam case\n\n" + "\n".join(prev), encoding="utf-8")

    print("wrote %s" % out)
    for split in SPLITS:
        rs = rows[split]
        if split in OPT and not rs:
            print("  %s not written: no evidence yet (run: make %s)" % (split, OPT[split][1]))
            continue
        labels = collections.Counter(l for _, _, l in rs)
        sizes = sorted(len(t) for _, t, _ in rs)
        print("  %-5s %3d rows, %2d labels, text length median %d, longest %d" % (split, len(rs), len(labels), sizes[len(sizes) // 2] if sizes else 0, sizes[-1] if sizes else 0))
    kinds = collections.Counter(m[4] for m in meta if m[0] in ("train", "valid"))
    print("  training rows by kind: " + ", ".join("%s %d" % kv for kv in sorted(kinds.items())))
    share = sum(1 for _, _, l in rows["train"] if l == CANNOT)
    print("  %s is %d of %d train rows" % (CANNOT, share, len(rows["train"])))
    if exam_hard:
        print("  exam rows with no logs saved (the text cannot show the cause; they stay in the exam): " + ", ".join(sorted(exam_hard)))
    cut = sum(1 for m in meta if m[5] >= TOTAL_CHARS)
    print("  rows cut at the %d-character limit: %d of %d" % (TOTAL_CHARS, cut, len(meta)))
    have = set(l for _, _, l in rows["train"] + rows["valid"])
    missing = sorted(set(l for _, _, l in rows["exam"] + rows["exam2"] + rows["exam3"] + rows["calib"]) - have)
    if missing:
        print("  WARNING: exam labels with no training row: " + ", ".join(missing))


if __name__ == "__main__":
    main()
