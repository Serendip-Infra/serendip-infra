#!/bin/sh
# One node's idle cost over a window (spec 032 T002): mean used memory
# (MemTotal - MemAvailable) and busy CPU, as JSON. Usage: sample.sh SECONDS
set -eu
secs=${1:-600}
cpu() { awk '/^cpu /{print $2+$3+$4+$7+$8+$9, $2+$3+$4+$5+$6+$7+$8+$9}' /proc/stat; }
set -- $(cpu); b0=$1 t0=$2
end=$(($(date +%s) + secs)) sum=0 n=0
while [ "$(date +%s)" -lt "$end" ]; do
  u=$(awk '/^MemTotal/{t=$2}/^MemAvailable/{a=$2}END{print t-a}' /proc/meminfo)
  sum=$((sum + u)) n=$((n + 1))
  sleep 10
done
set -- $(cpu)
awk -v h="$(hostname)" -v b=$(($1 - b0)) -v t=$(($2 - t0)) -v m=$((sum / n)) -v c="$(nproc)" -v s="$secs" \
  'BEGIN{printf "{\"node\":\"%s\",\"seconds\":%d,\"used_mib\":%.0f,\"threads\":%d,\"busy_cores\":%.4f,\"busy_pct_of_4_threads\":%.2f}\n",h,s,m/1024,c,c*b/t,100*c*b/t/4}'
