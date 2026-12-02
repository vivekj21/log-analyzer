#!/usr/bin/env bash
# Checks scripts/laya-probe.py against a fake Laya server (no Laya, no model, no network, no key), and checks that
# scripts/laya-categories.json still matches the Go code:
#  (1) the 16 categories and their descriptions are the ones in internal/llm (model.go and the prompt in gemini.go);
#  (2) what the probe sends: the model, the question, all 16 options, the case text, the key, and the wide settings only when asked;
#  (3) the numbers in the report, worked out by hand for a small made-up run;
#  (4) the way of asking is chosen on the dev cases only, never on the held-out ones;
#  (5) problems are said plainly: Laya not running, a wrong key, a text that is too long, no tool output, a held-out-only run.
set -eu
cd "$(dirname "$0")/.."
T=$(mktemp -d); SRV=""
cleanup() { [ -n "$SRV" ] && kill "$SRV" 2>/dev/null || true; rm -rf "$T"; }
trap cleanup EXIT
fail() { echo "check-laya-probe: FAIL ($*)"; exit 1; }
need() { command -v "$1" >/dev/null || fail "missing tool: $1"; }
need python3

# (1) the categories file and the Go code say the same
python3 - <<'PY' || fail "scripts/laya-categories.json and the Go code disagree"
import json, re, sys
d = json.load(open("scripts/laya-categories.json"))
cats = d["categories"]
go = re.findall(r'Category[A-Za-z]+ += "([A-Z_]+)"', open("internal/llm/model.go").read())
if sorted(cats) != sorted(go) or len(go) != 16:
    sys.exit("categories differ: file %s, Go %s" % (sorted(cats), sorted(go)))
prompt = open("internal/llm/gemini.go").read().split("## Categories", 1)[1].split("## Honest Answers", 1)[0]
for label, text in re.findall(r"^- ([A-Z_]+): (.+)$", prompt, re.M):
    if cats.get(label) != text.strip():
        sys.exit("description of %s differs from the prompt in internal/llm/gemini.go" % label)
if not d["instructions"].strip():
    sys.exit("no instructions")
PY

# a small made-up run: evidence/<case>/ with the same files make accuracy keeps
mkcase() { # run name set truth rules symptom-with-marker [text]
  local d="$1/evidence/$2"; mkdir -p "$d"
  printf '%s\n' "$3" > "$d/set.txt"; printf '%s\n' "$4" > "$d/truth.txt"; printf '%s\n' "$5" > "$d/rules.txt"; printf '%s\n' "$6" > "$d/symptom.txt"
  printf '%s\n' "${7:-NAME READY STATUS: pods are fine}" > "$d/01-list_pods.txt"; printf 'Warning event text for %s\n' "$2" > "$d/02-get_events.txt"
}
mkrun() { # dir ; scenario A (default way wins on dev) unless WIDE_WINS=1
  local r="$1" d3="default=DB_LOCK@0.85;wide=NO_FAULT@0.4"
  [ "${WIDE_WINS:-0}" = 1 ] && d3="default=NO_FAULT@0.4;wide=DB_LOCK@0.85"
  mkcase "$r" d1 dev OOM_KILLED OOM_KILLED "oom [laya:default=OOM_KILLED@0.95;wide=OOM_KILLED@0.95]"
  mkcase "$r" d2 dev DNS_FAIL NO_FAULT "dns [laya:default=DNS_FAIL@0.9;wide=DNS_FAIL@0.9]"
  mkcase "$r" d3 dev DB_LOCK DB_LOCK "lock [laya:$d3]"
  mkcase "$r" h1 heldout RBAC_DENIED RBAC_DENIED "rbac [laya:default=RBAC_DENIED@0.9;wide=RBAC_DENIED@0.9]"
  mkcase "$r" h2 heldout QUOTA_EXCEEDED CRASHLOOP_BAD_CONFIG "quota [laya:default=DNS_FAIL@0.3;wide=QUOTA_EXCEEDED@0.9]"
}
mkrun "$T/runA"

