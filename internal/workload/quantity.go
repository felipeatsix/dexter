package workload

import (
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// quantityRE is a Kubernetes quantity: a number, then a binary suffix (Ki,
// Mi...), a decimal suffix (n, u, m, k, M...) or an exponent (e3, E-2).
var quantityRE = regexp.MustCompile(`^([+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+))(Ki|Mi|Gi|Ti|Pi|Ei|n|u|m|k|M|G|T|P|E|[eE][+-]?[0-9]+)?$`)

var binarySuffix = map[string]int64{"Ki": 1, "Mi": 2, "Gi": 3, "Ti": 4, "Pi": 5, "Ei": 6}

var decimalSuffix = map[string]int64{"n": -9, "u": -6, "m": -3, "": 0, "k": 3, "M": 6, "G": 9, "T": 12, "P": 15, "E": 18}

// ParseQuantity reads a Kubernetes quantity, such as 250m, 1, 0.5, 512Mi or
// 1e3, as an exact number. Negative quantities are refused: no resource can
// be negative.
func ParseQuantity(s string) (*big.Rat, error) {
	m := quantityRE.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return nil, fmt.Errorf("%q is not a quantity (like 250m, 1, 512Mi or 2Gi)", s)
	}
	n, ok := new(big.Rat).SetString(m[1])
	if !ok {
		return nil, fmt.Errorf("%q is not a quantity", s)
	}
	if n.Sign() < 0 {
		return nil, fmt.Errorf("%q is negative", s)
	}
	suffix := m[2]
	switch {
	case binarySuffix[suffix] > 0:
		n.Mul(n, new(big.Rat).SetInt(new(big.Int).Lsh(big.NewInt(1), uint(10*binarySuffix[suffix]))))
	case len(suffix) > 1 && (suffix[0] == 'e' || suffix[0] == 'E'):
		exp, err := strconv.ParseInt(suffix[1:], 10, 32)
		if err != nil || exp > 18 || exp < -9 {
			return nil, fmt.Errorf("%q has an exponent out of range", s)
		}
		n.Mul(n, pow10(exp))
	default:
		n.Mul(n, pow10(decimalSuffix[suffix]))
	}
	return n, nil
}

func pow10(exp int64) *big.Rat {
	p := new(big.Int).Exp(big.NewInt(10), big.NewInt(abs(exp)), nil)
	if exp < 0 {
		return new(big.Rat).SetFrac(big.NewInt(1), p)
	}
	return new(big.Rat).SetInt(p)
}

func abs(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}
