// Package client speaks to a Serendip control plane. Client upserts this
// agent's own Node through /v1/nodes (spec 004, the edge-1 path); Agent
// speaks the agent channel (spec 031: redemption, heartbeats, reports
// and operations) with the node's own credential. Both define their own
// wire structs rather than importing core/resource: agent/ is just
// another API client, like the UI, CLI and MCP (constitution rule 7).
package client
