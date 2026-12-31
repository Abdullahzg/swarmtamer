// Package shipping quotes a price and a delivery time for a parcel from its
// weight, its destination zone and whether it goes express. Money is always
// int64 cents.
//
// The price tables and the exact rules are in TASK.md.
package shipping

import "errors"

const (
	// MaxWeight is the heaviest parcel that can be shipped, in grams.
	MaxWeight = 30000
	// MaxInternationalWeight is the heaviest parcel that can be shipped to
	// the "international" zone, in grams.
	MaxInternationalWeight = 20000
)

// Errors returned by GetQuote. Compare with errors.Is.
var (
	// ErrBadWeight means the weight is below 1 gram.
	ErrBadWeight = errors.New("shipping: weight must be at least 1 gram")
	// ErrTooHeavy means the parcel is over MaxWeight, or over
	// MaxInternationalWeight for the "international" zone.
	ErrTooHeavy = errors.New("shipping: parcel is over the maximum weight")
	// ErrUnknownZone means the zone is not "local", "national" or
	// "international".
	ErrUnknownZone = errors.New("shipping: unknown zone")
)

// Quote is the answer for one parcel.
type Quote struct {
	Price int64 // total price in cents
	Days  int   // delivery time in days
}

// GetQuote returns the price and the delivery time for a parcel of weight
// grams sent to zone, which must be exactly "local", "national" or
// "international".
//
// The price is the base price of the parcel's weight tier scaled by the zone;
// express adds a surcharge and shortens the delivery time. On an error
// GetQuote returns the zero Quote and ErrBadWeight, ErrTooHeavy or
// ErrUnknownZone; TASK.md gives the tables and the order of the checks.
func GetQuote(weight int, zone string, express bool) (Quote, error) {
	// TODO: implement.
	return Quote{}, nil
}
