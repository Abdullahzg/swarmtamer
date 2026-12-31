// Package tax works out sales tax for a region and a product category.
// Money is always int64 cents. Rates are in basis points: 1 basis point is
// 0.01%, so 725 means 7.25%.
//
// The table of regions and the exact rules are in TASK.md.
package tax

import "errors"

// Errors returned by Rate, Tax and OrderTax. Compare with errors.Is.
var (
	// ErrUnknownRegion means the region is not in the table.
	ErrUnknownRegion = errors.New("tax: unknown region")
	// ErrNegativeAmount means an amount is below 0.
	ErrNegativeAmount = errors.New("tax: negative amount")
)

// Line is one line of an order: an amount of money in a product category.
type Line struct {
	Category string
	Amount   int64 // cents
}

// Rate returns the tax rate in basis points for category in region: 0 for an
// exempt category, the reduced rate for a reduced category, and the region's
// standard rate for every other category.
//
// Region and category are matched case-insensitively. An unknown region
// returns 0 and ErrUnknownRegion.
func Rate(region, category string) (int64, error) {
	// TODO: implement.
	return 0, nil
}

// Tax returns the tax in cents on amount cents for category in region:
// amount * rate / 10000, rounded half up to a whole cent.
//
// It returns 0 and ErrUnknownRegion for an unknown region (checked first),
// and 0 and ErrNegativeAmount for an amount below 0.
func Tax(region, category string, amount int64) (int64, error) {
	// TODO: implement.
	return 0, nil
}

// OrderTax returns the tax in cents for all the lines of one order in
// region. The tax of every line is worked out and rounded on its own, the
// way Tax does it, and the rounded values are added up.
//
// It returns 0 and ErrUnknownRegion for an unknown region (checked first,
// even when there are no lines), and 0 and ErrNegativeAmount if any line has
// an amount below 0. An order without lines has a tax of 0.
func OrderTax(region string, lines []Line) (int64, error) {
	// TODO: implement.
	return 0, nil
}
