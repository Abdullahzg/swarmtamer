# Task: shipping

Implement `GetQuote` in `shipping.go`: a price in cents and a delivery time in days for a
parcel, from its weight in grams, its zone and an express flag.
Edit only shipping.go. Do not edit the test file.
Check with: go test ./shipping/

Base price by weight (each upper limit is inclusive): 1-500 g: 400; 501-2000 g: 700;
2001-5000 g: 1200; 5001-10000 g: 2000; 10001-30000 g: 3500.

| Zone          | Zone price             | Days | Days with express |
|---------------|------------------------|------|-------------------|
| local         | base price             | 2    | 1                 |
| national      | base price * 150 / 100 | 4    | 2                 |
| international | base price * 325 / 100 | 10   | 4                 |

Without express the price is the zone price. Express adds a surcharge of 40% of the zone
price, but at least 300 cents, and uses the express days. Example: 500 g local express is
400 + max(160, 300) = 700 cents in 1 day. All prices are whole cents; nothing is rounded.

Errors, checked in this order (an error returns the zero Quote):
1. weight below 1 -> ErrBadWeight
2. weight above 30000 (MaxWeight) -> ErrTooHeavy
3. zone not exactly "local", "national" or "international" ("Local", "" are unknown) -> ErrUnknownZone
4. zone "international" and weight above 20000 (MaxInternationalWeight) -> ErrTooHeavy
