# Versions

Longhorn **1.13.1**, its own Helm chart (`installer.go`), V1 data engine,
API `longhorn.io/v1beta2`. Read from longhorn-manager's source at that tag and
seen live (spec 032 T002, T015, T017). Check these on an upgrade:

- **Moving copies:** `nodes.longhorn.io` `spec.evictionRequested`. The webhook
  wants `spec.allowScheduling` false in the same change. The copy on the node is
  deleted only once another is whole. Unattached volumes move too.
- **A copy** (`replicas.longhorn.io`): `healthyAt` is empty while it's being
  made, and `failedAt` is set on one that failed, which may still hold data.
- **A node that left:** Longhorn keeps its record. The webhook then allows only
  turning scheduling off, and the delete only with no copy or engine on it.
- **Drain:** the setting `node-drain-policy` is the default,
  `block-if-contains-last-replica`: an instance manager's disruption budget
  stays while it has a volume's last healthy copy.
- **Helpers:** `csi-attacher` and `csi-provisioner` (the label `app`) have a
  budget of at least one running, and the chart runs one of each.
- **On disk:** copies are in `/var/lib/longhorn`.
