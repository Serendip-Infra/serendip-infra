// Package run is the resident agent (`serendip-agent run`, spec 031 plan
// decision 8): its state directory, the heartbeat, operation polling, one
// operation at a time, and crash recovery by verification. It reaches the
// control plane only through the agent channel (agent/client.Agent) and
// works with the cluster down: nothing here reads the cluster's API.
package run
