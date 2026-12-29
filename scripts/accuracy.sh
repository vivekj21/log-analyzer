#!/usr/bin/env bash
# Accuracy test: runs every labelled broken app in accuracy/cases/ through the rule-based model and
# through each model service you list, compares each answer with the known cause, prints a table
# and writes accuracy/RESULTS.md.   Run it with: make accuracy
#
#   WAIT=120        seconds to let the faults show up
#   ACC_CASES="healthy oom"  run only these cases. The table is printed and NOT saved to accuracy/RESULTS.md.
#   ACC_SET=heldout run only the cases of one set: dev (used while tuning) or heldout (never tuned against).
#                   Partial runs are printed, not saved to accuracy/RESULTS.md.
#   ACC_REPEAT=3    run each case this many times per model (to see how stable the answers are)
#   ACC_VERIFY_WAIT=180  seconds to keep checking that each fault really showed up (the "# verify:" line of the case).
#                   A case whose fault does not show up is NOT scored (it is listed as "not scored"), so a broken test app never counts against a model.
#   ACC_VERIFY=0    skip that check
#   ACC_VALIDATE_ONLY=1  only start the apps and check that every fault shows up. No model is called, no key is needed. (make validate-cases)
#   ACC_CASES_DIR   where the case files are (default accuracy/cases). A run on another folder never writes accuracy/RESULTS.md.
#   K3D_CLUSTER=x   use this existing cluster instead of a throwaway one
#   ACC_TIMEOUT=4m  time allowed for one answer (a slow or rate-limited service may need more, e.g. 10m)
#   ACC_SLOW="groq" labels (from ACC_MODELS) that get a pause of ACC_PAUSE seconds after each answer,
#   ACC_PAUSE=60    so a service with a low tokens-per-minute limit can recover between cases (both are the default)
#   ACC_SAVE=0      never write accuracy/RESULTS.md, even after a full run (the table goes to <run>/partial-results.md). Use it for a run
#                   whose only purpose is to keep the tool output, for example before `make laya-probe`: it protects the committed scorecard.
#   ACC_LOGS_DIR    where each run keeps its logs (default ~/log-analyzer-accuracy-logs/<date-time>/)
#   Every run also keeps, for each case, the tool output the rule-based analysis collected (masked) in <run>/evidence/<case>/,
#   with truth.txt, symptom.txt, set.txt and rules.txt beside it. It costs nothing (the rule-based model sends nothing anywhere) and
#   it is what `make laya-probe` reads. Treat the folder as sensitive: it describes the test cluster.
#   A failed run is labelled with its reason in errors.txt and on the scorecard: rate_limit (limit or quota reached), network
#   (service not reachable), auth (key refused), timeout, service (the service answered with an error such as 500/503), other. A network failure is retried twice (after 20s, then 60s;
#   ACC_RETRY_WAITS="20 60", use "" for none) before it counts. After 3 failed runs in a row for a rate limit or a refused key (6 for any other reason), a model is not called again
#   in this run (its remaining cells show ERROR and errors.txt says "skipped ... last reason: ..."), so a used-up quota does not cost an hour.
#   Answers are kept (in ACC_CELLS_DIR, default <ACC_LOGS_DIR>/cells) per version of the Go code (internal/, cmd/, go.mod,
#   go.sum), case file, model and run number. A later run of the same code reuses them and only asks for what is missing: a partial run is not wasted, and a full run after a
#   held-out run only does the rest. A change to scripts, docs or the Makefile keeps them; any change to the Go code (which includes
#   the prompt and the tool definitions) starts fresh. Failed runs are never kept. Not used when the Go code has uncommitted changes.
#   ACC_REUSE=0     do not reuse or keep answers
#   ACC_PARALLEL=3  analyse this many cases at the same time (default 1). Good for a service without a tight limit (Gemini);
#                   do not use it with a service that has a low tokens-per-minute or per-day limit (Groq free plan).
#   The run prints a plan before it starts (how many analyses are still to ask, and how long that takes at the usual speed,
#   from earlier runs in ACC_LOGS_DIR/timings.tsv) and the real timings at the end.
#   ACC_MODELS      which model services to test, space separated, each written as
#                   label|provider|model|base_url|NAME_OF_THE_ENV_VAR_HOLDING_THE_KEY
#                   Example:
#                   ACC_MODELS="gemini|gemini|||GEMINI_API_KEY groq|openai|llama-3.3-70b-versatile|https://api.groq.com/openai/v1|GROQ_API_KEY claude|anthropic|<model name>||ANTHROPIC_API_KEY"
#                   If unset and GEMINI_API_KEY is set, only Gemini is tested. Leave model or base_url empty to use the default.
set -u
cd "$(dirname "$0")/.."
CASES_DIR="${ACC_CASES_DIR:-accuracy/cases}"; export CASES_DIR
. scripts/accuracy-report.sh
. scripts/case-lib.sh
export PATH="$HOME/.local/bin:$PATH"
VALIDATE_ONLY="${ACC_VALIDATE_ONLY:-0}"
need="kubectl k3d docker go"; [ "$VALIDATE_ONLY" = 1 ] && need="kubectl k3d docker"
for c in $need; do command -v "$c" >/dev/null || { echo "missing tool: $c"; exit 1; }; done
WAIT="${WAIT:-120}"
if [ -z "${ACC_MODELS:-}" ] && [ -n "${GEMINI_API_KEY:-}" ]; then ACC_MODELS="gemini|gemini|${GEMINI_MODEL:-}||GEMINI_API_KEY"; fi
LABELS=(); SPECS=()
for spec in ${ACC_MODELS:-}; do
  IFS='|' read -r label prov model base keyenv <<< "$spec"
  [ -n "$label" ] && [ -n "$prov" ] && [ -n "$keyenv" ] || { echo "bad ACC_MODELS entry: $spec (want label|provider|model|base_url|KEY_ENV_VAR)"; exit 1; }
  if [ -z "${!keyenv:-}" ]; then echo "skipping $label: environment variable $keyenv is not set"; continue; fi
  LABELS+=("$label"); SPECS+=("$spec")
