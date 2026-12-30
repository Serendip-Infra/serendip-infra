package thunderid

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// The sign-in page's look (spec 035 plan decision 33). The page stays
// ThunderID's; an application with a theme shows it without ThunderID's own
// panel beside the form. The colours are ui/src/styles/tokens.css's, which
// design_test.go compares.
const (
	designHandle = "serendip"
	designNote   = "Serendip's sign-in page. Serendip writes it again when it changes: copy it to make your own."
	// designMark is the layout's key that says which design was written.
	designMark = "serendip"
)

// notSignedIn is said for an unknown person and for a wrong password alike,
// so the page doesn't tell who has an account. ThunderID says it for a
// password link that was replaced, too. No apostrophe: ThunderID 1.0.4
// shows one as "&#39;".
const notSignedIn = "No match. Check what you typed (capital letters count), or ask for a new link."

// signInTexts are ThunderID's texts that Serendip words itself, by
// namespace and key.
var signInTexts = map[string]map[string]string{
	"signin": {
		"forms.credentials.title":                "Sign in to Serendip",
		"forms.credentials.actions.submit.label": "Sign in",
	},
	"system": {
		"flows.executor.errors.user_not_found":      notSignedIn,
		"flows.executor.errors.invalid_credentials": notSignedIn,
	},
}

func palette(mode, page, card, text, muted, border, accent, onAccent, danger string) map[string]any {
	return map[string]any{"palette": map[string]any{
		"mode":       mode,
		"primary":    map[string]string{"main": accent, "contrastText": onAccent},
		"background": map[string]string{"default": page, "paper": card, "acrylic": card},
		"text":       map[string]string{"primary": text, "secondary": muted},
		"error":      map[string]string{"main": danger},
		"divider":    border,
	}}
}

// signInTheme has both colour schemes; which one shows is the computer's
// setting, or the button on the page.
func signInTheme() map[string]any {
	const font = `"IBM Plex Sans", system-ui, sans-serif`
	return map[string]any{
		"defaultColorScheme": "system",
		"direction":          "ltr",
		"shape":              map[string]any{"borderRadius": 8},
		"typography": map[string]any{
			"fontFamily": font, "fontSize": 14,
			"h1":     map[string]any{"fontFamily": font, "fontSize": "1.375rem", "fontWeight": 600, "lineHeight": 1.3},
			"button": map[string]any{"fontFamily": font, "textTransform": "none", "fontWeight": 500},
		},
		"colorSchemes": map[string]any{
			"light": palette("light", "#f5f7f9", "#ffffff", "#17202b", "#566273", "#e2e6eb", "#1f5fbf", "#ffffff", "#b3261e"),
			"dark":  palette("dark", "#1d242c", "#161c23", "#e6ebf0", "#9ba8b6", "#2a333d", "#7aa9f7", "#0d1117", "#ff9c93"),
		},
	}
}

// signInCSS is what a theme can't say: the page behind the card, a card
// as wide as the console's, and fields whose edges can be seen.
const signInCSS = `
:root { --page: #f5f7f9; --edge: #848f9e; --link: #1f5fbf; }
:root[data-color-scheme="dark"] { --page: #1d242c; --edge: #6b7786; --link: #7aa9f7; }
body { background: var(--page) !important; }
.MuiPaper-root { background-image: none; border-radius: 12px; box-shadow: none; max-width: 400px; }
.ThunderIDFlow--image { max-height: 48px; }
.MuiFormLabel-root { margin-bottom: 6px; font-size: 14px; font-weight: 500; color: inherit; }
.MuiFormLabel-asterisk { display: none; }
.MuiInputBase-input { height: 22px; padding: 10px 12px; }
.MuiInputBase-input::placeholder { opacity: 0 !important; }
.MuiInputBase-root:not(.Mui-focused):not(.Mui-error) .MuiOutlinedInput-notchedOutline { border-color: var(--edge); }
.rich-text-paragraph { margin: 0; font-size: 14px; }
.rich-text-link { color: var(--link); }
.MuiButton-contained, .MuiButton-contained:hover { min-height: 42px; box-shadow: none; }
`

