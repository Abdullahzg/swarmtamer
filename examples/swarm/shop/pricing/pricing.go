// Package pricing turns a cart subtotal into the total to pay by applying a
// quantity discount and an optional coupon. Money is always int64 cents.
//
// The exact rules (discount tiers, coupon table, rounding) are in TASK.md.
package pricing

import "errors"

// Errors returned by Price. Compare with errors.Is.
var (
	// ErrInvalidInput means the subtotal or the item count is negative.
	ErrInvalidInput = errors.New("pricing: negative subtotal or item count")
	// ErrUnknownCoupon means the coupon code is not in the coupon table.
	ErrUnknownCoupon = errors.New("pricing: unknown coupon code")
	// ErrMinimumNotMet means the subtotal is below the coupon's minimum.
	ErrMinimumNotMet = errors.New("pricing: subtotal is below the coupon minimum")
)

// Breakdown is the result of pricing an order. All amounts are cents.
type Breakdown struct {
	Subtotal         int64 // the subtotal passed to Price
	QuantityDiscount int64 // taken off because of the number of items
	CouponDiscount   int64 // taken off by the coupon, 0 without a coupon
	Total            int64 // Subtotal - QuantityDiscount - CouponDiscount, never below 0
}

// Price returns the breakdown for an order of items units that costs
// subtotal cents, with an optional coupon code ("" means no coupon).
//
// The quantity discount is taken first; the coupon then applies to what is
// left. Percentages are rounded half up to a whole cent. On an error Price
// returns the zero Breakdown and ErrInvalidInput, ErrUnknownCoupon or
// ErrMinimumNotMet, checked in that order. The tiers and the coupon table are
// in TASK.md.
func Price(subtotal int64, items int, coupon string) (Breakdown, error) {
	// TODO: implement.
	return Breakdown{}, nil
}
