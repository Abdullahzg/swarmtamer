# Task: tax

Implement `Rate`, `Tax` and `OrderTax` in `tax.go`: sales tax for a region and a product
category. Money is int64 cents. Rates are basis points (bp): 725 bp is 7.25%.
Edit only tax.go. Do not edit the test file.
Check with: go test ./tax/

| Region | Standard rate | Exempt categories (0 bp)      | Reduced categories             |
|--------|---------------|-------------------------------|--------------------------------|
| CA     | 725 bp        | groceries, medicine           | none                           |
| NY     | 888 bp        | groceries, medicine, clothing | none                           |
| OR     | 0 bp          | none                          | none                           |
| UK     | 2000 bp       | books, groceries              | energy 500 bp                  |
| DE     | 1900 bp       | none                          | books 700 bp, groceries 700 bp |

- Region and category are matched case-insensitively ("ca" is CA, "Books" is books) and are
  not trimmed. A region that is not in the table (including "") is ErrUnknownRegion.
- Rate(region, category) is 0 for an exempt category, the reduced rate for a reduced
  category, and the standard rate for every other category (including "" and unknown names).
- Tax(region, category, amount) = amount * rate / 10000, rounded half up to a whole cent
  with integer math: (amount * rate + 5000) / 10000. So 7.25% of 1000 (72.5) is 73.
- Tax checks the region first, then the amount: below 0 is ErrNegativeAmount, even at rate 0.
- OrderTax(region, lines) adds up Tax for every line, so each line is rounded on its own.
  It checks the region first, even with no lines. One bad line fails the whole order.
- On an error all three functions return 0. (The table is made up for this exercise.)
