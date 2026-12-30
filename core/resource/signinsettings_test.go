package resource

import "testing"

func TestMembershipID(t *testing.T) {
	if g, p, ok := SplitMembershipID(MembershipID("g-1", "ann")); !ok || g != "g-1" || p != "ann" {
		t.Errorf("%q, %q, %v", g, p, ok)
	}
	for _, bad := range []string{"", "g", ":ann", "g:", "g:a:b"} {
		if _, _, ok := SplitMembershipID(bad); ok {
			t.Errorf("%q was taken", bad)
		}
	}
	if ValidDirectoryID("g:ann") || ValidDirectoryID("") || !ValidDirectoryID("0190-ab") {
		t.Error("ValidDirectoryID")
	}
}

func TestValidateSignInSettings(t *testing.T) {
	ok := SignInSettingsSpec{PrivacyURL: "https://example.com/privacy", TermsURL: "https://example.com/terms?x=1"}
	if err := ValidateSignInSettings(Metadata{}, ok); err != nil {
		t.Error(err)
	}
	if err := ValidateSignInSettings(Metadata{OwnerRefs: []OwnerRef{{Kind: KindProject, ID: "p"}}}, ok); err == nil {
		t.Error("an owner was taken")
	}
	if err := ValidateSignInSettings(Metadata{}, SignInSettingsSpec{TermsURL: "javascript:alert(1)"}); err == nil {
		t.Error("a script was taken")
	}
}