done
CASES="${ACC_CASES:-$(ls "$CASES_DIR"/*.yaml | xargs -n1 basename | sed 's/\.yaml$//')}"
for c in $CASES; do [ -f "$CASES_DIR/$c.yaml" ] || { echo "no such case: $c (see $CASES_DIR/)"; exit 1; }; done
if [ -n "${ACC_SET:-}" ]; then
  case "$ACC_SET" in dev|heldout) ;; *) echo "ACC_SET must be dev or heldout"; exit 1;; esac
  PICK=""; for c in $CASES; do [ "$(case_meta "$c" set)" = "$ACC_SET" ] && PICK="$PICK $c"; done
  CASES="${PICK# }"; [ -n "$CASES" ] || { echo "no cases in set $ACC_SET"; exit 1; }
  ACC_CASES="$CASES"
fi
REPEAT="${ACC_REPEAT:-1}"; case "$REPEAT" in ''|*[!0-9]*|0) echo "ACC_REPEAT must be a whole number, 1 or more"; exit 1;; esac
# Logs go to a permanent folder (not /tmp, which Ubuntu empties on reboot), so a failed run can still be read days later.
LOGROOT="${ACC_LOGS_DIR:-$HOME/log-analyzer-accuracy-logs}"
mkdir -p "$LOGROOT" || exit 1
OUT=$(mktemp -d "$LOGROOT/$(date +%Y%m%d-%H%M%S).XXXXXX") || exit 1
: > "$OUT/errors.txt"; : > "$OUT/reused.txt"
# Answers are kept per version of the Go code so a partial run is not wasted. ACC_FORCE_CODE is only for the tests of this script.
CELLS="${ACC_CELLS_DIR:-$LOGROOT/cells}"; REUSE=0; CODEKEY=""
if [ "${ACC_REUSE:-1}" = 1 ] && [ "$VALIDATE_ONLY" != 1 ]; then
  if [ -n "${ACC_FORCE_CODE:-}" ]; then CODEKEY="$ACC_FORCE_CODE"; REUSE=1
  elif [ -z "$(git status --porcelain -- internal cmd go.mod go.sum 2>/dev/null)" ] \
       && CODEKEY=$(git rev-parse HEAD:internal HEAD:cmd HEAD:go.mod HEAD:go.sum 2>/dev/null | sha1sum | cut -c1-16) && [ -n "$CODEKEY" ]; then REUSE=1
  else echo "== note: the Go code has uncommitted changes (or this is not a git checkout), so earlier answers are not reused and these are not kept"; fi
  [ "$REUSE" = 1 ] && mkdir -p "$CELLS"
