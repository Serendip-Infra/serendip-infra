#!/bin/sh
# Writes a line every 0.1 s, also for 6 s after it's told to stop, and "end"
# as its very last write.
[ -f /data/bulk ] || { head -c 700000000 /dev/urandom > /data/bulk.part && mv /data/bulk.part /data/bulk; }
echo "start $(hostname)" >> /data/counter
left=-1
trap 'left=60' TERM
n=0
while [ $left -ne 0 ]; do
  n=$((n+1)); echo $n >> /data/counter
  [ $left -gt 0 ] && left=$((left-1))
  sleep 0.1
done
echo end >> /data/counter
