package kubernetes

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

// quantitySuffixes are Kubernetes' quantity suffixes, as multipliers.
var quantitySuffixes = map[string]*big.Rat{
	"n": big.NewRat(1, 1_000_000_000), "u": big.NewRat(1, 1_000_000), "m": big.NewRat(1, 1000), "": big.NewRat(1, 1),
	"k": big.NewRat(1e3, 1), "M": big.NewRat(1e6, 1), "G": big.NewRat(1e9, 1), "T": big.NewRat(1e12, 1),
	"P": big.NewRat(1e15, 1), "E": big.NewRat(1e18, 1),
	"Ki": big.NewRat(1<<10, 1), "Mi": big.NewRat(1<<20, 1), "Gi": big.NewRat(1<<30, 1), "Ti": big.NewRat(1<<40, 1),
	"Pi": big.NewRat(1<<50, 1), "Ei": big.NewRat(1<<60, 1),
}

// ParseQuantity reads a Kubernetes quantity ("250m", "1.5Gi", "1e3") times
// scale (1000 for millicores), rounded up as Kubernetes rounds a milli or
// whole value. "" is 0; a negative value counts 0.
func ParseQuantity(s string, scale int64) (int64, error) {
	if s == "" {
		return 0, nil
	}
	num, mult, err := splitQuantity(s)
	if err != nil {
		return 0, err
	}
	if num == "" || strings.ContainsAny(num, "eExXpP/_") {
		return 0, fmt.Errorf("bad quantity %q", s)
	}
	v, ok := new(big.Rat).SetString(num)
	if !ok {
		return 0, fmt.Errorf("bad quantity %q", s)
	}
	v.Mul(v, mult).Mul(v, big.NewRat(scale, 1))
	if v.Sign() <= 0 {
		return 0, nil
	}
	// Round up: numerator ÷ denominator, plus one on a remainder.
	q, r := new(big.Int).QuoRem(v.Num(), v.Denom(), new(big.Int))
	if r.Sign() != 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return 0, fmt.Errorf("quantity %q out of range", s)
	}
	return q.Int64(), nil
}

// splitQuantity splits s into its number and its suffix's multiplier:
// binary suffixes first, then a decimal exponent (e or E followed by a
// signed integer), then decimal suffixes ("E" alone is exa).
func splitQuantity(s string) (string, *big.Rat, error) {
	for _, suf := range []string{"Ki", "Mi", "Gi", "Ti", "Pi", "Ei"} {
		if rest, ok := strings.CutSuffix(s, suf); ok {
			return rest, quantitySuffixes[suf], nil
		}
	}
	if i := strings.LastIndexAny(s, "eE"); i > 0 && i < len(s)-1 {
		e, err := strconv.ParseInt(s[i+1:], 10, 8)
		if err != nil || e > 30 || e < -30 {
			return "", nil, fmt.Errorf("bad quantity %q", s)
		}
		p := new(big.Int).Exp(big.NewInt(10), big.NewInt(max(e, -e)), nil)
		if e >= 0 {
			return s[:i], new(big.Rat).SetInt(p), nil
		}
		return s[:i], new(big.Rat).SetFrac(big.NewInt(1), p), nil
	}
	for _, suf := range []string{"n", "u", "m", "k", "M", "G", "T", "P", "E"} {
		if rest, ok := strings.CutSuffix(s, suf); ok {
			return rest, quantitySuffixes[suf], nil
		}
	}
	return s, quantitySuffixes[""], nil
}
