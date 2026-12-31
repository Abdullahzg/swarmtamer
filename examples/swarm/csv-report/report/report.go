// Package report summarizes a CSV file of expenses by category. The rules and
// the exact table format are in TASK.md.
package report

import (
	"fmt"
	"io"
)

// Category is the summary of one category.
type Category struct {
	Name  string
	Total int64 // sum of the amounts, in cents
	Count int   // number of rows
}

// Report is the summary of a whole file.
type Report struct {
	Categories []Category // sorted by Total descending, then by Name ascending
	Total      int64      // sum of all amounts, in cents
	Rows       int        // number of data rows
}

// LineError reports a problem on one line of the input. Lines are numbered
// from 1, so the header is line 1.
type LineError struct {
	Line int
	Msg  string
}

func (e *LineError) Error() string {
	return fmt.Sprintf("line %d: %s", e.Line, e.Msg)
}

// Summarize reads CSV with the header date,category,amount from r and adds
// the amounts up per category. A wrong header, a row without exactly three
// fields and a bad amount give a *LineError.
func Summarize(r io.Reader) (Report, error) {
	// TODO: implement.
	return Report{}, nil
}

// Format returns the report as an aligned text table: a header line, one
// line per category and a TOTAL line.
func (r Report) Format() string {
	// TODO: implement.
	return ""
}
