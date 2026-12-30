package identity

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"unicode"
	"unicode/utf8"
)

// FirstAdmin is an optional interface of the Identity capability's provider:
// it sets the first administrator a fresh install will create, before the
// provider is installed (specs/033-setup-wizard plan decision 8). Setup's
// confirm calls it once the person has chosen a username and a password.
//
// SetFirstAdmin stores the password where the provider's install will read
// it, and uses username from then on. It may be called again with the same
// or other values until the provider has been installed, so a confirm that
// failed half-way can be repeated. Once an install exists it returns an
// error wrapping ErrFirstAdminExists and changes nothing, since the
// provider has already stored its administrator. The password is never
// logged or kept in memory beyond the call.
type FirstAdmin interface {
	SetFirstAdmin(ctx context.Context, username string, password []byte) error
}

// DefaultAdminUsername is the first administrator's username when the person
// doesn't choose one, and on every install from before setup existed.
const DefaultAdminUsername = "admin"

// The first administrator's rules (plan decision 8).
const (
	AdminUsernameMin = 3
	AdminUsernameMax = 32
	// AdminPasswordMin is the shortest password a person may choose.
	AdminPasswordMin = 12
	// AdminPasswordMax bounds what a sign-in form and a Secret carry.
	AdminPasswordMax = 128
	// GeneratedPasswordLen is the length of a password setup makes up.
	GeneratedPasswordLen = 20
)

var (
	// ErrInvalidFirstAdmin is wrapped by every username or password that
	// breaks the rules.
	ErrInvalidFirstAdmin = errors.New("identity: invalid first administrator")
	// ErrFirstAdminExists is wrapped when the provider is already installed
	// with its administrator.
	ErrFirstAdminExists = errors.New("identity: the first administrator already exists")
)

// ValidateAdminUsername checks a chosen username: 3 to 32 characters, each a
// lowercase letter, a digit, '.', '_' or '-'.
func ValidateAdminUsername(name string) error {
	if why := usernameProblem(name); why != "" {
		return fmt.Errorf("%w: %s", ErrInvalidFirstAdmin, why)
	}
	return nil
}

// usernameProblem says what's wrong with a username, "" for nothing.
func usernameProblem(name string) string {
	if n := len(name); n < AdminUsernameMin || n > AdminUsernameMax {
		return fmt.Sprintf("the username must be %d to %d characters", AdminUsernameMin, AdminUsernameMax)
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return "the username may hold only lowercase letters, digits, '.', '_' and '-'"
		}
	}
	return ""
}

// ValidateAdminPassword checks a chosen password: valid UTF-8, at least 12
// characters, at most 128 bytes, and no control characters. The error never
// includes the password.
func ValidateAdminPassword(password []byte) error {
	if !utf8.Valid(password) {
		return fmt.Errorf("%w: the password is not valid UTF-8", ErrInvalidFirstAdmin)
	}
	if n := utf8.RuneCount(password); n < AdminPasswordMin {
		return fmt.Errorf("%w: the password must be at least %d characters", ErrInvalidFirstAdmin, AdminPasswordMin)
	}
	if len(password) > AdminPasswordMax {
		return fmt.Errorf("%w: the password must be at most %d bytes", ErrInvalidFirstAdmin, AdminPasswordMax)
	}
	for _, c := range string(password) {
		if unicode.IsControl(c) {
			return fmt.Errorf("%w: the password may not hold control characters", ErrInvalidFirstAdmin)
		}
	}
	return nil
}

// passwordAlphabet leaves out look-alikes (0/O, 1/l/I), since a generated
// password is shown once and may be copied by hand. 57 symbols, 20 of them:
// about 116 bits.
const passwordAlphabet = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// GeneratePassword makes up a password of GeneratedPasswordLen characters,
// uniformly from passwordAlphabet. It passes ValidateAdminPassword.
func GeneratePassword() ([]byte, error) {
	out := make([]byte, GeneratedPasswordLen)
	limit := big.NewInt(int64(len(passwordAlphabet)))
	for i := range out {
		n, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return nil, fmt.Errorf("identity: generate a password: %w", err)
		}
		out[i] = passwordAlphabet[n.Int64()]
	}
	return out, nil
}
