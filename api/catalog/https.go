package catalog

// The HTTPS setting and certificates (spec 034 plan decision 13). The CLI
// adds what isn't a catalogue operation around them (T015): trust by
// fingerprint at login, and `https ca`, which reads GET
// /v1/platform/https/ca outside sign-in. The private key never passes
// through a model: the CLI reads it from a file, and serendip mcp offers
// CertificateImportTool, which takes paths on the person's machine.

const (
	certificateKeyNoModel   = "the private key never passes through a model (spec 034 plan decision 13); a person imports it with the CLI or the console"
	certificateImportMCP    = "the private key never passes through a model (spec 034 plan decision 13): serendip mcp's certificate_import reads the files on the person's machine; serendipd's /mcp, elsewhere, has none"
	certificateRemovePerson = "removing the uploaded certificate takes its key pair away: a person's, as agents are refused it (spec 034)"
)

// CertificateImportedPath is the uploaded certificate's route.
const CertificateImportedPath = "/v1/platform/certificates/imported"

// CertificateImportPath is the path a call of CertificateImportTool is
// built with. It's no API route: serendip mcp answers it itself.
const CertificateImportPath = "/local/certificates/import"

// CertificateImportTool is serendip mcp's import (spec 034 T015): it takes
// the paths of the certificate and key files on the machine serendip mcp
// runs on, which reads them, checks they're a certificate chain and its
// matching key, and sends them as PUT CertificateImportedPath. The key
// never passes through the model, and nothing but a certificate and its
// key leaves the machine.
func CertificateImportTool() Operation {
	return Operation{Name: "certificate_import", MCP: true,
		Summary: "Upload a certificate and its private key from files on the machine serendip mcp runs on, replacing the uploaded one; ask the person first, naming the files. " +
			"serendip mcp reads the files and sends only the certificates and the matching key in them; their contents never come back to you. While the imported source is in use, it must name the domain and *.domain",
		Method: "PUT", Path: CertificateImportPath,
		Params: []Param{
			{Name: "certificateFile", In: InField, Required: true, Description: "Absolute path of the certificate chain file, PEM: the server's certificate first, then its intermediates"},
			{Name: "keyFile", In: InField, Required: true, Description: "Absolute path of its private key file, PEM"},
			httpsGeneration,
		}, Hints: Hints{Destructive: true, Idempotent: true}}
}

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
			Method:  "PUT", Path: CertificateImportedPath,
			Params: []Param{
				{Name: "certificate", In: InField, Required: true, FromFile: true, Description: "The certificate chain, PEM, read from this file"},
				{Name: "key", In: InField, Required: true, FromFile: true, CLIOnly: certificateKeyNoModel, Description: "The private key, PEM, read from this file (- for standard input); never the command line"},
				httpsGeneration,
			}, Hints: Hints{Idempotent: true}},
		{Name: "certificate_remove", CLI: []string{"certificates", "remove"},
			Summary: "Remove the uploaded certificate and its key pair. Refused while the imported source is in use",
			Method:  "DELETE", Path: CertificateImportedPath, Hints: Hints{Destructive: true, Idempotent: true}},
	}
}
