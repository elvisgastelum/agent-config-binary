package statusline

import (
	"math/big"
	"runtime"
	"strings"
	"unicode/utf8"
)

// longDouble is the C long double bash's printf parses floating-point arguments into
// (strtold): its mantissa width in bits and the largest big.Float exponent (mantissa in
// [0.5, 1)) it holds.
type longDouble struct {
	prec   uint
	maxExp int
}

var (
	x87Extended = longDouble{prec: 64, maxExp: 16384}
	ieeeQuad    = longDouble{prec: 113, maxExp: 16384}
	ieeeDouble  = longDouble{prec: 53, maxExp: 1024}
)

// hostLongDouble is the long double of the bash a status line runs under on this platform.
var hostLongDouble = longDoubleFor(runtime.GOOS, runtime.GOARCH)

// longDoubleFor is the long double of goos/goarch: x87 extended on x86 (and on Windows,
// where Git Bash is an x86-64 build), plain double on macOS arm64 and 32-bit arm, IEEE
// quad on the other 64-bit Linux architectures (arm64, riscv64, s390x).
func longDoubleFor(goos, goarch string) longDouble {
	switch {
	case goarch == "amd64" || goarch == "386" || goos == "windows":
		return x87Extended
	case goos == "darwin" || goos == "ios" || goarch == "arm" || strings.HasPrefix(goarch, "mips"):
		return ieeeDouble
	}
	return ieeeQuad
}

// roundPercent is bash's `printf '%.0f' "$arg"` output on this platform.
func roundPercent(arg string) string { return formatRound(arg, hostLongDouble) }

// formatRound is bash's `printf '%.0f' "$arg"` output with long double ld: arg parsed like
// strtold (the longest valid prefix, so "12abc" prints 12 and "abc" prints 0, as bash does
// after its "invalid number" warning), rounded to ld, then printed to no decimals, ties to
// even.
func formatRound(arg string, ld longDouble) string {
	// A leading quote makes the argument the code point of the next character.
	if arg != "" && (arg[0] == '\'' || arg[0] == '"') {
		rest := arg[1:]
		if rest == "" {
			return "0"
		}
		r, size := utf8.DecodeRuneInString(rest)
		if r == utf8.RuneError && size <= 1 {
			r = rune(rest[0])
		}
		return big.NewInt(int64(r)).String()
	}
	s := strings.TrimLeft(arg, " \t\n\v\f\r")
	neg := false
	if s != "" && (s[0] == '+' || s[0] == '-') {
		neg = s[0] == '-'
		s = s[1:]
	}
	sign := ""
	if neg {
		sign = "-"
	}
	lower := strings.ToLower(s)
	switch {
	case strings.HasPrefix(lower, "inf"):
		return sign + "inf"
	case strings.HasPrefix(lower, "nan"):
		return sign + "nan"
	}
	f := parseHex(s, ld.prec)
	if f == nil {
		f = parseDecimal(s, ld.prec)
	}
	if f == nil {
		// No number: strtold converts nothing, sign included.
		return "0"
	}
	if f.IsInf() || (f.Sign() != 0 && f.MantExp(nil) > ld.maxExp) {
		return sign + "inf"
	}
	if neg {
		f.Neg(f)
		if f.Sign() == 0 {
			return "-0"
		}
	}
	return f.Text('f', 0)
}

// parseDecimal parses the longest decimal floating-point prefix of s, or returns nil when
// s has none.
func parseDecimal(s string, prec uint) *big.Float {
	i := 0
	var digits strings.Builder
	frac := 0
	for i < len(s) && isDigit(s[i]) {
		digits.WriteByte(s[i])
		i++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && isDigit(s[i]) {
			digits.WriteByte(s[i])
			frac++
			i++
		}
	}
	if digits.Len() == 0 {
		return nil
	}
	exp := 0
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		expNeg := false
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			expNeg = s[j] == '-'
			j++
		}
		k := j
		for k < len(s) && isDigit(s[k]) {
			if exp < 1_000_000 {
				exp = exp*10 + int(s[k]-'0')
			}
			k++
		}
		if k > j && expNeg {
			exp = -exp
		}
	}
	sig := strings.TrimLeft(digits.String(), "0")
	if sig == "" {
		return new(big.Float)
	}
	exp -= frac
	// Far past the long double range the value is infinite (overflow) or zero (underflow);
	// near it, the exact value is rounded and checked below.
	switch magnitude := len(sig) + exp; {
	case magnitude > 5000:
		return new(big.Float).SetInf(false)
	case magnitude < -5000:
		return new(big.Float)
	}
	r, _ := new(big.Rat).SetString(sig)
	pow := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(abs(exp))), nil)
	if exp >= 0 {
		r.Mul(r, new(big.Rat).SetInt(pow))
	} else {
		r.Quo(r, new(big.Rat).SetInt(pow))
	}
	return new(big.Float).SetPrec(prec).SetRat(r)
}

// parseHex parses the longest hexadecimal floating-point prefix of s ("0x1A", "0x1.8p3"),
// or returns nil when s has none.
func parseHex(s string, prec uint) *big.Float {
	if len(s) < 3 || s[0] != '0' || (s[1] != 'x' && s[1] != 'X') {
		return nil
	}
	i := 2
	mant := new(big.Int)
	digits, frac := 0, 0
	seenPoint := false
	for i < len(s) {
		c := s[i]
		if c == '.' && !seenPoint {
			seenPoint = true
			i++
			continue
		}
		d, ok := hexDigit(c)
		if !ok {
			break
		}
		mant.Lsh(mant, 4).Or(mant, big.NewInt(int64(d)))
		digits++
		if seenPoint {
			frac++
		}
		i++
	}
	if digits == 0 {
		return nil
	}
	exp := -4 * frac
	if i < len(s) && (s[i] == 'p' || s[i] == 'P') {
		j := i + 1
		expNeg := false
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			expNeg = s[j] == '-'
			j++
		}
		e, k := 0, j
		for k < len(s) && isDigit(s[k]) {
			if e < 1_000_000 {
				e = e*10 + int(s[k]-'0')
			}
			k++
		}
		if k > j {
			if expNeg {
				e = -e
			}
			exp += e
		}
	}
	f := new(big.Float).SetPrec(prec).SetInt(mant)
	if f.Sign() == 0 {
		return f
	}
	if f.MantExp(nil)+exp > 20000 {
		return new(big.Float).SetInf(false)
	}
	if f.MantExp(nil)+exp < -20000 {
		return new(big.Float)
	}
	return f.SetMantExp(f, exp)
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func hexDigit(c byte) (int, bool) {
	switch {
	case isDigit(c):
		return int(c - '0'), true
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10, true
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10, true
	}
	return 0, false
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