// signInLayout is the layout, marked with the design it belongs to, so a
// look without signing in says whether it's current.
func signInLayout() map[string]any {
	l := map[string]any{"head": map[string]any{"stylesheets": []any{map[string]string{"id": "serendip", "type": "inline", "content": signInCSS}}}}
	b, err := json.Marshal([]any{signInTheme(), l, signInTexts})
	if err != nil {
		panic(err) // literals only
	}
	sum := sha256.Sum256(b)
	l[designMark] = hex.EncodeToString(sum[:8])
	return l
}

// Design names the look EnsureDesign writes; another look has another name.
func Design() string { return signInLayout()[designMark].(string) }

// EnsureDesign gives Serendip's clients' sign-in page Serendip's look.
// It asks without credentials whether the page has it already, and signs in
// to the management API under issuer only when it doesn't. A design an
// operator chose is kept. It answers whether it wrote.
func (h *HTTPS) EnsureDesign(ctx context.Context, issuer string) (bool, error) {
	current, err := designCurrent(ctx, h.client)
	if err != nil || current {
		return false, err
	}
	wrote := false
	err = h.managing(ctx, []string{issuer}, func(hc *http.Client, token string) error {
		var err error
		wrote, err = writeDesign(ctx, h.base, hc, token)
		return err
	})
	return wrote && err == nil, err
}

func designCurrent(ctx context.Context, client *kubernetes.Client) (bool, error) {
	return hasDesign(ctx, ProxyBaseURL(client), client.HTTPClient())
}

// hasDesign says whether nothing is to be written: the serendip client has
// this design, or one without Serendip's mark, which is the operator's.
func hasDesign(ctx context.Context, base string, hc *http.Client) (bool, error) {
	var got struct {
		Layout map[string]any `json:"layout"`
	}
	err := callJSON(ctx, hc, http.MethodGet, base+"/design/resolve?type=APP&id="+clientAppID, "", nil, &got)
	var se *statusError
	if errors.As(err, &se) && se.code == http.StatusNotFound {
		return false, nil // no design, or no application yet
	}
	if err != nil {
		return false, fmt.Errorf("thunderid: read the sign-in page's design: %w", err)
	}
	mark, ours := got.Layout[designMark]
	return !ours || mark == Design(), nil
}

// writeDesign writes the theme, the layout and the texts, then has the
// serendip, serendip-mcp and serendip-confirm clients use them. It answers false, and writes
// nothing, when the page is an operator's copy of Serendip's: the copy has
// its mark, so only its handle tells.
func writeDesign(ctx context.Context, base string, hc *http.Client, token string) (bool, error) {
	if theirs, err := operatorsLayout(ctx, base, hc, token); err != nil || theirs {
		return false, err
	}
	return true, putAllDesign(ctx, base, hc, token)
}

// operatorsLayout reports whether the serendip client has a layout that
// isn't the one Serendip keeps.
func operatorsLayout(ctx context.Context, base string, hc *http.Client, token string) (bool, error) {
	var app struct {
		LayoutID string `json:"layoutId"`
	}
	if err := callJSON(ctx, hc, http.MethodGet, base+"/applications/"+clientAppID, token, nil, &app); err != nil {
		return false, fmt.Errorf("thunderid: read an application: %w", err)
	}
	if app.LayoutID == "" {
		return false, nil
	}
	own, err := findDesign(ctx, base, hc, token, "layout")
	return own != app.LayoutID, err
}

