#!/bin/sh
# Spec 035 T021: what migration 0024 costs a write.
#   t021-writes.sh BEFORE_BUILD BEFORE_DB AFTER_BUILD AFTER_DB [ROUNDS]
# Alternates 150 writes of each (before, after, after, before), since the
# disk's speed drifts, and pools the times.
set -eu
t=$(mktemp -d)
for _ in $(seq "${5:-12}"); do
  "$1" write -raw -n 150 -db "$2" >> "$t/before"
  "$3" write -raw -n 150 -db "$4" >> "$t/after"
  "$3" write -raw -n 150 -db "$4" >> "$t/after"
  "$1" write -raw -n 150 -db "$2" >> "$t/before"
done
for f in before after; do
  sort -n "$t/$f" | awk -v f=$f '{ v[NR] = $1; s += $1 } END { printf "%-6s n=%d mean=%.2f p50=%.2f p95=%.2f p99=%.2f ms\n", f, NR, s/NR, v[int(NR*.5)], v[int(NR*.95)], v[int(NR*.99)] }'
done
rm -r "$t"
