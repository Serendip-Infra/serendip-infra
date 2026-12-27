#!/usr/bin/env bash
# Spec 035 T024: the two policies by hand (plan decision 10).
#     t024-policies.sh KUBECONFIG report|enforce|off
# ALLOWED (t024-allowed.txt) says who passes each policy. In report mode they
# pass too, so a warning is about somebody the list doesn't know.
set -euo pipefail
kc=$1 mode=$2
here=$(cd "$(dirname "$0")" && pwd)
k() { kubectl --kubeconfig "$kc" "$@"; }
if [ "$mode" = off ]; then
	k delete validatingadmissionpolicybinding serendip-platform-objects serendip-platform-containers; exit
fi
case $mode in report) actions='[Warn, Audit]' ;; enforce) actions='[Deny, Audit]' ;; *) exit 2 ;; esac
allowed() { sed -n "s/^$1 \(.*\)/'\1'/p" "${ALLOWED:-$here/t024-allowed.txt}" | paste -sd, -; }
msg="Serendip manages this object. Change it in Serendip (console, CLI or API). If Serendip is broken, see 'Break-glass' in operations.md."
k apply -f - <<Y
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingAdmissionPolicy
metadata: {name: serendip-platform-objects}
spec:
  failurePolicy: Fail
  matchConstraints:
    resourceRules:
    - apiGroups: [openchoreo.dev]
      apiVersions: ["*"]
      operations: [CREATE, UPDATE, DELETE]
      resources: ["*/*"]
    - apiGroups: [networking.k8s.io]
      apiVersions: ["*"]
      operations: [CREATE, UPDATE, DELETE]
      resources: [networkpolicies]
  matchConditions:
  - name: the-platforms
    expression: >-
      request.resource.group == 'openchoreo.dev' ||
      (request.operation == 'DELETE' ? oldObject : object).metadata.?name.orValue('') == 'serendip-deny-openchoreo-api'
  validations:
  - expression: "request.userInfo.username in [$(allowed objects)]"
    reason: Forbidden
    message: "$msg"
---
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingAdmissionPolicy
metadata: {name: serendip-platform-containers}
spec:
  failurePolicy: Fail
  matchConstraints:
    resourceRules:
    - {apiGroups: [""], apiVersions: ["*"], operations: [DELETE], resources: [namespaces]}
    - {apiGroups: [apiextensions.k8s.io], apiVersions: ["*"], operations: [DELETE], resources: [customresourcedefinitions]}
  matchConditions:
  - name: the-platforms
    expression: >-
      request.resource.resource == 'customresourcedefinitions'
      ? oldObject.spec.group == 'openchoreo.dev'
      : (oldObject.metadata.name.startsWith('openchoreo-') || oldObject.metadata.name == 'serendip-builds' ||
         oldObject.metadata.name == 'workflows-serendip-builds' ||
         oldObject.metadata.?labels.orValue({}).exists(l, l.startsWith('openchoreo.dev/')))
  validations:
  - expression: "request.userInfo.username in [$(allowed containers)]"
    reason: Forbidden
    message: "$msg"
---
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingAdmissionPolicyBinding
metadata: {name: serendip-platform-objects}
spec: {policyName: serendip-platform-objects, validationActions: $actions}
---
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingAdmissionPolicyBinding
metadata: {name: serendip-platform-containers}
spec: {policyName: serendip-platform-containers, validationActions: $actions}
Y
