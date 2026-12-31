# Task: pricing

Implement `Price` in `pricing.go`: it turns a subtotal into the total to pay. Money is
int64 cents. Edit only pricing.go. Do not edit the test file.
Check with: go test ./pricing/

Rules, applied in this order:
1. A negative subtotal or a negative item count is ErrInvalidInput.
2. Quantity discount by number of items: 0-9 items 0%, 10-49 items 5%, 50-99 items 10%,
   100 or more items 15%. QuantityDiscount is that percent of the subtotal.
3. Coupon. The code is trimmed of spaces and is case-insensitive (" save10 " is SAVE10).
   An empty code means no coupon. A code that is not in this table is ErrUnknownCoupon.
   - SAVE10: 10% off, minimum subtotal 2000
   - SAVE20: 20% off, minimum subtotal 10000
   - TAKE5: 500 cents off, no minimum
   - TAKE25: 2500 cents off, minimum subtotal 7500
   The minimum is compared with the subtotal passed in (before the quantity discount):
   below the minimum is ErrMinimumNotMet, exactly the minimum is fine.
   A percent coupon takes its percent of (subtotal - QuantityDiscount). A fixed coupon takes
   its amount, but never more than (subtotal - QuantityDiscount), so Total is never below 0.
4. Total = Subtotal - QuantityDiscount - CouponDiscount. Subtotal is the value passed in.

Rounding: every percentage is rounded half up to a whole cent with integer math:
(amount * percent + 50) / 100. So 5% of 1010 (50.5) is 51 and 5% of 1009 (50.45) is 50.
An error returns the zero Breakdown.
