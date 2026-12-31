// Package inventory keeps stock levels that are safe for concurrent use.
//
// Every SKU has a number of units on hand and a number of those units that
// are reserved for orders. Available = on hand - reserved.
//
// The exact rules are in TASK.md.
package inventory

import "errors"

// Errors returned by Inventory methods. Compare with errors.Is.
var (
	// ErrBadQuantity means a quantity below 1, or a stock level below 0.
	ErrBadQuantity = errors.New("inventory: bad quantity")
	// ErrUnknownSKU means the SKU was never given to SetStock.
	ErrUnknownSKU = errors.New("inventory: unknown sku")
	// ErrInsufficient means there are not enough units: a Reserve for more
	// than is available, or a SetStock below the reserved count.
	ErrInsufficient = errors.New("inventory: insufficient stock")
	// ErrNotReserved means a Release or Commit for more units than are
	// reserved.
	ErrNotReserved = errors.New("inventory: not that many units reserved")
)

// Inventory holds the stock of many SKUs. Create one with New. All methods
// are safe to call from many goroutines at the same time.
type Inventory struct {
	// TODO: add the fields you need.
}

// New returns an empty inventory.
func New() *Inventory {
	// TODO: implement.
	return &Inventory{}
}

// SetStock sets the number of units on hand for sku, creating the SKU if it
// is new. Reservations are kept.
//
// It returns ErrBadQuantity if onHand is below 0 and ErrInsufficient if
// onHand is below the SKU's reserved count. A failed call changes nothing.
func (inv *Inventory) SetStock(sku string, onHand int) error {
	// TODO: implement.
	return nil
}

// Reserve sets aside qty available units of sku for an order.
//
// It returns ErrBadQuantity if qty is below 1, ErrUnknownSKU if the SKU is
// unknown and ErrInsufficient if qty is more than Available(sku), checked in
// that order. A failed call changes nothing.
func (inv *Inventory) Reserve(sku string, qty int) error {
	// TODO: implement.
	return nil
}

// Release gives qty reserved units of sku back, so they are available again.
//
// It returns ErrBadQuantity if qty is below 1, ErrUnknownSKU if the SKU is
// unknown and ErrNotReserved if qty is more than Reserved(sku), checked in
// that order. A failed call changes nothing.
func (inv *Inventory) Release(sku string, qty int) error {
	// TODO: implement.
	return nil
}

// Commit ships qty reserved units of sku: they stop being reserved and leave
// the units on hand, so Available(sku) does not change.
//
// It returns ErrBadQuantity if qty is below 1, ErrUnknownSKU if the SKU is
// unknown and ErrNotReserved if qty is more than Reserved(sku), checked in
// that order. A failed call changes nothing.
func (inv *Inventory) Commit(sku string, qty int) error {
	// TODO: implement.
	return nil
}

// Available returns the units of sku that can still be reserved: on hand
// minus reserved. It returns 0 for an unknown SKU.
func (inv *Inventory) Available(sku string) int {
	// TODO: implement.
	return 0
}

// Reserved returns the units of sku that are reserved. It returns 0 for an
// unknown SKU.
func (inv *Inventory) Reserved(sku string) int {
	// TODO: implement.
	return 0
}
