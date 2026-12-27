#!/usr/bin/env bash
# Spec 035 T024: Serendip's own client certificate, by hand: a key, a
# CertificateSigningRequest for the user serendip:control-plane, its approval, a
# kubeconfig with it, and its binding to cluster-admin.
#     t024-identity.sh ADMIN_KUBECONFIG OUT_KUBECONFIG [SECONDS]
set -euo pipefail
admin=$1 out=$2 secs=${3:-31536000}
k() { kubectl --kubeconfig "$admin" "$@"; }
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
name=serendip-control-plane-$RANDOM
MSYS_NO_PATHCONV=1 openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes \
	-keyout "$(cygpath -m "$tmp" 2>/dev/null || echo "$tmp")/key.pem" -subj "/CN=serendip:control-plane" -out "$(cygpath -m "$tmp" 2>/dev/null || echo "$tmp")/csr.pem" 2>/dev/null
k apply -f - >/dev/null <<Y
apiVersion: certificates.k8s.io/v1
kind: CertificateSigningRequest
metadata: {name: $name}
spec:
  signerName: kubernetes.io/kube-apiserver-client
  expirationSeconds: $secs
  usages: [client auth, digital signature]
  request: $(base64 -w0 <"$tmp/csr.pem")
Y
k certificate approve "$name" >/dev/null
for _ in $(seq 30); do
	c=$(k get csr "$name" -o jsonpath='{.status.certificate}'); [ -n "$c" ] && break; sleep 1
done
echo "$c" | base64 -d >"$tmp/crt.pem"
k apply -f - >/dev/null <<'Y'
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata: {name: serendip-control-plane}
roleRef: {apiGroup: rbac.authorization.k8s.io, kind: ClusterRole, name: cluster-admin}
subjects: [{apiGroup: rbac.authorization.k8s.io, kind: User, name: "serendip:control-plane"}]
Y
k config view --raw --minify --flatten >"$out"; chmod 600 "$out"
old=$(kubectl --kubeconfig "$out" config view --raw -o jsonpath='{.contexts[0].context.user}')
kubectl --kubeconfig "$out" config delete-user "$old" >/dev/null
w() { cygpath -m "$1" 2>/dev/null || echo "$1"; }
kubectl --kubeconfig "$out" config set-credentials serendip --client-certificate="$(w "$tmp/crt.pem")" --client-key="$(w "$tmp/key.pem")" --embed-certs >/dev/null
kubectl --kubeconfig "$out" config set-context --current --user=serendip >/dev/null
echo "asked for $secs s; the certificate:"
openssl x509 -noout -subject -issuer -startdate -enddate <"$tmp/crt.pem"
echo "who the cluster says it is: $(kubectl --kubeconfig "$out" auth whoami -o jsonpath='{.status.userInfo.username} {.status.userInfo.groups}')"
