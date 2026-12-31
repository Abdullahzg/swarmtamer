package report

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

const header = "date,category,amount\n"

// march is the input used by more than one test.
const march = header +
	"2024-03-01,food,12.50\n" +
	"2024-03-01,transport,2.75\n" +
	"2024-03-02,food,8\n" +
	"2024-03-02,rent,650.00\n" +
	"2024-03-03,transport,2.75\n" +
	"2024-03-04,books,5.5\n" +
	"2024-03-05,cafe,5.50\n"

func summarize(t *testing.T, in string) Report {
	t.Helper()
	rep, err := Summarize(strings.NewReader(in))
	if err != nil {
		t.Fatalf("Summarize returned an error: %v\ninput:\n%s", err, in)
	}
	return rep
}

// wantReport compares two reports; a nil and an empty Categories are equal.
func wantReport(t *testing.T, got, want Report) {
	t.Helper()
	same := got.Total == want.Total && got.Rows == want.Rows && len(got.Categories) == len(want.Categories)
	if same && len(want.Categories) > 0 {
		same = reflect.DeepEqual(got.Categories, want.Categories)
	}
	if !same {
		t.Errorf("report\n got: %+v\nwant: %+v", got, want)
	}
}

func TestSummarizeGroupsAndSorts(t *testing.T) {
	want := Report{
		Categories: []Category{
			{Name: "rent", Total: 65000, Count: 1},
			{Name: "food", Total: 2050, Count: 2},
			{Name: "books", Total: 550, Count: 1},
			{Name: "cafe", Total: 550, Count: 1},
			{Name: "transport", Total: 550, Count: 2},
		},
		Total: 68700,
		Rows:  7,
	}
	wantReport(t, summarize(t, march), want)
}

func TestSummarizeNegativeTotals(t *testing.T) {
	in := header +
		"2024-04-01,refunds,-20.00\n" +
		"2024-04-02,food,5.00\n" +
		"2024-04-03,fees,0.00\n" +
		"2024-04-04,refunds,-1.50\n"
	want := Report{
		Categories: []Category{
			{Name: "food", Total: 500, Count: 1},
			{Name: "fees", Total: 0, Count: 1},
			{Name: "refunds", Total: -2150, Count: 2},
		},
		Total: -1650,
		Rows:  4,
	}
	wantReport(t, summarize(t, in), want)
}

func TestSummarizeInputForms(t *testing.T) {
	food := func(total int64, count int) Report {
		return Report{
			Categories: []Category{{Name: "food", Total: total, Count: count}},
			Total:      total,
			Rows:       count,
		}
	}
	cases := []struct {
		name string
		in   string
		want Report
	}{
		{"header only", header, Report{}},
		{"header only, no final newline", "date,category,amount", Report{}},
		{"no final newline", header + "2024-01-01,food,1.00", food(100, 1)},
		{
			"empty lines are skipped",
			header + "\n2024-01-01,food,1.00\n\n\n2024-01-02,food,2.00\n\n",
			food(300, 2),
		},
		{
			"quoted field with a comma",
			header + "2024-01-01,\"Food, drink\",3.00\n",
			Report{
				Categories: []Category{{Name: "Food, drink", Total: 300, Count: 1}},
				Total:      300,
				Rows:       1,
			},
		},
		{
			"names are case-sensitive",
			header + "2024-01-01,food,1.00\n2024-01-02,Food,1.00\n",
			Report{
				Categories: []Category{
					{Name: "Food", Total: 100, Count: 1},
					{Name: "food", Total: 100, Count: 1},
				},
				Total: 200,
				Rows:  2,
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wantReport(t, summarize(t, c.in), c.want)
		})
	}
}

func TestSummarizeAmounts(t *testing.T) {
	cases := []struct {
		amount string
		cents  int64
	}{
		{"12", 1200},
		{"12.5", 1250},
		{"12.50", 1250},
		{"0.05", 5},
		{"0.5", 50},
		{"0", 0},
		{"0.00", 0},
		{"1000000.99", 100000099},
		{"-3.25", -325},
		{"-7", -700},
		{"-0.50", -50},
		{"-0.05", -5},
	}
	for _, c := range cases {
		t.Run(c.amount, func(t *testing.T) {
			got := summarize(t, header+"2024-01-01,x,"+c.amount+"\n")
			want := Report{
				Categories: []Category{{Name: "x", Total: c.cents, Count: 1}},
				Total:      c.cents,
				Rows:       1,
			}
			wantReport(t, got, want)
		})
	}
}

// wantLineError checks that Summarize fails with a *LineError for the line.
func wantLineError(t *testing.T, in string, line int) {
	t.Helper()
	_, err := Summarize(strings.NewReader(in))
	if err == nil {
		t.Fatalf("Summarize returned no error, want a *LineError for line %d\ninput:\n%s", line, in)
	}
	var le *LineError
	if !errors.As(err, &le) {
		t.Fatalf("Summarize error = %v (%T), want a *LineError for line %d", err, err, line)
	}
	if le.Line != line {
		t.Errorf("LineError.Line = %d, want %d (error: %v)\ninput:\n%s", le.Line, line, err, in)
	}
}

