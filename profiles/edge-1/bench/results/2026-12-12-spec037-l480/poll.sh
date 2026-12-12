#!/bin/sh
# every 2 s: time, API ok?, the two named routes HTTP codes, openobserve (no host)
export KUBECONFIG=~/.kube/config
while [ ! -f ~/t037/poll.stop ]; do
  api=$(kubectl get --raw /readyz >/dev/null 2>&1 && echo up || echo DOWN)
  a=$(curl -s -o /dev/null -m 3 -w "%{http_code}" -H "Host: identity.localhost" http://127.0.0.1:30080/.well-known/openid-configuration)
  b=$(curl -s -o /dev/null -m 3 -w "%{http_code}" -H "Host: env-5741cec4b2-openchoreo-control-plane.localhost" http://127.0.0.1:30080/cmp-be13c5a065-http/)
  echo "$(date -u +%T) api=$api identity=$a app=$b"
  sleep 2
done
