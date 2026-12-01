#!/usr/bin/env bash
# Spec 029 T001 on the L480. Profiles: l480 (all 8 threads) and t470sim
# (pinned to cores 0-1 with their hyperthreads: 2c/4t, like an i5-6300U).
# Each llama process runs in a user scope capped at MEMMAX so the node's
# serendipd and workloads keep their memory.
set -u
BIN=${BIN:-~/t029/llama/llama-b12845}
M=${M:-~/t029/models}
OUT=${OUT:-~/t029/results}
SCEN=${SCEN:-~/t029/scenario.py}
MEMMAX=${MEMMAX:-5500M}
mkdir -p "$OUT"
export LD_LIBRARY_PATH=$BIN
MODELS=${MODELS:-"granite-4.0-micro-q4km qwen3.5-4b-q4km gemma-4-e4b-q4km"}
PROFILES=${PROFILES:-"t470sim l480"}

# wrap: in a container (CONTAINER=1) its own limits apply.
wrap() { if [ "${CONTAINER:-0}" = 1 ]; then shift 2; "$@"; else local p=$1; shift 2; systemd-run --user --scope -q -p MemoryMax=$MEMMAX taskset -c "$(cpus $p)" "$@"; fi; }
cpus() { [ "$1" = t470sim ] && echo 0,1,4,5 || echo 0-7; }
threads() { [ "$1" = t470sim ] && echo 4 || echo 8; }

log() { echo "$(date +%H:%M:%S) $*" | tee -a "$OUT/run.log"; }

for prof in $PROFILES; do
  for model in $MODELS; do
    tag="$prof-$model"
    log "== $tag: free before"; free -m >> "$OUT/run.log"
    log "llama-bench $tag"
    wrap $prof -- "$BIN/llama-bench" -m "$M/$model.gguf" -t "$(threads $prof)" \
      -p 512,4096 -n 128 -r 2 -o json > "$OUT/bench-$tag.json" 2> "$OUT/bench-$tag.err" \
      || log "llama-bench $tag failed: $(tail -2 "$OUT/bench-$tag.err")"

    log "llama-server $tag"
    wrap $prof -- "$BIN/llama-server" -m "$M/$model.gguf" -t "$(threads $prof)" \
      -c 16384 -np 1 --jinja --port 18080 --host 127.0.0.1 --sleep-idle-seconds 60 \
      > "$OUT/server-$tag.log" 2>&1 &
    sleep 2
    pid=$(pgrep -f "llama-server -m $M/$model.gguf" | head -1)
    for i in $(seq 1 180); do
      curl -fs http://127.0.0.1:18080/health >/dev/null 2>&1 && break
      sleep 2
    done
    log "server $tag pid=$pid ready after ~$((i*2))s, rss=$(grep VmRSS /proc/$pid/status 2>/dev/null)"
    timeout 5400 python3 "$SCEN" --pid "$pid" --out "$OUT/scenario-$tag.json" >> "$OUT/run.log" 2>&1 \
      || log "scenario $tag ended non-zero ($?)"
    log "after run rss=$(grep VmRSS /proc/$pid/status 2>/dev/null)"
    sleep 75
    log "after 75 s idle rss=$(grep VmRSS /proc/$pid/status 2>/dev/null)"
    kill "$pid" 2>/dev/null; sleep 3
  done
done
log "ALL DONE"