func TestSummarizeBadAmounts(t *testing.T) {
	// Each field is put after "2024-01-01,x," on line 2.
	fields := []string{
		``, `abc`, `1.234`, `1.`, `.5`, `+5`, `-`, `--1`, `1e3`, `12.5x`, `1.2.3`, `1.-5`, `$5`, `"1,50"`,
	}
	for _, field := range fields {
		t.Run(field, func(t *testing.T) {
			wantLineError(t, header+"2024-01-01,x,"+field+"\n", 2)
		})
	}
}

func TestSummarizeErrors(t *testing.T) {
	cases := []struct {
		name string
		in   string
		line int
	}{
		{"empty input", "", 1},
		{"header in capitals", "Date,Category,Amount\n2024-01-01,food,1.00\n", 1},
		{"header in another order", "date,amount,category\n2024-01-01,1.00,food\n", 1},
		{"header with a missing column", "date,category\n2024-01-01,food\n", 1},
		{"header with an extra column", "date,category,amount,note\n2024-01-01,food,1.00,x\n", 1},
		{"data instead of a header", "2024-01-01,food,1.00\n", 1},
		{"row with two fields", header + "2024-01-01,food,1.00\n2024-01-02,food\n", 3},
		{"row with four fields", header + "2024-01-01,food,1.00,extra\n", 2},
		{
			"bad amount on a later line",
			header + "2024-01-01,food,1.00\n2024-01-02,food,2.00\n2024-01-03,food,3.00\n" +
				"2024-01-04,food,12.345\n2024-01-05,food,5.00\n",
			5,
		},
		{"an empty line counts", header + "2024-01-01,food,1.00\n\n2024-01-02,food,oops\n", 4},
		{"two empty lines count", header + "\n\n2024-01-01,food,1.00\n2024-01-02,food,\n", 5},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wantLineError(t, c.in, c.line)
		})
	}
}

func TestFormat(t *testing.T) {
	cases := []struct {
		name string
		rep  Report
		want string
	}{
		{
			"example from TASK.md",
			Report{
				Categories: []Category{
					{Name: "food", Total: 4550, Count: 3},
					{Name: "transport", Total: -125, Count: 2},
				},
				Total: 4425,
				Rows:  5,
			},
			"CATEGORY   COUNT  TOTAL\n" +
				"food           3  45.50\n" +
				"transport      2  -1.25\n" +
				"TOTAL          5  44.25\n",
		},
		{
			"empty report",
			Report{},
			"CATEGORY  COUNT  TOTAL\n" +
				"TOTAL         0   0.00\n",
		},
		{
			"wide total column",
			Report{
				Categories: []Category{
					{Name: "rent", Total: 12345678, Count: 12},
					{Name: "a", Total: 5, Count: 1},
				},
				Total: 12345683,
				Rows:  13,
			},
			"CATEGORY  COUNT      TOTAL\n" +
				"rent         12  123456.78\n" +
				"a             1       0.05\n" +
				"TOTAL        13  123456.83\n",
		},
		{
			"wide count column",
			Report{
				Categories: []Category{{Name: "x", Total: 100, Count: 1234567}},
				Total:      100,
				Rows:       1234567,
			},
			"CATEGORY    COUNT  TOTAL\n" +
				"x         1234567   1.00\n" +
				"TOTAL     1234567   1.00\n",
		},
		{
			"wide name column",
			Report{
				Categories: []Category{
					{Name: "office supplies", Total: 1999, Count: 2},
					{Name: "it", Total: 100, Count: 10},
				},
				Total: 2099,
				Rows:  12,
			},
			"CATEGORY         COUNT  TOTAL\n" +
				"office supplies      2  19.99\n" +
				"it                  10   1.00\n" +
				"TOTAL               12  20.99\n",
		},
		{
			"negative totals",
			Report{
				Categories: []Category{
					{Name: "fees", Total: 0, Count: 1},
					{Name: "small", Total: -50, Count: 1},
					{Name: "refunds", Total: -123400, Count: 2},
				},
				Total: -123450,
				Rows:  4,
			},
			"CATEGORY  COUNT     TOTAL\n" +
				"fees          1      0.00\n" +
				"small         1     -0.50\n" +
				"refunds       2  -1234.00\n" +
				"TOTAL         4  -1234.50\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.rep.Format(); got != c.want {
				t.Errorf("Format()\n got:\n%s\nwant:\n%s", got, c.want)
			}
		})
	}
}

func TestSummarizeThenFormat(t *testing.T) {
	want := "CATEGORY   COUNT   TOTAL\n" +
		"rent           1  650.00\n" +
		"food           2   20.50\n" +
		"books          1    5.50\n" +
		"cafe           1    5.50\n" +
		"transport      2    5.50\n" +
		"TOTAL          7  687.00\n"
	if got := summarize(t, march).Format(); got != want {
		t.Errorf("Format()\n got:\n%s\nwant:\n%s", got, want)
	}
}
