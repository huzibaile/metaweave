// Package decimal provides exact rational arithmetic for formula and business calculations.
package decimal

import (
	"math/big"
	"strconv"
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

// ErrDivideByZero is returned when dividing by zero.
var ErrDivideByZero = strconv.ErrRange
