// Package decimal 为公式与业务计算提供精确有理数运算。
package decimal

import (
	"encoding/json"
	"math/big"
	"strconv"
	"strings"
)

// Decimal 是适用于金额和精确数量的精确有理数。
type Decimal struct {
	r *big.Rat
}

// New 根据整数和标度创建 Decimal。
func New(i int64, scale int) Decimal {
	r := new(big.Rat).SetInt64(i)
	if scale > 0 {
		r.Quo(r, new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(scale)), nil)))
	}
	return Decimal{r: r}
}

// FromString 从字符串解析十进制数。
func FromString(s string) (Decimal, error) {
	r := new(big.Rat)
	if _, ok := r.SetString(s); !ok {
		return Decimal{}, strconv.ErrSyntax
	}
	return Decimal{r: r}, nil
}

// 有意不提供 FromFloat，以避免二进制浮点数。

// Add 返回 d + other。
func (d Decimal) Add(other Decimal) Decimal {
	return Decimal{r: new(big.Rat).Add(d.r, other.r)}
}

// Sub 返回 d - other。
func (d Decimal) Sub(other Decimal) Decimal {
	return Decimal{r: new(big.Rat).Sub(d.r, other.r)}
}

// Mul 返回 d * other。
func (d Decimal) Mul(other Decimal) Decimal {
	return Decimal{r: new(big.Rat).Mul(d.r, other.r)}
}

// Div 返回 d / other。除数为零时返回错误。
func (d Decimal) Div(other Decimal) (Decimal, error) {
	if other.r.Sign() == 0 {
		return Decimal{}, ErrDivideByZero
	}
	return Decimal{r: new(big.Rat).Quo(d.r, other.r)}, nil
}

// Neg 返回 -d。
func (d Decimal) Neg() Decimal {
	return Decimal{r: new(big.Rat).Neg(d.r)}
}

// Cmp 比较 d 与 other：d < other 返回 -1，相等返回 0，d > other 返回 1。
func (d Decimal) Cmp(other Decimal) int {
	return d.r.Cmp(other.r)
}

// Sign 返回 -1、0 或 1。
func (d Decimal) Sign() int {
	return d.r.Sign()
}

// IsZero 报告 d 是否为零。
func (d Decimal) IsZero() bool {
	return d.r.Sign() == 0
}

// String 返回精确的十进制表示。
func (d Decimal) String() string {
	return d.r.FloatString(10)
}

// FloatString 返回具有指定小数位数的字符串。
func (d Decimal) FloatString(prec int) string {
	return d.r.FloatString(prec)
}

// Rat 返回底层的 big.Rat。调用方不得修改它。
func (d Decimal) Rat() *big.Rat {
	return d.r
}

// MarshalJSON 在值具有有限小数展开时把十进制数编码为 JSON 数字，
// 否则编码为 JSON 字符串（精确有理数形式，如 "1/3"）。
// 编码为普通结构体会丢失该值，因为底层有理数未导出。
func (d Decimal) MarshalJSON() ([]byte, error) {
	if d.r == nil {
		return []byte("null"), nil
	}
	if s, ok := finiteDecimalString(d.r); ok {
		return []byte(s), nil
	}
	return json.Marshal(d.r.RatString())
}

// finiteDecimalString 在 r 的分母仅含质因子 2 和 5 时
// 返回其精确十进制表示。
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

// ErrDivideByZero 在除数为零时返回。
var ErrDivideByZero = strconv.ErrRange
