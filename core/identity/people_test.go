package identity

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestNewPerson_Validate(t *testing.T) {
	for _, c := range []struct {
		name string
		p    NewPerson
		ok   bool
	}{
		{"all three", NewPerson{"ann.b", "Ann Bäcker", "ann@example.com"}, true},
		{"no full name", NewPerson{"ann", "", "ann@example.com"}, true},
		{"no username", NewPerson{"", "Ann", "ann@example.com"}, false},
		{"a capital in the username", NewPerson{"Ann", "", "ann@example.com"}, false},
		{"no email", NewPerson{"ann", "", ""}, false},
		{"a name around the email", NewPerson{"ann", "", "Ann <ann@example.com>"}, false},
		{"a space after the email", NewPerson{"ann", "", "ann@example.com "}, false},
		{"a long email", NewPerson{"ann", "", strings.Repeat("a", EmailMax) + "@example.com"}, false},
		{"a line break in the name", NewPerson{"ann", "Ann\nB", "ann@example.com"}, false},
		{"text turned around", NewPerson{"ann", "Ann\u202eB", "ann@example.com"}, false},
		{"a long name", NewPerson{"ann", strings.Repeat("ä", PersonNameMax+1), "ann@example.com"}, false},
	} {
		if err := c.p.Validate(); (err == nil) != c.ok || err != nil && !errors.Is(err, ErrInvalidEntry) {
			t.Errorf("%s: %v, want ok=%v", c.name, err, c.ok)
		}
	}
}

func TestValidateGroup(t *testing.T) {
	for _, c := range []struct {
		name, group, description string
		ok                       bool
	}{
		{"both", "R & D", "Research, and development", true},
		{"no description", "devs", "", true},
		{"the longest name", strings.Repeat("ä", GroupNameMax), "", true},
		{"no name", "", "x", false},
		{"only spaces", "  ", "", false},
		{"a space at the end", "devs ", "", false},
		{"a zero-width space", "de\u200bvs", "", false},
		{"not UTF-8", "devs\xff", "", false},
		{"a long name", strings.Repeat("a", GroupNameMax+1), "", false},
		{"a long description", "devs", strings.Repeat("a", GroupDescriptionMax+1), false},
	} {
		if err := ValidateGroup(c.group, c.description); (err == nil) != c.ok || err != nil && !errors.Is(err, ErrInvalidEntry) {
			t.Errorf("%s: %v, want ok=%v", c.name, err, c.ok)
		}
	}
}

func TestPasswordLink_DoesNotPrint(t *testing.T) {
	l := PasswordLink{URL: "https://x/?inviteToken=secret"}
	if s := fmt.Sprintf("%v %+v %s", l, struct{ L PasswordLink }{l}, &l); strings.Contains(s, "secret") {
		t.Errorf("printed %s", s)
	}
}
