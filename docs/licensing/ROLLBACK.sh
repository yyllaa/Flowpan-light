#!/usr/bin/env bash
set -euo pipefail
TARGET="${1:?usage: ROLLBACK.sh TARGET BASELINE}"
BASELINE="${2:?usage: ROLLBACK.sh TARGET BASELINE}"
if [[ ! -f "$BASELINE" ]]; then
  echo "baseline not found: $BASELINE" >&2
  exit 2
fi
cp -- "$BASELINE" "$TARGET"
printf 'restored=%s\n' "$TARGET"