fi
REVISION=$(git rev-parse HEAD 2>/dev/null || echo unknown)
# Keep legacy keys readable. New keys exclude checklist-only changes.
cell_path() {
  local sum key path
  for sum in "$(sha1sum < "$CASES_DIR/$1.yaml" | cut -c1-12)" "$(sed '/^# must-mention:/d; /^# must-not-claim:/d' "$CASES_DIR/$1.yaml" | sha1sum | cut -c1-12)"; do
    key=$(printf '%s' "$CODEKEY/$sum/$2" | sha1sum | cut -c1-20)
    path="$CELLS/$key-$3"
    if [ -e "$path" ] || [ -e "$path.md" ]; then break; fi
  done
  echo "$path"
}
cached() { [ -n "$1" ] && { [ -e "$1" ] || [ -e "$1.md" ]; }; }
all_cached() {
  local c n
  [ "$REUSE" = 1 ] || return 1
  for c in $CASES; do for ((n=1;n<=REPEAT;n++)); do
    cached "$(cell_path "$c" "$1" "$n")" || return 1
  done; done
}
# The line that says why a run failed: the last line of its log, ignoring the normal "Agent shutting down" lines that follow
# every failure (earlier lines are the investigation, which may mention quotas or timeouts)
fail_line() { grep -v '^[[:space:]]*$' "$1" | grep -vi 'shutting down' | tail -1; }
failure_class() {
  local t; t=$(fail_line "$1")
  if   grep -Eiq '429|rate.?limit|quota|RESOURCE_EXHAUSTED|tokens per (day|minute)|too many requests' <<< "$t"; then echo rate_limit
  elif grep -Eiq 'dial tcp|lookup [^ ]+|no such host|connection (refused|reset)|i/o timeout|TLS handshake|network is unreachable|temporary failure in name resolution|unexpected EOF' <<< "$t"; then echo network
  elif grep -Eiq '\b(401|403)\b|unauthorized|api key|permission denied|invalid.*key' <<< "$t"; then echo auth
  elif grep -Eiq 'DEADLINE_EXCEEDED|deadline (exceeded|expired)|(error|status|code|http)[: ]*504|timed out|timeout' <<< "$t"; then echo timeout
  elif grep -Eiq '(error|status|code|http)[: ]*50[0-3]|UNAVAILABLE|INTERNAL|overloaded' <<< "$t"; then echo service
  else echo other; fi
}
if [ "$VALIDATE_ONLY" = 1 ]; then SPECS=(); LABELS=(); else
echo "== building analyzer"; go build -o "$OUT/analyzer" ./cmd/analyzer || exit 1

go build -o "$OUT/rescore" ./accuracy/rescore || exit 1

