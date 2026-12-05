#!/usr/bin/env bash
# Checks scripts/build_laya_dataset.py on small made-up evidence (no cluster, no network). Run by `make ci`.
# It must: remove everything that gives the answer away without being evidence (namespace, node, pod hash, IP),
# keep what points at the cause, keep the text short, leave out a training row whose cause needs logs that were not saved,
# keep every exam row (and exam 2), turn no-evidence rows into CANNOT_DETERMINE rows, and split valid from train by variant number; and the Kaggle notebook must be sound.
set -u
cd "$(dirname "$0")/.."
FAILED=0; fail() { echo "CHECK FAILED: $*"; FAILED=1; }
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
mk() { # dir case truth symptom   (then the files are written by the caller)
  mkdir -p "$1/$2"; printf '%s\n' "$3" > "$1/$2/truth.txt"; printf '%s\n' "$4" > "$1/$2/symptom.txt"; }
POD='NAME                         READY   STATUS      RESTARTS      AGE    IP          NODE                          NOMINATED NODE   READINESS GATES
cart-b4667f598-ggqqm         0/1     OOMKilled   4 (67s ago)   2m4s   10.42.0.8   k3d-la-acc-3488692-server-0   <none>           <none>'
EV='LAST SEEN   TYPE      REASON              OBJECT                      MESSAGE
2m4s        Normal    Scheduled           pod/cart-b4667f598-ggqqm    Successfully assigned la-acc-t-oom-01/cart-b4667f598-ggqqm to k3d-la-acc-3488692-server-0
2m4s        Warning   FailedCreatePodSandBox   pod/cart-b4667f598-ggqqm   Failed to create pod sandbox: rpc error: failed to setup network for sandbox
1m          Warning   BackOff             pod/cart-b4667f598-ggqqm    Back-off restarting failed container app in pod cart-ggqqm_la-acc-t-oom-01(7ad95fad-032f-44aa-a5e4-5200f8f57650)'
for v in 1 2 3 4; do
  c=t-oom-0$v; mk "$T/train" $c OOM_KILLED "the pod keeps restarting"
  printf '%s\n' "$POD" > "$T/train/$c/01-list_pods.txt"; printf '%s\n' "$EV" > "$T/train/$c/02-get_events.txt"
done
# a lock case with no logs saved: must be left out of training
mk "$T/train" t-dblock-01 DB_LOCK "requests fail"; printf '%s\n' "$POD" > "$T/train/t-dblock-01/01-list_pods.txt"
# one with logs: must stay, and its repeated log lines must be collapsed
mk "$T/train" t-dblock-02 DB_LOCK "requests fail"; printf '%s\n' "$POD" > "$T/train/t-dblock-02/01-list_pods.txt"
for i in 1 2 3 4 5; do echo "10:00:0$i ERROR: Lock wait timeout exceeded (table orders)"; done > "$T/train/t-dblock-02/02-get_pod_logs.txt"
# a crash explained by one line near the top, followed by many harmless lines: the explaining line must survive
mk "$T/train" t-crash-noisy-01 CRASHLOOP_BAD_CONFIG "the pod keeps crashing"; printf '%s\n' "$POD" > "$T/train/t-crash-noisy-01/01-list_pods.txt"
{ echo "10:00:00 INFO booting cart"; echo "10:00:00 FATAL: required setting API_TOKEN is missing"; for i in $(seq 1 60); do echo "10:00:01 INFO releasing resource $i"; done; } > "$T/train/t-crash-noisy-01/02-get_pod_logs.txt"
# exam 2: a fresh case, kept whole with its true label
mk "$T/exam2" e2-oom-tail OOM_KILLED "the loader restarts"; printf '%s\n' "$POD" > "$T/exam2/e2-oom-tail/01-list_pods.txt"
# exam: the namespace holds the case name; one needs logs and has none (stays in the exam)
mk "$T/exam" oom OOM_KILLED "pod restarts"; printf '%s\n' "$POD" > "$T/exam/oom/01-list_pods.txt"; sed 's/t-oom-01/oom/g' <<< "$EV" > "$T/exam/oom/02-get_events.txt"
mk "$T/exam" dblock DB_LOCK "requests fail"; printf '%s\n' "$POD" > "$T/exam/dblock/01-list_pods.txt"

