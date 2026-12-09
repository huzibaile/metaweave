// Package decimal provides exact rational arithmetic for formula and business calculations.
package decimal

import (
	"encoding/json"
	"math/big"
	"strconv"
	"strings"
)

// Decimal is an exact rational number suitable for money and precise quantities.
type Decimal struct {
	r *big.Rat
}

// New creates a Decimal from an integer and scale.
func New(i int64, scale int) Decimal {
	r := new(big.Rat).SetInt64(i)
	if scale > 0 {
		r.Quo(r, new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(scale)), nil)))
	}
	return Decimal{r: r}
}

// FromString parses a decimal from a string.
func FromString(s string) (Decimal, error) {
	r := new(big.Rat)
	if _, ok := r.SetString(s); !ok {
		return Decimal{}, strconv.ErrSyntax
	}
	return Decimal{r: r}, nil
}

// FromFloat is intentionally not provided to avoid binary floating point.

// Add returns d + other.
func (d Decimal) Add(other Decimal) Decimal {
	return Decimal{r: new(big.Rat).Add(d.r, other.r)}
}

// Sub returns d - other.
func (d Decimal) Sub(other Decimal) Decimal {
	return Decimal{r: new(big.Rat).Sub(d.r, other.r)}
}

// Mul returns d * other.
func (d Decimal) Mul(other Decimal) Decimal {
	return Decimal{r: new(big.Rat).Mul(d.r, other.r)}
}

// Div returns d / other. Division by zero returns an error.
func (d Decimal) Div(other Decimal) (Decimal, error) {
	if other.r.Sign() == 0 {
		return Decimal{}, ErrDivideByZero
	}
	return Decimal{r: new(big.Rat).Quo(d.r, other.r)}, nil
}

// Neg returns -d.
func (d Decimal) Neg() Decimal {
	return Decimal{r: new(big.Rat).Neg(d.r)}
}

// Cmp compares d and other: -1 if d < other, 0 if equal, 1 if d > other.
func (d Decimal) Cmp(other Decimal) int {
	return d.r.Cmp(other.r)
}

// Sign returns -1, 0, or 1.
func (d Decimal) Sign() int {
	return d.r.Sign()
}

// IsZero reports whether d is zero.
func (d Decimal) IsZero() bool {
	return d.r.Sign() == 0
}

// String returns the exact decimal representation.
func (d Decimal) String() string {
	return d.r.FloatString(10)
}

// FloatString returns a string with the requested number of fractional digits.
func (d Decimal) FloatString(prec int) string {
	return d.r.FloatString(prec)
}

// Rat returns the underlying big.Rat. Callers must not modify it.
func (d Decimal) Rat() *big.Rat {
	return d.r
}

// MarshalJSON encodes a decimal as a JSON number when the value has a finite
// decimal expansion, and as a JSON string (the exact rational form, such as
// "1/3") otherwise. Encoding as a plain struct would drop the value, because
// the underlying rational is unexported.
func (d Decimal) MarshalJSON() ([]byte, error) {
	if d.r == nil {
		return []byte("null"), nil
	}
	if s, ok := finiteDecimalString(d.r); ok {
		return []byte(s), nil
	}
	return json.Marshal(d.r.RatString())
}

// finiteDecimalString returns the exact decimal representation of r when its
// denominator only has the prime factors 2 and 5.
func finiteDecimalString(r *big.Rat) (string, bool) {
	den := new(big.Int).Set(r.Denom())
	two := big.NewInt(2)
	five := big.NewInt(5)
	mod := new(big.Int)

	twos := 0
	for mod.Mod(den, two).Sign() == 0 {
		den.Div(den, two)
		twos++
	}
	fives := 0
	for mod.Mod(den, five).Sign() == 0 {
		den.Div(den, five)
		fives++
	}
	if den.Cmp(big.NewInt(1)) != 0 {
		return "", false
	}

	scale := twos
	if fives > scale {
		scale = fives
	}
	pow := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(scale)), nil)
	scaled := new(big.Int).Mul(r.Num(), pow)
	scaled.Quo(scaled, r.Denom())

	negative := scaled.Sign() < 0
	if negative {
		scaled.Neg(scaled)
	}
	digits := scaled.String()
	if scale > 0 {
		if len(digits) <= scale {
			digits = strings.Repeat("0", scale-len(digits)+1) + digits
		}
		digits = digits[:len(digits)-scale] + "." + digits[len(digits)-scale:]
		digits = strings.TrimRight(digits, "0")
		digits = strings.TrimRight(digits, ".")
	}
	if negative {
		digits = "-" + digits
	}
	return digits, true
}

// ErrDivideByZero is returned when dividing by zero.
var ErrDivideByZero = strconv.ErrRange
