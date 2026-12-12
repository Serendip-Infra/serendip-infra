package ops

import (
	"context"
	"errors"

	"github.com/serendip-infra/serendip-infra/agent/bootstrap"
	"github.com/serendip-infra/serendip-infra/agent/client"
	"github.com/serendip-infra/serendip-infra/agent/run"
)

// maxSettings is the longest settings line a result carries (the
// server's bound is 1024).
const maxSettings = 1000

// adopt reports the cluster a machine already belongs to (spec 031 plan
// decisions 9 and 10): its version and, for a control-plane member, its
// datastore and settings. It only reads, so its verification runs it
// again. The local control plane's instance ID, which marks the primary,
// travels in the machine's report (run.Machine).
// clusterSettings are the settings a server reports (adopt's and
// disableBundledIngress's results): its K3s server settings, plus the
// network plugin its bootstrap installed. A join takes the plugin from
// them (bug #527), so every result that reports settings carries it.
func (h Host) clusterSettings() (Settings, error) {
	settings, err := h.serverSettings()
	if err != nil {
		return nil, err
	}
	if h.exists(bootstrap.CiliumManifestPath) {
		settings["cni"] = "cilium"
	}
	return settings, nil
}

func (h Host) adopt(ctx context.Context, _ client.Operation, s *run.Session) (run.Outcome, error) {
	kind := h.installed()
	switch kind {
	case installNone:
		return run.Outcome{}, errors.New("K3s isn't installed here: adopt is for a machine already in the cluster")
	case installUnknown:
		return run.Outcome{}, errors.New("K3s's binary is here but neither its server nor its agent unit: an incomplete install can't be adopted")
	}
	version, err := h.clusterVersion(ctx)
	if err != nil {
		return run.Outcome{}, err
	}
	res := map[string]string{"clusterVersion": version}
	s.Progress("K3s " + version + " runs here as " + kind.String())
	if kind == installAgent {
		return run.Outcome{Result: res}, nil
	}
	res["datastore"] = datastoreEmbedded
	if h.exists(etcdDir) {
		res["datastore"] = datastoreReplicated
	}
	settings, err := h.clusterSettings()
	if err != nil {
		return run.Outcome{}, err
	}
	line := settings.String()
	if len(line) > maxSettings {
		return run.Outcome{}, errors.New("the cluster's settings are longer than a result can carry")
	}
	if line != "" {
		res["settings"] = line
	}
	return run.Outcome{Result: res}, nil
}
