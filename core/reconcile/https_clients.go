package reconcile

import (
	"fmt"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// ClientUpdate is one thing the people and machines that use the platform
// must do after a change of the HTTPS setting (spec 034 criterion 12): who,
// and what. The change's answer carries them, so every interface shows them
// as the change is made.
type ClientUpdate struct {
	// Client is who: one of the Client* constants.
	Client string `json:"client"`
	Action string `json:"action"`
}

// Who a ClientUpdate is for.
const (
	ClientSignIn   = "signIn"
	ClientBrowsers = "browsers"
	ClientCLI      = "cli"
	ClientMCP      = "mcp"
	ClientApps     = "apps"
	ClientAgents   = "agents"
)

// agentsUnchanged is said whenever anything changes: the agent channel is
// named by the agent address and keeps the internal CA (plan decision 9),
// so no agent needs a thing.
var agentsUnchanged = ClientUpdate{ClientAgents, "Nothing: agents reach serendipd at its agent address, not the domain, " +
	"and the channel keeps the internal CA."}

// ClientUpdates lists what clients must do once the setting moves from
// before to after: nil when nothing they use changes (the same domain and
// CA, such as new DNS credentials). caSHA256 is the internal CA's
// fingerprint, "" if it isn't known. Placeholders are in braces, never
// angle brackets, which JSON encoders escape.
func ClientUpdates(before, after resource.HTTPSSpec, caSHA256 string) []ClientUpdate {
	switch {
	case !before.On() && !after.On():
		return nil
	case !after.On():
		return []ClientUpdate{
			{ClientSignIn, "Everyone signs in again, once: sign-in moves back to the install's own address, and tokens issued before stop working."},
			{ClientBrowsers, "The console is on the node's loopback address again (SERENDIP_ADDR), reached from another machine through an SSH tunnel; https://" +
				before.Domain + " stops answering."},
			{ClientCLI, "On each machine with the CLI: serendip login --server http://localhost:{port}, through the tunnel."},
			{ClientMCP, "Assistants that run serendip mcp follow the CLI's sign-in; one that reaches /mcp itself moves to the loopback address too."},
			{ClientApps, "Apps answer over plain http on the gateway's port again: update links and the clients that call them by name."},
			agentsUnchanged,
		}
	}
	d := after.Domain
	console, identity, wildcard := resource.PlatformNames(d)
	domainMoved := !before.On() || !strings.EqualFold(before.Domain, d)
	if !domainMoved && caOf(before) == caOf(after) {
		return nil
	}
	pin := ""
	if after.CertificateSource == resource.CertificateInternalCA && caSHA256 != "" {
		pin = " --ca-sha256 " + caSHA256
	}
	if after.CertificateSource != resource.CertificateInternalCA {
		// The CLI offers to trust a root only when the server shows it
		// (the internal CA's, or a root an uploaded chain carries); a
		// public CA's is in the machine's store already.
		pin += " (a CA the machine doesn't trust already, such as a staging or test one, goes in its trust store first)"
	}
	if domainMoved {
		return []ClientUpdate{
			{ClientSignIn, fmt.Sprintf("Everyone signs in again, once: sign-in moves to https://%s, and tokens issued before stop working.", identity)},
			{ClientBrowsers, fmt.Sprintf("The console is at https://%s/: update bookmarks. %s", console, trustWords(before, after, caSHA256))},
			{ClientCLI, fmt.Sprintf("On each machine with the CLI: serendip login --server https://%s%s", console, pin)},
			{ClientMCP, fmt.Sprintf("Assistants that run serendip mcp follow the CLI's sign-in; one that reaches /mcp itself moves to https://%s/mcp and signs in again.", console)},
			{ClientApps, fmt.Sprintf("Apps answer at https://{environment}-{organization}.%s (under %s), and plain http redirects there: "+
				"update links and the clients that call them by name.", d, wildcard)},
			agentsUnchanged,
		}
	}
	// The same domain from another CA: sign-in, addresses and apps stay.
	return []ClientUpdate{
		{ClientBrowsers, trustWords(before, after, caSHA256)},
		{ClientCLI, fmt.Sprintf("A CLI that trusted a root for %s refuses another: on each such machine, serendip login --server https://%s --reset-trust%s",
			console, console, pin)},
		{ClientMCP, "Assistants that run serendip mcp follow the CLI's trust: nothing more once the CLI trusts the new root."},
		agentsUnchanged,
	}
}

// caOf names where s's certificates come from, as far as a client's trust
// goes: another ACME directory is another CA.
func caOf(s resource.HTTPSSpec) string {
	if s.CertificateSource == resource.CertificateACME && s.ACME != nil {
		return "acme " + s.ACME.Directory
	}
	return string(s.CertificateSource)
}

// trustWords says what devices must trust under after, coming from before.
func trustWords(before, after resource.HTTPSSpec, caSHA256 string) string {
	switch after.CertificateSource {
	case resource.CertificateInternalCA:
		if before.On() && before.CertificateSource == resource.CertificateInternalCA {
			return "Devices that trust the internal CA keep trusting it: it's the same root."
		}
		fp := ""
		if caSHA256 != "" {
			fp = " (SHA-256 " + caSHA256 + ")"
		}
		return "Each device trusts the internal CA" + fp + " once: download it from Settings › Domain and certificates, or GET /v1/platform/https/ca."
	case resource.CertificateACME:
		return "Nothing to install when the ACME CA is a public one that systems already trust; a staging or test CA's root must be trusted by hand, if at all."
	case resource.CertificateImported:
		return "Each device must trust the CA that signed the uploaded certificate (nothing to install when it's a public one)."
	}
	return ""
}