# Try each model service once, cheaply (one short log line, no cluster), before the long run: a wrong key or model name should cost seconds, not 15 minutes.
printf '%s\n' "2026-01-01T00:00:00Z ERROR connection refused: db:5432" > "$OUT/preflight-input.log"
GOOD_LABELS=(); GOOD_SPECS=()
for spec in "${SPECS[@]:-}"; do
  [ -n "$spec" ] || continue
  IFS='|' read -r label prov model base keyenv <<< "$spec"
  args=(--provider "$prov"); [ -n "$model" ] && args+=(--model "$model"); [ -n "$base" ] && args+=(--base-url "$base")
  if all_cached "$label|$prov|$model|$base"; then
    GOOD_LABELS+=("$label"); GOOD_SPECS+=("$spec"); continue
  fi
  echo "== test call to $label"
  if LLM_API_KEY="${!keyenv}" "$OUT/analyzer" "${args[@]}" --log-file "$OUT/preflight-input.log" --dry-run --git-repo "$(mktemp -d)" --timeout 90s >"$OUT/preflight-$label.log" 2>&1; then
    GOOD_LABELS+=("$label"); GOOD_SPECS+=("$spec")
  else
    echo "skipping $label: its test call failed. Last lines:"; tail -4 "$OUT/preflight-$label.log" | cut -c1-200
  fi
done
LABELS=("${GOOD_LABELS[@]:-}"); SPECS=("${GOOD_SPECS[@]:-}")
fi

PAR="${ACC_PARALLEL:-1}"; case "$PAR" in ''|*[!0-9]*|0) echo "ACC_PARALLEL must be a whole number, 1 or more"; exit 1;; esac
if [ "$PAR" -gt 1 ] && ! command -v flock >/dev/null 2>&1; then echo "ACC_PARALLEL needs the flock command (package util-linux)"; exit 1; fi

# Plan: how much is still to ask, and how long that usually takes (from the timings of earlier runs).
if [ "$VALIDATE_ONLY" != 1 ] && [ -n "${SPECS[*]:-}" ]; then
  for spec in "${SPECS[@]:-}"; do
    [ -n "$spec" ] || continue
    IFS='|' read -r label prov model base keyenv <<< "$spec"
    todo=0; kept=0
    for c in $CASES; do for ((RUN=1; RUN<=REPEAT; RUN++)); do
      if [ "$REUSE" = 1 ] && cached "$(cell_path "$c" "$label|$prov|$model|$base" "$RUN")"; then kept=$((kept+1)); else todo=$((todo+1)); fi
    done; done
    med=""; [ -s "$LOGROOT/timings.tsv" ] && med=$(awk -F'\t' -v l="$label" '$1==l {print $2}' "$LOGROOT/timings.tsv" | sort -n | awk '{a[NR]=$1} END{if(NR) print a[int((NR+1)/2)]}')
    if [ "$todo" = 0 ]; then echo "== plan: $label: nothing to ask, all $kept answers are kept"
    elif [ -n "$med" ]; then echo "== plan: $label: $todo analyses to ask ($kept kept), about $(( (todo*med/PAR + 59)/60 )) min at the usual ${med}s each$([ "$PAR" -gt 1 ] && echo ", $PAR at a time"), plus about 4 min to start the apps"
    else echo "== plan: $label: $todo analyses to ask ($kept kept); no timing history yet (this run records it), plus about 4 min to start the apps"; fi
  done
fi

ALL_CASES="$CASES"
PREV=$(kubectl config current-context 2>/dev/null || true); CREATED=0
if [ -n "${K3D_CLUSTER:-}" ]; then
  NAME="$K3D_CLUSTER"
  docker ps --format '{{.Names}}' | grep -q "^k3d-${NAME}-server-0$" || { echo "cluster $NAME is not running"; exit 1; }
else
  NAME="la-acc-$$"
  echo "== creating throwaway cluster $NAME"
  k3d cluster create "$NAME" --servers 1 --agents 0 --no-lb --timeout 240s --k3s-arg "--disable=traefik@server:0" \
    || { k3d cluster delete "$NAME" >/dev/null 2>&1; exit 1; }
  CREATED=1