# start the fake Laya (a wrong or missing key is refused)
export FAKE_LAYA_KEY=secret-key-1
python3 scripts/fake_laya_server.py --port-file "$T/port" --log "$T/req.jsonl" & SRV=$!
for _ in $(seq 1 50); do [ -s "$T/port" ] && break; sleep 0.1; done
[ -s "$T/port" ] || fail "the fake Laya did not start"
URL="http://127.0.0.1:$(cat "$T/port")"; printf 'secret-key-1' > "$T/key"; printf 'wrong' > "$T/badkey"
probe() { python3 scripts/laya-probe.py --url "$URL" --key-file "$T/key" "$@"; }

# (5) problems first: nothing running, wrong key
if python3 scripts/laya-probe.py --run "$T/runA" --url http://127.0.0.1:1 > "$T/o1.txt" 2>&1; then fail "a Laya that is not running must fail"; fi
grep -q "not reachable" "$T/o1.txt" && grep -q "docs/LAYA.md" "$T/o1.txt" || { cat "$T/o1.txt"; fail "no plain message when Laya is not running"; }
if python3 scripts/laya-probe.py --run "$T/runA" --url "$URL" --key-file "$T/badkey" > "$T/o2.txt" 2>&1; then fail "a wrong key must fail"; fi
grep -q "refused the key" "$T/o2.txt" || { cat "$T/o2.txt"; fail "no plain message for a wrong key"; }
[ ! -e "$T/runA/laya-probe.md" ] || fail "a failed probe left a result file"

# (2)(3)(4) the main run, scenario A
: > "$T/req.jsonl"
probe --run "$T/runA" > "$T/a.txt" 2>&1 || { cat "$T/a.txt"; fail "the probe failed on a good run"; }
R="$T/runA/laya-probe.md"; [ -s "$R" ] && [ -s "$T/runA/laya-probe.json" ] || fail "result files not written"
python3 -c "import json;d=json.load(open('$T/runA/laya-probe.json'));assert d['chosen_config']=='default' and d['bar_met'] is False and d['model']=='english', d" || fail "laya-probe.json is wrong"
has() { grep -qF -- "$1" "$R" || { echo "--- report ---"; cat "$R"; fail "report lacks: $1"; }; }
has "**default**"
has "fingerprint"
has "revision fakerev123"
has "| d2 | dev | DNS_FAIL | NO_FAULT | DNS_FAIL | 90% | right |"
has "| h2 | heldout | QUOTA_EXCEEDED | CRASHLOOP_BAD_CONFIG | DNS_FAIL | 30% | WRONG |"
has "- all cases: Laya 4/5 = 80%, rule-based 3/5 = 60%, always guessing the most common cause 1/5 = 20%"
has "- dev cases (used to choose the way of asking): Laya 3/3 = 100%, rule-based 2/3 = 67%, always guessing the most common cause 1/3 = 33%"
has "- held-out cases (never used to choose anything): Laya 1/2 = 50%, rule-based 1/2 = 50%, always guessing the most common cause 1/2 = 50%"
has "both right 3, only Laya right 1, only rule-based right 0, both wrong 1"
has "same answer in 3/5 = 60%; that answer was right in 3/3 = 100%"
has "When Laya was sure (80% or more): right in 4/4 = 100%"
has "When Laya was fairly sure (50% to 80%): right in n/a"
has "When Laya was unsure (under 50%): right in 0/1 = 0%"
has "Sample size: 2 held-out cases, so one case moves a held-out percentage by about 50 points"
has "the way of asking that was not chosen (wide): 4/5 = 80% on all cases"
has "1. held-out accuracy at least 70%: 1/2 = 50%, NOT met"
has "NOT ENOUGH DATA"
has "3. confident on at least 50% of the cases: 4/5 = 80%, met"
has "**Bar met: NO.**"
# (2) what was sent
python3 - "$T/req.jsonl" <<'PY' || fail "what the probe sends is wrong"
import json, sys
cats = json.load(open("scripts/laya-categories.json"))
reqs = [json.loads(l) for l in open(sys.argv[1])]
assert len(reqs) == 1 + 2 * 5, "1 test question + 5 cases x 2 ways of asking, got %d" % len(reqs)
for r in reqs:
    assert r["auth"] == "Bearer secret-key-1", r["auth"]
    b = r["body"]
    assert b["model"] == "english"
    q = b["questions"]["cause"]
    assert q["type"] == "choice" and q["instructions"] == cats["instructions"] and q["criteria"] == cats["categories"] and len(q["criteria"]) == 16
