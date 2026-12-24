package catalog

// The HTTPS setting and certificates (spec 034 plan decision 13). The
// operations exist here as soon as their routes do (the catalogue's
// parity test); T015 adds what the CLI needs around them: trust by
// fingerprint at login, `https ca`, and MCP's import from a path on the
// CLI's machine. Until then the key never passes through a model: the
// import is the CLI's only.

const (
	certificateKeyNoModel   = "the private key never passes through a model (spec 034 plan decision 13); a person imports it with the CLI or the console"
	certificateRemovePerson = "removing the uploaded certificate takes its key pair away: a person's, as agents are refused it (spec 034)"
)

var (
	httpsSpec = Param{Name: "spec", In: InBody, Type: Object, Required: true,
		Description: `The setting, as JSON: {"domainSource": "localhost|addressName|ownDomain", "domain": "...", "certificateSource": "none|internalCA|acme|imported", ` +
			`"acme": {"directory": "https://...", "email": "...", "dns": {"provider": "...", "settings": {...}, "credentials": {"<field>": "<value>"}}}}. ` +
			`https show lists the choices, the DNS providers and their fields. A credential sent as "<set>" keeps the stored one. ` +
			`"generation": the one last read refuses the change (409) if it has moved on`}
	httpsGeneration = Param{Name: "generation", In: InField, Type: Integer,
		Description: "The setting's generation as last read; the change is refused (409) if it has moved on"}
)

func httpsOperations() []Operation {
	return []Operation{
		{Name: "https_show", CLI: []string{"https", "show"}, MCP: true,
			Summary: "The platform's HTTPS setting: the domain, the certificate source and its settings (credentials as \"<set>\"), how far applying it got, the served certificates, the DNS records to make, and the choices",
			Method:  "GET", Path: "/v1/platform/https", Hints: Hints{ReadOnly: true, Idempotent: true}},
		{Name: "https_set", CLI: []string{"https", "set"}, MCP: true,
			Summary: "Change the platform's HTTPS setting (--file setting.json). It's applied in the background: follow it with https show. Run https check first",
			Method:  "PUT", Path: "/v1/platform/https", Params: []Param{httpsSpec}, Hints: Hints{Idempotent: true}},
		{Name: "https_check", CLI: []string{"https", "check"}, MCP: true,
			Summary: "Check a setting (--file setting.json) without changing anything: whether the names resolve to this platform, the CA's CAA records, the ACME directory and the DNS provider's credentials, each with what to fix",
			Method:  "POST", Path: "/v1/platform/https/check", Params: []Param{httpsSpec}, Hints: Hints{Idempotent: true}},
		{Name: "certificates_list", CLI: []string{"certificates", "list"}, MCP: true,
			Summary: "The served certificates: each one's names, issuer, when it ends and renews, and the uploaded certificate, if any",
			Method:  "GET", Path: "/v1/platform/certificates", Hints: Hints{ReadOnly: true, Idempotent: true}},
		{Name: "certificate_import", CLI: []string{"certificates", "import"},
			Summary: "Upload a certificate (--certificate cert.pem, the server's first, then its intermediates) and its key (--key key.pem), read from files. While the imported source is in use, it must name the domain and *.domain",
			Method:  "PUT", Path: "/v1/platform/certificates/imported",
			Params: []Param{
				{Name: "certificate", In: InField, Required: true, FromFile: true, Description: "The certificate chain, PEM, read from this file"},
				{Name: "key", In: InField, Required: true, FromFile: true, CLIOnly: certificateKeyNoModel, Description: "The private key, PEM, read from this file (- for standard input); never the command line"},
				httpsGeneration,
			}, Hints: Hints{Idempotent: true}},
		{Name: "certificate_remove", CLI: []string{"certificates", "remove"},
			Summary: "Remove the uploaded certificate and its key pair. Refused while the imported source is in use",
			Method:  "DELETE", Path: "/v1/platform/certificates/imported", Hints: Hints{Destructive: true, Idempotent: true}},
	}
}
