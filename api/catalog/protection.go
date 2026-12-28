package catalog

// The protection setting (spec 035 plan decision 12).

const protectionPerson = "whether the cluster refuses changes that go around Serendip also holds an assistant with cluster access of its own, so only a person changes it (spec 035); an assistant reads it with protection_show"

func protectionOperations() []Operation {
	return []Operation{
		{Name: "protection_show", CLI: []string{"protection", "show"}, MCP: true,
			Summary: "Whether the cluster refuses changes to the platform's objects that don't come from Serendip (enforce) or only warns (report), what the cluster holds now, and whether it knows Serendip by its own name",
			Method:  "GET", Path: "/v1/platform/protection", Hints: Hints{ReadOnly: true, Idempotent: true}},
		{Name: "protection_set", CLI: []string{"protection", "set"},
			Summary: "Choose whether the cluster refuses changes to the platform's objects that don't come from Serendip, or only warns. It's applied in the background: follow it with protection show",
			Method:  "PUT", Path: "/v1/platform/protection",
			Params: []Param{
				{Name: "mode", In: InField, Required: true, Enum: []string{"enforce", "report"}, Description: "enforce refuses them; report warns and lets them through"},
				{Name: "generation", In: InField, Type: Integer, Description: "The setting's generation as last read; the change is refused (409) if it has moved on"},
			}, Hints: Hints{Idempotent: true}},
	}
}
