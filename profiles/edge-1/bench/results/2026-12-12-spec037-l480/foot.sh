#!/bin/sh
export KUBECONFIG=~/.kube/config
date -u; kubectl top node --no-headers; kubectl top pod -A --no-headers | grep -i -E "traefik|svclb"
free -m | sed -n 2p; ps -o rss=,comm= -C k3s-server -C k3s -C serendipd -C serendip-agent 2>/dev/null