fi
cleanup() {
  jobs -p | xargs -r kill 2>/dev/null
  for c in $ALL_CASES; do
    for n in "la-acc-$c" $(extra_namespaces "$c"); do kubectl delete namespace "$n" --wait=false >/dev/null 2>&1; done
  done
  [ -n "$PREV" ] && kubectl config use-context "$PREV" >/dev/null 2>&1
  [ "$CREATED" = 1 ] && { echo "== deleting $NAME"; k3d cluster delete "$NAME" >/dev/null 2>&1; }
}
trap cleanup EXIT
kubectl config use-context "k3d-$NAME" >/dev/null || exit 1
case "$(kubectl config current-context)" in k3d-*) ;; *) echo "refusing: not a k3d context"; exit 1;; esac
# k3d says "created" a moment before the node registers; "wait --all" on zero nodes fails at once, so wait for a node first
for _ in $(seq 1 60); do [ -n "$(kubectl get nodes -o name 2>/dev/null)" ] && break; sleep 2; done
kubectl wait --for=condition=Ready node --all --timeout=120s || exit 1

echo "== starting $(echo $CASES | wc -w) apps"
for c in $CASES; do
  kubectl create namespace "la-acc-$c" >/dev/null || exit 1
  kubectl apply -f "$CASES_DIR/$c.yaml" >/dev/null || exit 1
done
echo "== waiting ${WAIT}s for the faults to show up"; sleep "$WAIT"
kubectl get pods -A 2>/dev/null | grep la-acc- || true

# Check that each fault really showed up. A case whose fault is not visible is not scored: it would blame the model for a broken test app.
VALID="$CASES"; SKIPPED=""
if [ "${ACC_VERIFY:-1}" = 1 ]; then
  echo "== checking that each fault really showed up (up to ${ACC_VERIFY_WAIT:-180}s in all)"
  PENDING="$CASES"; VALID=""; END=$((SECONDS + ${ACC_VERIFY_WAIT:-180}))
  while :; do
    STILL=""
    for c in $PENDING; do
      verify_case "$c" 0; rc=$?
      if [ "$rc" = 0 ]; then VALID="$VALID $c"; else STILL="$STILL $c"; fi
    done
    PENDING="${STILL# }"
    [ -z "$PENDING" ] && break
    [ "$SECONDS" -ge "$END" ] && break
    sleep "${ACC_VERIFY_POLL:-5}"
  done
  VALID="${VALID# }"; SKIPPED="$PENDING"
  for c in $VALID; do echo "   fault visible : $c"; done
  for c in $SKIPPED; do
    echo "   NOT VISIBLE   : $c  (will not be scored)"
    echo "      verify line : $(case_meta "$c" verify)"
    NS="la-acc-$c" k get pods 2>&1 | head -8 | sed 's/^/      /'
    NS="la-acc-$c" k get events --no-headers 2>&1 | tail -6 | cut -c1-200 | sed 's/^/      /'
    for p in $(NS="la-acc-$c" k get pods -o name 2>/dev/null | head -4); do
      echo "      -- $p last exit: $(NS="la-acc-$c" k get "$p" -o jsonpath='{.status.containerStatuses[0].lastState.terminated.reason} code {.status.containerStatuses[0].lastState.terminated.exitCode}, now: {.status.containerStatuses[0].state.waiting.reason}' 2>&1)"
      NS="la-acc-$c" k logs "$p" --all-containers --tail=4 2>&1 | cut -c1-160 | sed 's/^/         log: /'
    done
  done
fi
if [ "$VALIDATE_ONLY" = 1 ]; then
  echo; echo "$(echo $VALID | wc -w) of $(echo $CASES | wc -w) cases show their fault. Not visible: ${SKIPPED:-none}"
  [ -z "$SKIPPED" ]; exit
