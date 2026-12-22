package identity

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateAdminUsername(t *testing.T) {
	for _, c := range []struct {
		name string
		ok   bool
	}{
		{"admin", true},
		{"abc", true},
		{"owner.1_x-y", true},
		{strings.Repeat("a", 32), true},
		{"ab", false},
		{strings.Repeat("a", 33), false},
		{"", false},
		{"Admin", false},
		{"ad min", false},
		{"adm@n", false},
		{"ädmin", false},
	} {
		err := ValidateAdminUsername(c.name)
		if (err == nil) != c.ok {
			t.Errorf("%q: err = %v, want ok=%v", c.name, err, c.ok)
		}
		if err != nil && !errors.Is(err, ErrInvalidFirstAdmin) {
			t.Errorf("%q: %v does not wrap ErrInvalidFirstAdmin", c.name, err)
		}
	}
}

func TestValidateAdminPassword(t *testing.T) {
	for _, c := range []struct {
		name string
		pw   string
		ok   bool
	}{
		{"12 characters", "abcdefghijkl", true},
		{"spaces and symbols", "correct horse!", true},
		{"12 non-ASCII characters", strings.Repeat("ä", 12), true},
		{"128 bytes", strings.Repeat("x", 128), true},
		{"11 characters", "abcdefghijk", false},
		{"11 characters in 22 bytes", strings.Repeat("ä", 11), false},
		{"129 bytes", strings.Repeat("x", 129), false},
		{"empty", "", false},
		{"a newline", "abcdefghijkl\n", false},
		{"a NUL", "abcdefghijkl\x00", false},
		{"not UTF-8", "abcdefghijkl\xff", false},
	} {
		err := ValidateAdminPassword([]byte(c.pw))
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok=%v", c.name, err, c.ok)
		}
		if err != nil {
			if !errors.Is(err, ErrInvalidFirstAdmin) {
				t.Errorf("%s: %v does not wrap ErrInvalidFirstAdmin", c.name, err)
			}
			if c.pw != "" && strings.Contains(err.Error(), c.pw) {
				t.Errorf("%s: the error holds the password", c.name)
			}
		}
	}
}

func TestGeneratePassword(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		pw, err := GeneratePassword()
		if err != nil {
			t.Fatal(err)
		}
		if len(pw) != GeneratedPasswordLen {
			t.Fatalf("length %d, want %d", len(pw), GeneratedPasswordLen)
		}
		if err := ValidateAdminPassword(pw); err != nil {
			t.Fatalf("a generated password breaks the rules: %v", err)
		}
		for _, c := range pw {
			if !strings.ContainsRune(passwordAlphabet, rune(c)) {
				t.Fatalf("%q is not in the alphabet", c)
			}
		}
		if seen[string(pw)] {
			t.Fatal("the same password twice")
		}
		seen[string(pw)] = true
	}
}
