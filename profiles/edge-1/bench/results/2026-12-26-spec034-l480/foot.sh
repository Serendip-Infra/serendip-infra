#!/bin/bash
# foot.sh LABEL [N]: the running install's idle footprint, N samples a minute apart (default 10), to
# foot-LABEL.txt: the node (metrics-server), the pods HTTPS touches (the gateway's proxy, ServiceLB,
# cert-manager, sign-in), free memory, the RSS of k3s, serendipd and the agent, and serendipd's and the
# agent's CPU ticks (1/100 s) over the window.
cd ~/t034; export KUBECONFIG=~/.kube/config; O=foot-$1.txt; N=${2:-10}
sp=$(systemctl show serendipd -p MainPID --value); ap=$(systemctl show serendip-agent -p MainPID --value)
s0=$(awk '{print $14+$15}' /proc/$sp/stat); a0=$(awk '{print $14+$15}' /proc/$ap/stat); t0=$(date +%s)
{
echo "# $1 from $(date -u +%FT%TZ), serendipd pid $sp, agent pid $ap"
for i in $(seq 1 $N); do
  echo "## $(date -u +%T)"
  kubectl top node --no-headers
  kubectl top pod -A --no-headers | grep -E "kgateway-system|svclb|cert-manager|thunder|identity" | sort
  free -m | sed -n 2p
  ps -o rss=,comm= -C k3s-server -C serendipd -C serendip-agent
  [ $i -lt $N ] && sleep 60
done
s1=$(awk '{print $14+$15}' /proc/$sp/stat); a1=$(awk '{print $14+$15}' /proc/$ap/stat); t1=$(date +%s)
echo "## cpu ticks over $((t1-t0)) s: serendipd $((s1-s0)), agent $((a1-a0))"
} > $O
