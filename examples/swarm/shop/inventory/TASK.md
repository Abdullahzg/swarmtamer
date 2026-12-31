# Task: inventory

Implement the stock keeper in `inventory.go`. Every SKU has a number of units on hand and a
number of those units that are reserved. Available = on hand - reserved.
Edit only inventory.go. Do not edit the test file.
Check with: go test ./inventory/

Rules:
- All methods must be safe to call from many goroutines at the same time (use a sync.Mutex
  or similar). A check and the change that follows it must be one atomic step: two
  goroutines must never both get the last unit. The tests run without the race detector.
- SetStock(sku, onHand) sets the units on hand. It creates the SKU if it is new and keeps
  the reservations of an existing SKU. onHand below 0 -> ErrBadQuantity; onHand below the
  SKU's reserved count -> ErrInsufficient. An onHand of 0 is allowed.
- Reserve(sku, qty): reserved goes up by qty. qty above Available -> ErrInsufficient.
- Release(sku, qty): reserved goes down by qty, so the units are available again.
  qty above reserved -> ErrNotReserved.
- Commit(sku, qty): the reserved units leave the shop: reserved and on hand both go down by
  qty, so Available does not change. qty above reserved -> ErrNotReserved.
- Reserve, Release and Commit check in this order: qty below 1 -> ErrBadQuantity; a SKU that
  was never given to SetStock -> ErrUnknownSKU; then the rule above.
- A call that returns an error changes nothing.
- Available(sku) and Reserved(sku) return 0 for an unknown SKU.
- SKUs are used exactly as given: no trimming, case-sensitive.
