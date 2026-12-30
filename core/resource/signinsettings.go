package resource

import (
	"fmt"
	"net/url"
	"strings"
	"unicode"
)

// KindSignInSettings is what the sign-in page links to (spec 040 plan decision
// 10): one resource at "/".
const KindSignInSettings Kind = "SignInSettings"

// maxSignInURL bounds an address, in bytes.
const maxSignInURL = 2048

// SignInSettingsSpec holds the organisation's own pages; "" is none.
type SignInSettingsSpec struct {
	PrivacyURL string `json:"privacyUrl,omitempty"`
	TermsURL   string `json:"termsUrl,omitempty"`
}

// SignInLinksShown is True once the sign-in page shows the links that are
// set, and only those.
const SignInLinksShown = "LinksShown"

type SignInSettingsStatus struct {
	// Observed is the spec that the condition is about.
	Observed SignInSettingsSpec `json:"observed"`
	Status
}

type SignInSettings = Resource[SignInSettingsSpec, SignInSettingsStatus]

// ValidateSignInSettings checks that the settings are at "/", and that each
// address is an https one: it's shown to people who haven't signed in yet.
func ValidateSignInSettings(m Metadata, s SignInSettingsSpec) error {
	if len(m.OwnerRefs) != 0 {
		return fmt.Errorf("%w: metadata.ownerRefs: the sign-in settings are at /, owned by nothing", ErrValidation)
	}
	for _, f := range []struct{ field, value string }{{"spec.privacyUrl", s.PrivacyURL}, {"spec.termsUrl", s.TermsURL}} {
		if f.value != "" && !isWebPage(f.value) {
			return fmt.Errorf("%w: %s: must be an https:// address of at most %d bytes, without a username or spaces", ErrValidation, f.field, maxSignInURL)
		}
	}
	return nil
}

func isWebPage(s string) bool {
	if len(s) > maxSignInURL || strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || !unicode.IsPrint(r) || strings.ContainsRune("\"'<>\\`{}", r)
	}) {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Opaque == ""
}