func putAllDesign(ctx context.Context, base string, hc *http.Client, token string) error {
	theme, err := putDesign(ctx, base, hc, token, "theme", signInTheme())
	if err != nil {
		return err
	}
	// The texts go before the layout: its mark says all of it is written.
	for namespace, texts := range signInTexts {
		for key, value := range texts {
			if err := callJSON(ctx, hc, http.MethodPost, base+"/i18n/languages/en-US/translations/ns/"+namespace+"/keys/"+key, token, map[string]string{"value": value}, nil); err != nil {
				return fmt.Errorf("thunderid: word the sign-in page: %w", err)
			}
		}
	}
	layout, err := putDesign(ctx, base, hc, token, "layout", signInLayout())
	if err != nil {
		return err
	}
	var list struct {
		Applications []struct {
			ID       string `json:"id"`
			ClientID string `json:"clientId"`
		} `json:"applications"`
	}
	if err := callJSON(ctx, hc, http.MethodGet, base+"/applications", token, nil, &list); err != nil {
		return fmt.Errorf("thunderid: list applications: %w", err)
	}
	for _, a := range list.Applications {
		if a.ClientID != DelegateClientID && a.ClientID != ConfirmClientID {
			continue // their IDs differ where they were added to an install
		}
		if err := useDesign(ctx, base, hc, token, a.ID, theme, layout); err != nil {
			return err
		}
	}
	// Last: hasDesign asks about this one only. A serendip-mcp client added
	// later takes this one's design (ensureDelegateClient).
	return useDesign(ctx, base, hc, token, clientAppID, theme, layout)
}

// useDesign has application id use theme and layout, where it has none.
func useDesign(ctx context.Context, base string, hc *http.Client, token, id, theme, layout string) error {
	appURL := base + "/applications/" + id
	var app map[string]any
	if err := callJSON(ctx, hc, http.MethodGet, appURL, token, nil, &app); err != nil {
		return fmt.Errorf("thunderid: read an application: %w", err)
	}
	changed := false
	for key, want := range map[string]string{"themeId": theme, "layoutId": layout} {
		if have, _ := app[key].(string); have == "" {
			app[key], changed = want, true
		}
	}
	if !changed {
		return nil
	}
	if err := callJSON(ctx, hc, http.MethodPut, appURL, token, app, nil); err != nil {
		return fmt.Errorf("thunderid: give an application its sign-in page: %w", err)
	}
	return nil
}

type designEntry struct {
	ID     string `json:"id"`
	Handle string `json:"handle"`
}

// findDesign answers the ID of Serendip's theme or layout (what), "" when
// there's none yet.
func findDesign(ctx context.Context, base string, hc *http.Client, token, what string) (string, error) {
	var list struct {
		Themes  []designEntry `json:"themes"`
		Layouts []designEntry `json:"layouts"`
	}
	if err := callJSON(ctx, hc, http.MethodGet, base+"/design/"+what+"s?limit=100", token, nil, &list); err != nil {
		return "", fmt.Errorf("thunderid: list the sign-in %ss: %w", what, err)
	}
	for _, e := range append(list.Themes, list.Layouts...) {
		if e.Handle == designHandle {
			return e.ID, nil
		}
	}
	return "", nil
}

// putDesign writes Serendip's theme or layout (what), found by its handle,
// and answers its ID.
func putDesign(ctx context.Context, base string, hc *http.Client, token, what string, content map[string]any) (string, error) {
	id, err := findDesign(ctx, base, hc, token, what)
	if err != nil {
		return "", err
	}
	all := base + "/design/" + what + "s"
	doc := map[string]any{"handle": designHandle, "displayName": "Serendip", "description": designNote, what: content}
	if id != "" {
		if err := callJSON(ctx, hc, http.MethodPut, all+"/"+id, token, doc, nil); err != nil {
			return "", fmt.Errorf("thunderid: update the sign-in %s: %w", what, err)
		}
		return id, nil
	}
	var made designEntry
	if err := callJSON(ctx, hc, http.MethodPost, all, token, doc, &made); err != nil {
		return "", fmt.Errorf("thunderid: create the sign-in %s: %w", what, err)
	}
	if made.ID == "" {
		return "", fmt.Errorf("thunderid: create the sign-in %s: no ID answered", what)
	}
	return made.ID, nil
}