fi
CASES="$VALID"; [ -n "$SKIPPED" ] && ACC_CASES="$CASES"
[ -n "$CASES" ] || { echo "no case showed its fault: nothing to score"; exit 1; }

# Publish complete files without replacing an existing artifact. The
# Markdown is independently reusable even if marker publication failed.
publish_cell() {
  local tmp
  tmp=$(mktemp "$CELLS/.pending.XXXXXX") || return 1
  cat > "$tmp" && ln "$tmp" "$1"
  local rc=$?
  rm -f "$tmp"
  return "$rc"
}
score_answer() {
  local cat verdict version hash
  IFS=$'\t' read -r cat verdict version hash < <("$OUT/rescore" -case "$c" -cases "$CASES_DIR" -report "$1")
  if [ -z "$cat" ] || [ "$cat" = NONE ]; then
    echo "$c $col run $RUN: ${verdict:-evaluation failed}" >> "$OUT/errors.txt"
    echo NONE; return
  fi
  printf '%s\t%s\t%s\t%s\t%s\t%s\n' "$c" "$col" "$RUN" "$version" "$hash" "$2" >> "$OUT/scoring.tsv"
  if [ "$cat" = "$TRUTH" ]; then
    printf '%s\t%s\t%s\t%s\n' "$c" "$col" "$RUN" "$verdict" >> "$OUT/explain.tsv"
  else verdict=-; fi
  if [ "$2" = fresh ] && [ -n "${CELL:-}" ]; then
    if ! publish_cell "$CELL.md" < "$1" || ! printf '%s\n' "$cat" "$verdict" "$c" "$col|$prov|$model" "$RUN" "$REVISION" "$version" "$hash" | publish_cell "$CELL"; then
      echo "$c $col run $RUN: cache publication failed" >> "$OUT/errors.txt"
    fi
  fi
  echo "$cat"
}

answer() { # $1=case $2=column name  rest = analyzer arguments; the key (if any) is in LLM_API_KEY; CELL (if set) is where the answer is kept
  local repo f tries t0 c=$1 col=$2 svc svcargs=() evargs=() attempt=0 class waits=(${ACC_RETRY_WAITS-20 60}); shift 2
  if cached "${CELL:-}"; then
    echo "$col" >> "$OUT/reused.txt"
    score_answer "$CELL.md" reused
    return
  fi
  t0=$(date +%s)
  svc=$(case_meta "$c" service); svc="${svc:-$c}"; [ "$svc" = "-" ] || svcargs=(--service "$svc")
  while :; do
    repo=$(mktemp -d)
    evargs=(); if [ -n "${EVD:-}" ]; then rm -rf "$EVD"; evargs=(--save-tool-output "$EVD"); fi
    if "$OUT/analyzer" "$@" --namespace "la-acc-$c" ${svcargs[@]+"${svcargs[@]}"} ${evargs[@]+"${evargs[@]}"} --symptom "$SYMPTOM" \
         --since 30m --git-repo "$repo" --timeout "${ACC_TIMEOUT:-4m}" >"$OUT/$c-$col-$RUN.log" 2>&1; then break; fi
    class=$(failure_class "$OUT/$c-$col-$RUN.log")
    if [ "$class" = network ] && [ "$attempt" -lt "${#waits[@]}" ]; then sleep "${waits[$attempt]}"; attempt=$((attempt+1)); continue; fi
    tries=""; [ "$attempt" -gt 0 ] && tries=" (after $attempt retries)"
    printf '%s\n' "$c $col run $RUN: [$class]$tries $(fail_line "$OUT/$c-$col-$RUN.log" | cut -c1-400)" >> "$OUT/errors.txt"
    echo "$class" > "$OUT/$c-$col-$RUN.class"; echo ERROR; return
  done
  f=$(find "$repo" -name '*.md' | head -1)
  [ -n "$f" ] || { echo other > "$OUT/$c-$col-$RUN.class"; echo NONE; return; }
  score_answer "$f" fresh
  [ "$col" = rules ] || printf '%s\t%s\n' "$col" "$(( $(date +%s) - t0 ))" >> "$OUT/times.tsv"
}

