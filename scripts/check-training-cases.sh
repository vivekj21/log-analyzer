#!/usr/bin/env bash
# Static checks of the training cases (no cluster, no network). Run by `make ci`.
#  - training/cases is exactly what scripts/gen_training_cases.py writes (nobody edited a file by hand)
#  - no training case has the name of an accuracy case: the accuracy cases are the final exam and are never trained on
#  - training/exam2 (the second, fresh exam) shares no name with the accuracy or training cases and passes the same checks
#  - the training cases pass the same checks as the accuracy cases (header, "# verify:" line, namespaces, every category covered)
set -u
cd "$(dirname "$0")/.."
FAILED=0
fail() { echo "CHECK FAILED: $*"; FAILED=1; }
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT

python3 scripts/gen_training_cases.py --out "$T/gen" > /dev/null || fail "the generator failed"
diff -r "$T/gen" training/cases > "$T/diff.txt" 2>&1 || fail "training/cases is not what the generator writes. Run: make gen-training-cases ($(head -3 "$T/diff.txt" | tr '\n' ' '))"

for f in training/cases/*.yaml; do
  c=$(basename "$f" .yaml)
  [ -f "accuracy/cases/$c.yaml" ] && fail "$c is also an accuracy case: the exam must never be trained on"
done

if python3 -c 'import yaml' 2>/dev/null; then
  python3 - <<'PY' || fail "a training case is not valid YAML"
import glob, sys, yaml
bad = 0
for f in sorted(glob.glob("training/cases/*.yaml")):
    try:
        list(yaml.safe_load_all(open(f)))
    except Exception as e:
        print(f, e); bad = 1
sys.exit(bad)
PY
fi

ACC_CASES_DIR=training/cases ./scripts/check-cases.sh || FAILED=1

# Exam 2 (training/exam2): fresh held-out cases written by hand. Never trained on, never changed after a result is seen.
for f in training/exam2/*.yaml; do
  c=$(basename "$f" .yaml)
  [ -f "accuracy/cases/$c.yaml" ] && fail "$c is also an accuracy case"
  [ -f "training/cases/$c.yaml" ] && fail "$c is also a training case: exam 2 must never be trained on"
done
ACC_CASES_DIR=training/exam2 ACC_CASES_SET=exam2 ./scripts/check-cases.sh || FAILED=1
# Exam 3 (training/exam3) and the calibration slice (training/calib): fresh cases, never trained on, never changed after a result is seen.
for pair in exam3:exam3 calib:calib; do
  dir=${pair%%:*}; set_=${pair##*:}
  for f in training/$dir/*.yaml; do
    c=$(basename "$f" .yaml)
    for other in accuracy/cases training/cases training/exam2 training/exam3 training/calib; do
      [ "$other" = "training/$dir" ] && continue
      [ -f "$other/$c.yaml" ] && fail "$c is also in $other: the exams and the calibration slice must not share a case"
    done
  done
  ACC_PARTIAL=1 ACC_CASES_DIR=training/$dir ACC_CASES_SET=$set_ ./scripts/check-cases.sh || FAILED=1
done
[ "$FAILED" = 0 ] && echo "check-training-cases: OK (generator output matches, no case shares a name with the exam)" || exit 1
