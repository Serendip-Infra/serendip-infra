-- Spec 034 T014 (plan decision 9): when the agent channel stopped serving
-- plain HTTP, for good. Agents that joined before spec 034 speak plain HTTP
-- until they move to TLS; each Node records its first use of TLS
-- (status.agentTlsSince), and once every Node with a live credential has,
-- this row is written in the same transaction as its audit row. No row
-- means plain HTTP is still served for joined agents' own node routes.
CREATE TABLE IF NOT EXISTS agent_channel (
    id              INTEGER PRIMARY KEY CHECK (id = 1),
    plain_closed_at TEXT NOT NULL
);