R="$OUT/results.tsv"; E="$OUT/explain.tsv"; : > "$R"; : > "$E"; : > "$OUT/times.tsv"
rm -rf "$OUT/rows" "$OUT/fails"; mkdir -p "$OUT/rows" "$OUT/fails"   # a fresh start: counts and rows never carry over from another run
N=$(echo $CASES | awk '{print NF}')

# Consecutive failures per model, kept in files so cases that run at the same time share one count.
locked() { local l=$1; shift; if command -v flock >/dev/null 2>&1; then ( flock 9; "$@" ) 9>"$OUT/fails/$l.lock"; else "$@"; fi; }
_note() { local n=0; [ -s "$OUT/fails/$1.n" ] && n=$(cat "$OUT/fails/$1.n")
  if [ "$2" = ok ]; then echo 0 > "$OUT/fails/$1.n"; else echo $((n+1)) > "$OUT/fails/$1.n"; echo "$3" > "$OUT/fails/$1.class"; fi; }
note_result() { locked "$1" _note "$1" "$2" "${3:-other}"; }
fail_count() { [ -s "$OUT/fails/$1.n" ] && cat "$OUT/fails/$1.n" || echo 0; }
# A refused key or a used-up quota will not get better during the run: stop after 3. Anything else (a slow or overloaded service,
# a network blip) often passes in a few minutes, so a model is given 6 failures in a row before it is skipped.
trip_at() { case "$(fail_class "$1")" in rate_limit|auth) echo 3;; *) echo 6;; esac; }
fail_class() { [ -s "$OUT/fails/$1.class" ] && cat "$OUT/fails/$1.class" || echo other; }

run_case() { # $1 = case, $2 = row file name (keeps the table in case order when cases run at the same time)
  local thr c=$1 TRUTH SYMPTOM SIM RUN HL H A i spec label prov model base keyenv args CELL kept ROW; local -a ML
  TRUTH=$(case_meta "$c" expect)
  SYMPTOM=$(case_meta "$c" symptom)
  SIM=""; grep -q '^# simulated:' "$CASES_DIR/$c.yaml" && SIM=" (simulated)"
  echo "== case $c (truth $TRUTH), $REPEAT run(s) per model"
  HL=""; ML=(); for _ in "${LABELS[@]:-}"; do ML+=(""); done
  for ((RUN=1; RUN<=REPEAT; RUN++)); do
    H=$(EVD="$OUT/evidence/$c" CELL="" answer "$c" rules --llm heuristic)
    HL="${HL:+$HL,}$H"
    i=0
    for spec in "${SPECS[@]:-}"; do
      [ -n "$spec" ] || continue
      IFS='|' read -r label prov model base keyenv <<< "$spec"
      args=(--provider "$prov"); [ -n "$model" ] && args+=(--model "$model"); [ -n "$base" ] && args+=(--base-url "$base")
      CELL=""; [ "$REUSE" = 1 ] && CELL="$(cell_path "$c" "$label|$prov|$model|$base" "$RUN")"
      thr=$(trip_at "$label")
      if ! cached "$CELL" && [ "$(fail_count "$label")" -ge "$thr" ]; then
        A=ERROR; echo "$c $label run $RUN: skipped ($thr failures in a row; last reason: $(fail_class "$label"))" >> "$OUT/errors.txt"
      else
        kept=0; cached "$CELL" && kept=1
        A=$(CELL="$CELL" LLM_API_KEY="${!keyenv}" answer "$c" "$label" "${args[@]}")
        case "$A" in
          ERROR|NONE) note_result "$label" fail "$(cat "$OUT/$c-$label-$RUN.class" 2>/dev/null)";;
          *) note_result "$label" ok;;
        esac
        [ "$kept" = 1 ] || case " ${ACC_SLOW-groq} " in *" $label "*) sleep "${ACC_PAUSE:-60}";; esac
      fi
      ML[$i]="${ML[$i]:+${ML[$i]},}$A"
      i=$((i+1))
    done
  done
  mkdir -p "$OUT/evidence/$c"   # the labels the Laya probe needs, beside the saved tool output
  printf '%s\n' "$TRUTH" > "$OUT/evidence/$c/truth.txt"; printf '%s\n' "$SYMPTOM" > "$OUT/evidence/$c/symptom.txt"
  printf '%s\n' "$(case_meta "$c" set)" > "$OUT/evidence/$c/set.txt"; printf '%s\n' "${HL##*,}" > "$OUT/evidence/$c/rules.txt"
  ROW="$c$SIM"$'\t'"$TRUTH"$'\t'"$HL"
  i=0; for spec in "${SPECS[@]:-}"; do [ -n "$spec" ] || continue; ROW="$ROW"$'\t'"${ML[$i]}"; i=$((i+1)); done
  printf '%s\n' "$ROW" > "$OUT/rows/$2"
  echo "   done: $c"
}

