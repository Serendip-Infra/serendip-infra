package thunderid

import "encoding/base64"

// logoSVG is Serendip's mark as the web console shows it (the Lucide
// "layers" icon, ui/THIRD_PARTY.md), white on the console's accent in a
// rounded tile, so it reads on ThunderID's light and dark sign-in pages
// alike (one logo serves both).
const logoSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32">` +
	`<rect width="32" height="32" rx="7" fill="#1f5fbf"/>` +
	`<g transform="translate(4 4)" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` +
	`<path d="m12.83 2.18a2 2 0 0 0-1.66 0L2.6 6.08a1 1 0 0 0 0 1.83l8.58 3.91a2 2 0 0 0 1.66 0l8.58-3.9a1 1 0 0 0 0-1.83Z"/>` +
	`<path d="m22 17.65-9.17 4.16a2 2 0 0 1-1.66 0L2 17.65"/>` +
	`<path d="m22 12.65-9.17 4.16a2 2 0 0 1-1.66 0L2 12.65"/>` +
	`</g></svg>`

// LogoURL is the applications' logoUrl: the sign-in and consent pages show
// it. It's a data: URI because the sign-in page's Content-Security-Policy
// allows images from its own origin and data: only (ThunderID 1.0.1,
// VERSIONS.md), and logoUrl is at most 2048 characters.
var LogoURL = "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(logoSVG))