out=$(python3 scripts/build_laya_dataset.py --train-evidence "$T/train" --exam-evidence "$T/exam" --exam2-evidence "$T/exam2" --no-exam-check --out "$T/out" 2>&1) || { echo "$out"; fail "the builder failed"; }
for f in train valid exam meta; do [ -s "$T/out/$f.csv" ] || fail "$f.csv was not written"; done
cat "$T/out/train.csv" "$T/out/valid.csv" "$T/out/exam.csv" "$T/out/exam2.csv" > "$T/all.txt"
for bad in "la-acc" "3488692" "10.42.0.8" "b4667f598" "7ad95fad" "t-oom-0"; do grep -q -- "$bad" "$T/all.txt" && fail "the text still contains '$bad'"; done
grep -q "OOMKilled" "$T/out/train.csv" || fail "the pod status OOMKilled was lost"
grep -q "FailedCreatePodSandBox" "$T/all.txt" && fail "start-up noise (sandbox network) was kept"
grep -q "Scheduled" "$T/all.txt" && fail "a routine event was kept"
grep -q "(x5)" "$T/all.txt" || fail "repeated log lines were not collapsed"
grep -q "t-dblock-01,.*,relabelled," "$T/out/meta.csv" || fail "a lock case with no logs saved was not relabelled CANNOT_DETERMINE"
grep -q "t-dblock-02-nologs,.*,no-logs-copy," "$T/out/meta.csv" || fail "the copy without logs was not made"
grep -q "FATAL: required setting API_TOKEN" "$T/all.txt" || fail "the line that explains a crash was lost under harmless lines"
[ -s "$T/out/exam2.csv" ] && grep -q "^exam2.csv,e2-oom-tail," "$T/out/meta.csv" || fail "exam 2 was not written"
python3 - "$T/out" <<'PY' || fail "the copy without logs is wrong"
import csv, sys
meta = list(csv.DictReader(open(sys.argv[1] + "/meta.csv")))
rows = {m["case"]: m for m in meta}
labels = {}
for f in ("train", "valid"):
    for m, r in zip([m for m in meta if m["file"] == f + ".csv"], csv.DictReader(open("%s/%s.csv" % (sys.argv[1], f)))):
        labels[m["case"]] = (r["label"], r["text"])
lab, text = labels["t-dblock-02-nologs"]
assert lab == "CANNOT_DETERMINE" and "Lock wait" not in text, (lab, text)
lab, text = labels["t-dblock-02"]
assert lab == "DB_LOCK" and "Lock wait" in text
PY
grep -q "^exam.csv,dblock," "$T/out/meta.csv" || fail "an exam row was dropped (the exam must stay complete)"
# 4 variants of one style: the newest one goes to valid, the others to train
[ "$(grep -c '^valid.csv,t-oom-' "$T/out/meta.csv")" = 1 ] && grep -q '^valid.csv,t-oom-04,' "$T/out/meta.csv" || fail "valid is not the highest-numbered variant"
# a case that is in both sets is refused
cp -r "$T/exam/oom" "$T/train/oom"
python3 scripts/build_laya_dataset.py --train-evidence "$T/train" --exam-evidence "$T/exam" --exam2-evidence "$T/exam2" --no-exam-check --out "$T/out2" > /dev/null 2>&1 && fail "a case in both train and exam was accepted"
rm -rf "$T/train/oom"
python3 scripts/build_laya_dataset.py --train-evidence "$T/train" --exam-evidence "$T/exam" --exam2-evidence "$T/exam2" --out "$T/out3" > /dev/null 2>&1 && fail "a partial exam (not every accuracy case) was accepted"
# nothing longer than the limit
awk -F, 'NR>1 && length($0) > 2400 {bad=1} END {exit bad}' "$T/out/train.csv" || fail "a row is longer than the limit"
# the Kaggle notebook: valid JSON, every code cell compiles, the exam can be read only once, the bars function is right
python3 - <<'PY' || fail "training/laya_train_kaggle.ipynb is broken"
import ast, csv, json, math, os
nb = json.load(open("training/laya_train_kaggle.ipynb"))
code = ["".join(c["source"]) for c in nb["cells"] if c["cell_type"] == "code"]
for c in code:
    ast.parse(c)
text = "\n".join(code)
assert "exam2_done.flag" in text and "SystemExit" in text, "the clean exam can be read more than once"
assert "checkpoint_latest" in text, "the zip would hold the duplicate resume folder"
ns = {"best": 0, "W": "/tmp", "json": json, "os": os, "csv": csv, "math": math}
exec(next(c for c in code if "def calibrate" in c).split("vrows =")[0], ns)
exec(next(c for c in code if "def bars" in c), ns)
rows = [{"set": "heldout", "truth": "A", "pred": "A", "conf": 0.9}] * 10 + [{"set": "dev", "truth": "A", "pred": "B", "conf": 0.5}] * 10
b = ns["bars"](rows)
assert b["held_right"] == 10 and b["sure_n"] == 10 and b["bar1_held_out_accuracy_70"] and b["bar2_sure_right_90"] and b["bar3_sure_on_half"], b
bad = [{"set": "heldout", "truth": "A", "pred": "B", "conf": 0.95}] * 10
assert not ns["bars"](bad)["bar1_held_out_accuracy_70"] and not ns["bars"](bad)["bar2_sure_right_90"]
ab = ns["bars"]([{"set": "heldout", "truth": "A", "pred": "CANNOT_DETERMINE", "conf": 0.9}])
assert ab["abstained"] == 1 and ab["wrong_and_sure"] == 0 and ab["all_right"] == 0, ab
# an over-confident model: the fitted temperature must make the confidence honest
over = [{"truth": "A", "probs": {"A": 0.97, "B": 0.03}}] * 8 + [{"truth": "B", "probs": {"A": 0.97, "B": 0.03}}] * 2
T = ns["fit_temperature"](over)
assert T > 1.5 and ns["ece"](over, T) < ns["ece"](over) / 5, (T, ns["ece"](over), ns["ece"](over, T))
PY
[ "$FAILED" = 0 ] && echo "check-laya-dataset: OK (answer-giving names removed, evidence kept, noise and repeats cut, no-evidence rows relabelled, exam kept whole, valid split by variant; the Kaggle notebook compiles and reads the exam once)" || exit 1
