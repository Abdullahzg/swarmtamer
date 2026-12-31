# Task: CSV expense report

Implement `Summarize` and `Report.Format` in `report/report.go` (standard library only). Keep the types and `LineError` as they are.

`Summarize(r io.Reader) (Report, error)`:
- The input is CSV as `encoding/csv` reads it: a field may be quoted and then hold a comma (`"Food, drink"`). Empty lines are skipped, but they still count when lines are numbered. No field holds a line break. The last line may lack its `\n`.
- Line 1 must be the header: exactly the three fields `date`, `category`, `amount`, in lower case and in this order.
- Every later line is a data row with exactly three fields. The date is not checked. Fields are not trimmed.
- An amount is an optional `-`, then one or more digits, then optionally a `.` followed by one or two digits. Turn it into cents without floating point: `12` is 1200, `12.5` is 1250, `12.50` is 1250, `0.05` is 5, `-0.50` is -50. Everything else is a bad amount: an empty field, `abc`, `1.234`, `1.`, `.5`, `+5`, `-`, `--1`, `1.-5`, `1e3`, `$5`, and the quoted field `"1,50"`.
- A wrong header (also empty input), a row without exactly three fields, or a bad amount: return a `*LineError` whose `Line` is the number of that line, counted from 1 (the header is line 1). The tests find it with `errors.As`; `Msg` is up to you.
- Otherwise the report has one `Category` per distinct category name (names are case-sensitive) with `Total`, the sum of its amounts in cents, and `Count`, the number of its rows. `Categories` is sorted by `Total`, largest first; equal totals are sorted by `Name` ascending (plain string `<`). `Report.Total` is the sum of all amounts and `Report.Rows` the number of data rows. A header without rows gives an empty report and no error.

`Format() string` returns a table: a header line, one line per category in the order of `Categories`, and a TOTAL line. For food (4550 cents, 3 rows) and transport (-125 cents, 2 rows) it is, without the indentation shown here:

    CATEGORY   COUNT  TOTAL
    food           3  45.50
    transport      2  -1.25
    TOTAL          5  44.25

- The first column is the name, padded with spaces on the right. The second is the count and the third the total, both padded with spaces on the left. The header cells are `CATEGORY`, `COUNT`, `TOTAL`. The cells of the last line are `TOTAL`, `Rows`, `Total`.
- A total is printed as dollars, a dot and two digits of cents, with a `-` in front when negative and no thousands separators: 5 is `0.05`, -50 is `-0.50`, 12345678 is `123456.78`.
- Each column is as wide as its longest cell, the header cell and the last line included. Two spaces separate the columns. Every line ends with `\n`.

Check with: go test ./report/
Edit only report/report.go. Do not edit the test file.
