package cost

import (
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// Decimal exposes the exact rational used in comparisons. JSON represents
// terminating decimals exactly and repeating decimals in scientific notation
// rounded to 34 significant decimal digits (ties away from zero).
type Decimal struct {
	*big.Rat
}

func (d Decimal) MarshalJSON() ([]byte, error) {
	if d.Rat == nil {
		return []byte("null"), nil
	}
	var den, quotient, remainder big.Int
	twos := d.Denom().TrailingZeroBits()
	den.Rsh(d.Denom(), twos)
	five := big.NewInt(5)
	fives := 0
	for {
		quotient.QuoRem(&den, five, &remainder)
		if remainder.Sign() != 0 {
			break
		}
		fives++
		den.Set(&quotient)
	}
	if den.Cmp(big.NewInt(1)) == 0 {
		return []byte(d.FloatString(max(int(twos), fives))), nil
	}
	return []byte(repeatingDecimal(d.Rat)), nil
}

func repeatingDecimal(r *big.Rat) string {
	// Locate the decimal point with integers so rounding cannot underflow or
	// lose precision when the first nonzero digit is far from the point.
	n := new(big.Int).Abs(r.Num())
	d := new(big.Int).Set(r.Denom())
	exponent := len(n.String()) - len(d.String())
	if exponent >= 0 {
		d.Mul(d, pow10(exponent))
	} else {
		n.Mul(n, pow10(-exponent))
	}
	if n.Cmp(d) < 0 {
		exponent--
		n.Mul(n, big.NewInt(10))
	}
	const places = 33
	scaled := new(big.Rat).SetFrac(n, d)
	if r.Sign() < 0 {
		scaled.Neg(scaled)
	}
	mantissa := scaled.FloatString(places)
	if strings.HasPrefix(mantissa, "10.") || strings.HasPrefix(mantissa, "-10.") {
		// Carry from rounding advances the point.
		exponent++
		mantissa = strings.Replace(mantissa, "10.", "1.", 1)
	}
	return mantissa + "e" + strconv.Itoa(exponent)
}

func pow10(exponent int) *big.Int {
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(exponent)), nil)
}

var decimalLiteral = regexp.MustCompile("^-?(0|[1-9][0-9]*)(\\.[0-9]+)?([eE][+-]?[0-9]+)?$")

func nonnegativeDecimal(value string) (*big.Rat, bool) {
	// Typed callers can bypass Decode. Bound work before handing an exponent
	// to big.Rat, and reject rational or nondecimal spellings.
	const limit = 1024 // Matches the input limit documented by schema.Decode.
	if len(value) > limit || !decimalLiteral.MatchString(value) {
		return nil, false
	}
	if i := strings.IndexAny(value, "eE"); i >= 0 {
		exp, err := strconv.ParseInt(value[i+1:], 10, 32)
		if err != nil || exp < -limit || exp > limit {
			return nil, false
		}
	}
	r, ok := new(big.Rat).SetString(value)
	return r, ok && r.Sign() >= 0
}
