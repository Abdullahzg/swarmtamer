// Package cart is a shopping cart: lines of products, each with a quantity
// and a unit price. Money is always int64 cents.
//
// The exact rules are in TASK.md.
package cart

import "errors"

// Errors returned by Cart methods. Compare with errors.Is.
var (
	// ErrEmptySKU means the SKU is empty after trimming spaces.
	ErrEmptySKU = errors.New("cart: empty sku")
	// ErrBadQuantity means a quantity is below 1.
	ErrBadQuantity = errors.New("cart: quantity must be at least 1")
	// ErrNegativePrice means a unit price is below 0.
	ErrNegativePrice = errors.New("cart: negative unit price")
	// ErrNotFound means the SKU is not in the cart.
	ErrNotFound = errors.New("cart: sku not in cart")
)

// Line is one product in the cart.
type Line struct {
	SKU       string // product code, without surrounding spaces
	Quantity  int    // number of units, always 1 or more
	UnitPrice int64  // price of one unit in cents, never negative
}

// Cart is a shopping cart. Create one with New. A Cart is not safe for
// concurrent use.
type Cart struct {
	// TODO: add the fields you need.
}

// New returns an empty cart.
func New() *Cart {
	// TODO: implement.
	return &Cart{}
}

// Add puts quantity units of sku into the cart at unitPrice cents each.
//
// The SKU is trimmed of surrounding spaces first. Add returns ErrEmptySKU for
// an empty SKU, ErrBadQuantity for a quantity below 1 and ErrNegativePrice
// for a unit price below 0, checked in that order. A failed Add changes
// nothing. If the SKU is already in the cart, quantity is added to its line
// and the line's unit price becomes unitPrice.
func (c *Cart) Add(sku string, quantity int, unitPrice int64) error {
	// TODO: implement.
	return nil
}

// SetQuantity replaces the quantity of the line for sku.
//
// It returns ErrBadQuantity for a quantity below 1 (checked first) and
// ErrNotFound if the SKU, after trimming, is not in the cart. A failed call
// changes nothing.
func (c *Cart) SetQuantity(sku string, quantity int) error {
	// TODO: implement.
	return nil
}

// Remove deletes the line for sku. It returns ErrNotFound if the SKU, after
// trimming, is not in the cart.
func (c *Cart) Remove(sku string) error {
	// TODO: implement.
	return nil
}

// Lines returns a copy of the cart's lines sorted by SKU in byte order
// (Go's < on strings). Changing the returned slice does not change the cart.
// An empty cart returns an empty slice.
func (c *Cart) Lines() []Line {
	// TODO: implement.
	return nil
}

// Subtotal returns the sum of Quantity * UnitPrice over all lines, in cents.
// An empty cart has a subtotal of 0.
func (c *Cart) Subtotal() int64 {
	// TODO: implement.
	return 0
}
