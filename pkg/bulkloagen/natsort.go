package bulkloagen

import "strings"

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

// chunk splits off the leading run of digits or of non-digits.
func chunk(s string) (string, string) {
	d, i := isDigit(s[0]), 1
	for i < len(s) && isDigit(s[i]) == d {
		i++
	}
	return s[:i], s[i:]
}

// naturalLess compares names with embedded numbers by value: "Fiber 2" < "Fiber 10".
func naturalLess(a, b string) bool {
	for a != "" && b != "" {
		ca, ra := chunk(a)
		cb, rb := chunk(b)
		if ca != cb {
			if isDigit(ca[0]) && isDigit(cb[0]) {
				na, nb := strings.TrimLeft(ca, "0"), strings.TrimLeft(cb, "0")
				if len(na) != len(nb) {
					return len(na) < len(nb)
				}
				if na != nb {
					return na < nb
				}
				return len(ca) < len(cb) // same value, fewer leading zeros first
			}
			return ca < cb
		}
		a, b = ra, rb
	}
	return len(a) < len(b)
}
