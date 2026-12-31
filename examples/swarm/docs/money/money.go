// Package money does exact arithmetic on amounts of money. An amount is held
// as a whole number of cents, so no floating point is involved.
package money

import (
	"errors"
	"fmt"
	"strings"
)

// Cents is an amount of money in whole cents. It may be negative.
type Cents int64

// ErrSyntax is the error of Parse for text that is not an amount.
var ErrSyntax = errors.New("money: invalid amount")

// ErrNegativeQuantity is the error of Times for a quantity below zero.
var ErrNegativeQuantity = errors.New("money: negative quantity")

// Parse reads an amount such as "12.50", "12.5", "12" or "-0.05". The text
// is an optional minus sign, one or more digits and, optionally, a dot
// followed by one or two digits. For any other text the error wraps
// ErrSyntax.
func Parse(s string) (Cents, error) {
	rest := strings.TrimPrefix(s, "-")
	whole, frac, hasDot := strings.Cut(rest, ".")
	if !allDigits(whole) || hasDot && (!allDigits(frac) || len(frac) > 2) {
		return 0, fmt.Errorf("%w: %q", ErrSyntax, s)
	}
	var c Cents
	for _, d := range whole + (frac + "00")[:2] {
		c = c*10 + Cents(d-'0')
	}
	if rest != s {
		c = -c
	}
	return c, nil
}

// allDigits reports whether s is one or more ASCII digits.
func allDigits(s string) bool {
	for _, d := range s {
		if d < '0' || d > '9' {
			return false
		}
	}
	return s != ""
}

// String formats the amount with two decimals and no currency sign, such as
// "12.50", "0.05" or "-3.25". Parse reads the result back.
func (c Cents) String() string {
	sign, n := "", int64(c)
	if n < 0 {
		sign, n = "-", -n
	}
	return fmt.Sprintf("%s%d.%02d", sign, n/100, n%100)
}

// Add returns the sum of c and d.
func (c Cents) Add(d Cents) Cents {
	return c + d
}

// Times returns c multiplied by a quantity, such as a unit price times a
// number of items. A quantity below zero gives ErrNegativeQuantity.
func (c Cents) Times(qty int) (Cents, error) {
	if qty < 0 {
		return 0, ErrNegativeQuantity
	}
	return c * Cents(qty), nil
}

// Percent returns p percent of c, rounded to the nearest cent. Exactly half
// a cent is rounded away from zero: 15 percent of 0.30 is 0.05 (from 4.5
// cents) and 15 percent of -0.30 is -0.05.
func (c Cents) Percent(p int) Cents {
	n := int64(c) * int64(p)
	q, r := n/100, n%100
	switch {
	case r >= 50:
		q++
	case r <= -50:
		q--
	}
	return Cents(q)
}