idx=0
for c in $CASES; do
  idx=$((idx+1))
  if [ "$PAR" = 1 ]; then run_case "$c" "$(printf '%04d' "$idx")"
  else
    while [ "$(jobs -rp | wc -l)" -ge "$PAR" ]; do wait -n; done
    run_case "$c" "$(printf '%04d' "$idx")" &
  fi
done
wait
cat "$OUT"/rows/* > "$R"

TOTAL=$((N*REPEAT))
# a run on another folder of cases (the training cases) never overwrites the published scorecard
if [ -n "${ACC_CASES:-}" ] || [ "${ACC_SAVE:-1}" = 0 ] || [ "$CASES_DIR" != accuracy/cases ]; then DEST="$OUT/partial-results.md"; else DEST=accuracy/RESULTS.md; fi
ERRFILE="$OUT/errors.txt"
REUSED_NOTE=""
if [ -s "$OUT/reused.txt" ]; then
  REUSED_NOTE="Answers reused from earlier runs of the same code (not asked again): $(sort "$OUT/reused.txt" | uniq -c | awk '{printf "%s%s %s", (NR>1?", ":""), $2, $1}')."
fi
write_report > "$DEST"
echo; cat "$DEST"
echo
if [ -s "$OUT/errors.txt" ]; then echo "== why runs failed (last log line of each):"; cut -c1-300 "$OUT/errors.txt"; echo; fi
[ "$REUSE" = 1 ] && echo "answers kept in $CELLS: a later run of the same code reuses them and only asks for what is missing"
if [ -s "$OUT/times.tsv" ]; then
  echo "== timing (seconds per analysis, retries and waits included):"
  for spec in "${SPECS[@]:-}"; do
    [ -n "$spec" ] || continue; label="${spec%%|*}"
    awk -F'\t' -v l="$label" '$1==l {print $2}' "$OUT/times.tsv" | sort -n | awk -v l="$label" '{a[NR]=$1; t+=$1} END{ if (NR) printf "   %s: %d analyses, median %ds, longest %ds, %d min in all\n", l, NR, a[int((NR+1)/2)], a[NR], (t+59)/60 }'
  done
  cat "$OUT/times.tsv" >> "$LOGROOT/timings.tsv"
fi
echo "== the whole run took $(( (SECONDS + 59) / 60 )) min"
echo "logs saved in $OUT; table written to $DEST"
echo "tool output of every case kept in $OUT/evidence (next, for a free second opinion test: make laya-probe)"
if [ -z "${ACC_CASES:-}" ] && [ "${ACC_SAVE:-1}" != 0 ] && [ "$CASES_DIR" = accuracy/cases ]; then echo "full run: to publish this scorecard, run: make commit-results   (it refuses a scorecard with failed cells)"; fi
