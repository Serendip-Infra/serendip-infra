package catalog

// investigationTools are the read operations an investigation run may use
// (specs/029-ai-diagnosis plan decision 11): Incidents, their timeline,
// comments, past causes and investigations; the graph, Components,
// Applications, Environments, Deployments and their runtime, events and
// logs; stored logs and metrics, traces, AlertRules and Alerts,
// readiness; Secrets' metadata, never values. A run session may call nothing else but its own claim,
// renew, release and submit (api/runsession.go), and every entry must be
// a read (TestInvestigationToolsAreReads).
var investigationTools = []string{
	"incidents_list", "incidents_get", "incidents_timeline", "incidents_comments_list",
	"incidents_history", "incidents_investigations_list", "incidents_investigations_get",
	"graph_children", "graph_dependents", "graph_blast_radius",
	"components_list", "components_get", "components_dependencies",
	"applications_list", "applications_get", "applications_topology",
	"environments_list", "environments_get",
	"deployments_list", "deployments_get", "deployments_runtime", "deployments_events", "deployments_logs",
	"deployments_logs_search", "applications_logs_search", "deployments_metrics",
	"deployments_traces_list", "deployments_traces_get",
	"alertrules_list", "alertrules_get", "alerts_list", "alerts_get", "alerts_summary",
	"readiness_get",
	"secrets_list", "secrets_get",
}

// InvestigationTools returns the investigation tool set, in a fixed order.
// The operations are shared and read-only.
func InvestigationTools() []Operation {
	out := make([]Operation, 0, len(investigationTools))
	for _, name := range investigationTools {
		o, ok := byName[name]
		if !ok {
			panic("catalog: investigation tool " + name + " isn't an operation")
		}
		out = append(out, o)
	}
	return out
}