real = [r["body"] for r in reqs[1:]]
wide = [b for b in real if "head_max_len" in b]; dflt = [b for b in real if "head_max_len" not in b]
assert len(wide) == 5 and len(dflt) == 5
assert all(b["max_len"] == 4096 and b["head_max_len"] == 768 for b in wide)
assert all("max_len" not in b for b in dflt), "the default way must leave Laya's own limits alone"
s = [b["state"] for b in dflt if b["state"].startswith("Reported symptom: oom")][0]
assert "### list_pods\nNAME READY STATUS: pods are fine" in s and "### get_events\nWarning event text for d1" in s, s
assert s.index("### list_pods") < s.index("### get_events")
PY

# (4) the way of asking is chosen on dev cases only: here the wide way is better on dev, so it is chosen, even
# though on held-out the default is not worse
mkrun_wide() { WIDE_WINS=1 mkrun "$1"; }; mkrun_wide "$T/runB"
probe --run "$T/runB" > "$T/b.txt" 2>&1 || { cat "$T/b.txt"; fail "probe failed on run B"; }
grep -qF "**wide**" "$T/runB/laya-probe.md" || { cat "$T/runB/laya-probe.md"; fail "the wide way should win on dev in run B"; }
grep -qF "Chosen automatically on the dev cases only" "$T/runB/laya-probe.md" || fail "the report must say how the way was chosen"
grep -qF -- "- held-out cases (never used to choose anything): Laya 2/2 = 100%" "$T/runB/laya-probe.md" || { cat "$T/runB/laya-probe.md"; fail "held-out numbers must be those of the chosen way (wide: 2/2)"; }
# a tie on dev goes to the default way (Laya's own limits): both ways answer every dev case alike here
mkcase "$T/runT" t1 dev OOM_KILLED OOM_KILLED "tie [laya:default=OOM_KILLED@0.9;wide=OOM_KILLED@0.9]"
mkcase "$T/runT" t2 heldout DNS_FAIL DNS_FAIL "tie2 [laya:default=NO_FAULT@0.9;wide=DNS_FAIL@0.9]"
probe --run "$T/runT" > "$T/t.txt" 2>&1 || { cat "$T/t.txt"; fail "probe failed on the tie run"; }
grep -qF "**default**" "$T/runT/laya-probe.md" || { cat "$T/runT/laya-probe.md"; fail "a tie on dev must go to the default way, even if wide is better on held-out"; }
# a held-out-only run cannot choose automatically: it must say so, and work when the way is named
if probe --run "$T/runA" --set heldout --out "$T/o" > "$T/c.txt" 2>&1; then fail "auto choice without dev cases must fail"; fi
grep -q -- "--config default or --config wide" "$T/c.txt" || { cat "$T/c.txt"; fail "no plain message for a held-out-only run"; }
probe --run "$T/runA" --set heldout --config default --out "$T/o2" > "$T/c2.txt" 2>&1 || { cat "$T/c2.txt"; fail "a named way must work on held-out only"; }
grep -qF "Chosen by you with --config" "$T/o2/laya-probe.md" || fail "the report must say the way was chosen by the user"
[ -s "$T/o2/laya-probe.md" ] && [ ! -e "$T/runA/laya-probe.md.bak" ] || fail "--out was not used"

