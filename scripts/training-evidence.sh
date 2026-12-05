#!/usr/bin/env bash
# Runs the training cases (training/cases; or the cases of CASES_DIR) on a throwaway k3d cluster and keeps, for every case whose fault really showed up,
# the tool output the analyzer collected plus the known cause (truth.txt). This is the raw material for the Laya training file.
# It is the rule-based run: no model is called, no key is needed, nothing is paid for.
#
# The cases are run in batches, because a laptop cannot start more than a few dozen apps at once. You can stop it at any time
# (Ctrl-C) and run it again: cases already collected from the case as it is now are skipped (a changed case is collected again), so it only does what is missing.
#   BATCH=15        cases per batch
#   TRAIN_DIR=~/laya-training   where everything is kept (evidence/ = the result, runs/ = the logs of every batch)
#   CASES_DIR=training/exam2 EVIDENCE_NAME=exam2-evidence   the same for the second exam (make exam2-evidence)
set -u
cd "$(dirname "$0")/.."
TRAIN_DIR="${TRAIN_DIR:-$HOME/laya-training}"; BATCH="${BATCH:-15}"; SCRIPT="${ACC_SCRIPT:-./scripts/accuracy.sh}"
CASES="${CASES_DIR:-training/cases}"          # training/exam2 for the second exam (make exam2-evidence)
DEST="$TRAIN_DIR/${EVIDENCE_NAME:-evidence}"; mkdir -p "$DEST" "$TRAIN_DIR/runs" || exit 1
case "$BATCH" in ''|*[!0-9]*|0) echo "BATCH must be a whole number, 1 or more"; exit 1;; esac

ALL=$(ls "$CASES"/*.yaml | xargs -n1 basename | sed 's/\.yaml$//')
# evidence is valid only if it was collected from the case as it is now: same symptom line, and (when recorded) the same case file
valid() {
  local c=$1 d="$DEST/$1" sym
  [ -s "$d/truth.txt" ] || return 1
  sym=$(sed -n 's/^# symptom: *//p' "$CASES/$c.yaml" | head -1)
  [ "$(tr -d '\n' < "$d/symptom.txt" 2>/dev/null)" = "$sym" ] || return 1
  [ ! -f "$d/case.sha" ] || [ "$(cat "$d/case.sha")" = "$(sha1sum "$CASES/$c.yaml" | cut -d' ' -f1)" ]
}
TODO=""; for c in $ALL; do valid "$c" || TODO="$TODO $c"; done
TODO="${TODO# }"
echo "== $(echo $ALL | wc -w) training cases, $(( $(echo $ALL | wc -w) - $(echo $TODO | wc -w) )) already collected, $(echo $TODO | wc -w) to do"

n=0
while [ -n "$TODO" ]; do
  set -- $TODO; B=""; k=0
  while [ $# -gt 0 ] && [ "$k" -lt "$BATCH" ]; do B="$B $1"; shift; k=$((k+1)); done
  TODO="$*"; B="${B# }"; n=$((n+1))
  echo "== batch $n: $k cases"
  LOG="$TRAIN_DIR/runs/batch-$(date +%Y%m%d-%H%M%S)-$n.txt"
  # env -u GEMINI_API_KEY and an empty ACC_MODELS: accuracy.sh must not call any model service here
  env -u GEMINI_API_KEY ACC_MODELS= ACC_CASES_DIR="$CASES" ACC_CASES="$B" ACC_SAVE=0 ACC_LOGS_DIR="$TRAIN_DIR/runs" \
    "$SCRIPT" > "$LOG" 2>&1
  rc=$?
  RUN=$(ls -dt "$TRAIN_DIR"/runs/*/ 2>/dev/null | head -1)
  got=0
  for c in $B; do
    if [ -n "$RUN" ] && [ -s "$RUN/evidence/$c/truth.txt" ]; then rm -rf "$DEST/$c"; cp -r "$RUN/evidence/$c" "$DEST/$c" && sha1sum "$CASES/$c.yaml" | cut -d' ' -f1 > "$DEST/$c/case.sha" && got=$((got+1)); fi
  done
  echo "   kept $got of $k (accuracy.sh exit code $rc; its log: $LOG)"
done

MISSING=""; for c in $ALL; do valid "$c" || MISSING="$MISSING $c"; done
echo "== collected $(( $(echo $ALL | wc -w) - $(echo $MISSING | wc -w) )) of $(echo $ALL | wc -w) cases in $DEST"
if [ -n "$MISSING" ]; then
  echo "== not collected (the fault did not show up, or the batch failed):${MISSING}"
  echo "   run again to retry them; read the batch logs in $TRAIN_DIR/runs/ if the same cases keep failing"
  exit 1
fi
