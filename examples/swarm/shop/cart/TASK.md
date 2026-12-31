# Task: cart

Implement the shopping cart in `cart.go`. Money is int64 cents.
Edit only cart.go. Do not edit the test file.
Check with: go test ./cart/

Rules:
- Every method first trims the spaces around the SKU (strings.TrimSpace). SKUs are
  case-sensitive.
- Add(sku, quantity, unitPrice) checks in this order and returns the first error that applies:
  empty SKU -> ErrEmptySKU; quantity below 1 -> ErrBadQuantity; unitPrice below 0 ->
  ErrNegativePrice. A unit price of 0 is allowed.
- Adding a SKU that is already in the cart adds to its quantity and replaces its unit price
  with the new one.
- SetQuantity(sku, quantity) replaces the quantity. Quantity below 1 -> ErrBadQuantity
  (checked first); SKU not in the cart (an empty SKU never is) -> ErrNotFound.
- Remove(sku) deletes the line. SKU not in the cart -> ErrNotFound. A removed SKU can be
  added again later and starts fresh.
- A call that returns an error changes nothing.
- Lines() returns a new slice sorted by SKU in plain byte order (Go's < on strings, so "Zest"
  comes before "apple"). Changing the returned slice must not change the cart. An empty cart
  returns an empty slice (nil is fine).
- Subtotal() is the sum of Quantity * UnitPrice over all lines, 0 for an empty cart. It can
  be larger than 32 bits, so multiply as int64.
