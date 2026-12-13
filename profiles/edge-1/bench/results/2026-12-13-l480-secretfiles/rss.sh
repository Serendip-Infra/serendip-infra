#!/bin/sh
# rss.sh LABEL SAMPLES INTERVAL: serendipd RSS (KiB) and the node pod count, one line per sample.
export KUBECONFIG=~/.kube/config
L=$1; N=${2:-20}; I=${3:-30}; O=~/t036/rss-$L.txt
echo "# $L: serendipd $(readlink -f /proc/$(pgrep -x serendipd)/exe) sha256=$(sha256sum ~/.serendip/bin/serendipd | cut -c1-16) pid=$(pgrep -x serendipd)" > $O
i=0; while [ $i -lt $N ]; do
  echo "$(date -u +%FT%TZ) rss_kib=$(ps -o rss= -p $(pgrep -x serendipd)) pods=$(kubectl get pods -A --no-headers 2>/dev/null | wc -l) mem_used_mib=$(free -m | awk "/Mem:/{print \$3}")" >> $O
  i=$((i+1)); sleep $I
done
echo "# done" >> $O