# (5) truncated, too long, no tool output, no truth, unknown cause
mkrun "$T/runC"
mkcase "$T/runC" t1 dev OOM_KILLED OOM_KILLED "cut [laya:default=OOM_KILLED@0.9;wide=OOM_KILLED@0.9;truncated]"
python3 - "$T/runC" <<'PY'
import sys
open(sys.argv[1] + "/evidence/h2/03-get_pod_logs.txt", "w").write("x" * 60000)
PY
mkdir -p "$T/runC/evidence/empty1"; echo dev > "$T/runC/evidence/empty1/set.txt"; echo NO_FAULT > "$T/runC/evidence/empty1/truth.txt"
mkdir -p "$T/runC/evidence/notacase"; echo hi > "$T/runC/evidence/notacase/readme.txt"
: > "$T/req.jsonl"
probe --run "$T/runC" > "$T/d.txt" 2>&1 || { cat "$T/d.txt"; fail "probe failed on run C"; }
RC="$T/runC/laya-probe.md"
grep -qF "| t1 | dev | OOM_KILLED | OOM_KILLED | OOM_KILLED | 90% | right, read only part of the text |" "$RC" || { cat "$RC"; fail "a truncated answer is not marked"; }
grep -qF "1 cases were longer than Laya's reading window" "$RC" || fail "no count of cut cases"
grep -qF "| h2 |  |  |  | not scored |  | text longer than Laya's request limit (50000 characters) |" "$RC" || { cat "$RC"; fail "a too long text must be listed as not scored"; }
grep -qF "| empty1 |  |  |  | not scored |  | no tool output was saved for this case |" "$RC" || fail "a case without tool output must be listed as not scored"
grep -qF "Folders without a truth.txt were skipped: notacase" "$RC" || fail "a folder without truth.txt must be mentioned"
python3 - "$T/req.jsonl" <<'PY' || fail "a text over the limit was sent to Laya, or a case without output was"
import json, sys
states = [json.loads(l)["body"]["state"] for l in open(sys.argv[1])]
assert not any(len(s) > 50000 for s in states), "an oversized text was sent"
assert not any(s.startswith("Reported symptom: (none given)") for s in states[1:]), "a case without output was sent"
PY
# an unknown cause in a case is refused before anything is asked
mkdir -p "$T/runD/evidence/x"; echo dev > "$T/runD/evidence/x/set.txt"; echo MADE_UP_CAUSE > "$T/runD/evidence/x/truth.txt"; echo hi > "$T/runD/evidence/x/01-list_pods.txt"
if probe --run "$T/runD" > "$T/e.txt" 2>&1; then fail "an unknown cause must be refused"; fi
grep -q "MADE_UP_CAUSE" "$T/e.txt" || fail "the unknown cause is not named"
# without --run, the newest run that kept tool output is used (a newer folder without tool output is passed over)
mkdir -p "$T/logs"; cp -r "$T/runA" "$T/logs/20260101-000000"; cp -r "$T/runB" "$T/logs/20260301-000000"; mkdir -p "$T/logs/20260901-000000" "$T/logs/cells"
rm -f "$T/logs/20260101-000000/laya-probe."* "$T/logs/20260301-000000/laya-probe."*
ACC_LOGS_DIR="$T/logs" probe > "$T/g.txt" 2>&1 || { cat "$T/g.txt"; fail "the probe without --run failed"; }
grep -q "Using the newest accuracy run: $T/logs/20260301-000000" "$T/g.txt" || { cat "$T/g.txt"; fail "the newest run that has tool output was not used"; }
[ -s "$T/logs/20260301-000000/laya-probe.md" ] && [ ! -e "$T/logs/20260101-000000/laya-probe.md" ] || fail "the result went to the wrong run"
mkdir -p "$T/emptylogs"
if ACC_LOGS_DIR="$T/emptylogs" probe > "$T/h.txt" 2>&1; then fail "no run at all must fail"; fi
grep -q "make accuracy" "$T/h.txt" || fail "no plain message when there is no run"
# no cases at all / no folder
if probe --run "$T/nothing" > "$T/f.txt" 2>&1; then fail "a missing folder must fail"; fi
grep -q "make accuracy" "$T/f.txt" || fail "a missing folder must say what to run"

echo "check-laya-probe: OK (categories match the Go code, request shape, hand-checked numbers, way of asking chosen on dev only, plain messages for every problem)"
