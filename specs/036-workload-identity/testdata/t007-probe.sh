# Runs inside a pod: sign in with the pod's own token, read a path, and say
# whether the value matches a hash. Prints no token and no value.
# Args: <kv path> <sha256 of the expected password> [role] [token file] [addr] [ca|-k]
P="$1"; WANT="$2"; ROLE="${3:-$SERENDIP_SECRETS_ROLE}"; TF="${4:-$SERENDIP_IDENTITY_TOKEN_FILE}"
ADDR="${5:-$SERENDIP_SECRETS_ADDR}"; CA="--cacert ${SERENDIP_SECRETS_CACERT}"; [ "$6" = "-k" ] && CA="-k"
J=$(cat "$TF" 2>/dev/null)
if [ -z "$J" ]; then echo "login: no token at $TF"; exit 0; fi
L=$(curl -sS $CA -o /tmp/l.json -w '%{http_code}' -X POST "$ADDR/v1/auth/kubernetes/login" -d "{\"role\":\"$ROLE\",\"jwt\":\"$J\"}")
CT=$(sed -n 's/.*"client_token":"\([^"]*\)".*/\1/p' /tmp/l.json)
TTL=$(sed -n 's/.*"lease_duration":\([0-9]*\).*/\1/p' /tmp/l.json)
ERR=$(sed -n 's/.*"errors":\[\([^]]*\)\].*/\1/p' /tmp/l.json); rm -f /tmp/l.json
if [ -n "$CT" ]; then printf "%s\n" "login as $ROLE: HTTP $L, token issued, ttl ${TTL}s"; else printf "%s\n" "login as $ROLE: HTTP $L, refused: $ERR"; exit 0; fi
R=$(curl -sS $CA -o /tmp/r.json -w '%{http_code}' -H "X-Vault-Token: $CT" "$ADDR/v1/$P")
GOT=$(sed -n 's/.*"password":"\([^"]*\)".*/\1/p' /tmp/r.json | tr -d '\n' | sha256sum | cut -c1-64)
ERR=$(sed -n 's/.*"errors":\[\([^]]*\)\].*/\1/p' /tmp/r.json); rm -f /tmp/r.json
if [ "$GOT" = "$WANT" ]; then printf "%s\n" "  read $P: HTTP $R, the value matches"; else printf "%s\n" "  read $P: HTTP $R, no value $ERR"; fi
