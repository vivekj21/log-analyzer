#!/bin/bash
# check-no-secrets: fail when a tracked file looks like it holds a real API key or private key, or when a file NAME
# looks like "SOMETHING_KEY=value" (what a mistyped shell redirect creates). It never prints the match itself:
# CI logs may be public, so it prints only the file, the line number and the kind of secret.
set -u
cd "$(dirname "$0")/.."
# files that hold fake keys on purpose (the masking tests)
SKIP='^(internal/redact/|internal/llm/provider_test\.go$|scripts/check-no-secrets\.sh$)'
FILES=$(git ls-files | grep -vE "$SKIP")
BAD=0
while IFS= read -r f; do
  case "$f" in
    *KEY=*|*TOKEN=*|*SECRET=*|*PASSWORD=*|*gsk_*) echo "check-no-secrets: FAIL (a file NAME looks like a leaked secret, shown without its value: ${f%%=*}=...)"; BAD=1;;
  esac
done <<< "$FILES"
scan() { # kind, regex
  local out
  out=$(printf '%s\n' "$FILES" | tr '\n' '\0' | xargs -0 grep -InE -e "$2" -- 2>/dev/null | grep -v EXAMPLE | cut -d: -f1,2)
  if [ -n "$out" ]; then echo "check-no-secrets: FAIL ($1 in: $(echo "$out" | head -5 | tr '\n' ' '))"; BAD=1; fi
}
scan "Groq key"        'gsk_[A-Za-z0-9]{30,}'
scan "OpenAI-style key" '(^|[^A-Za-z0-9_-])sk-[A-Za-z0-9_-]{32,}'
scan "Google API key"  'AIza[0-9A-Za-z_-]{35}'
scan "GitHub token"    'gh[pousr]_[A-Za-z0-9]{36,}'
scan "AWS key id"      'AKIA[0-9A-Z]{16}'
scan "Slack token"     'xox[abprs]-[A-Za-z0-9-]{10,}'
scan "private key"     '-----BEGIN [A-Z ]*PRIVATE KEY-----'
[ "$BAD" = 0 ] || { echo "check-no-secrets: a secret in git stays in its history: revoke it first, then delete the file"; exit 1; }
echo "check-no-secrets: OK (no key-shaped text and no secret-shaped file name in any tracked file)"
