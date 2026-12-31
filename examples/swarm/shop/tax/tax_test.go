package tax_test

import (
	"errors"
	"testing"

	"shop/tax"
)

func TestRateAndTax(t *testing.T) {
	cases := []struct {
		name     string
		region   string
		category string
		amount   int64
		wantRate int64 // expected Rate(region, category)
		wantTax  int64 // expected Tax(region, category, amount)
	}{
		// 12345 * 8.88% = 1096.236
		{name: "standard rate", region: "NY", category: "electronics", amount: 12345, wantRate: 888, wantTax: 1096},
		// 1000 * 7.25% = 72.5
		{name: "half a cent rounds up", region: "CA", category: "", amount: 1000, wantRate: 725, wantTax: 73},
		// 999 * 7.25% = 72.4275
		{name: "below half a cent rounds down", region: "CA", category: "toys", amount: 999, wantRate: 725, wantTax: 72},
		{name: "exempt category", region: "NY", category: "medicine", amount: 5000, wantRate: 0, wantTax: 0},
		{name: "region with a zero rate", region: "OR", category: "electronics", amount: 99999, wantRate: 0, wantTax: 0},
		// 1010 * 5% = 50.5
		{name: "reduced rate", region: "UK", category: "energy", amount: 1010, wantRate: 500, wantTax: 51},
		// 1999 * 7% = 139.93; books are exempt in UK but reduced in DE
		{name: "category rules belong to the region", region: "DE", category: "books", amount: 1999, wantRate: 700, wantTax: 140},
		// 250 * 7% = 17.5
		{name: "region and category in any case", region: "de", category: "GROCERIES", amount: 250, wantRate: 700, wantTax: 18},
		// 123456789012 * 20% = 24691357802.4
		{name: "large amount", region: "UK", category: "electronics", amount: 123456789012, wantRate: 2000, wantTax: 24691357802},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rate, err := tax.Rate(tc.region, tc.category)
			if err != nil {
				t.Errorf("Rate(%q, %q) returned error %v, want nil", tc.region, tc.category, err)
			} else if rate != tc.wantRate {
				t.Errorf("Rate(%q, %q) = %d, want %d", tc.region, tc.category, rate, tc.wantRate)
			}
			got, err := tax.Tax(tc.region, tc.category, tc.amount)
			if err != nil {
				t.Fatalf("Tax(%q, %q, %d) returned error %v, want nil", tc.region, tc.category, tc.amount, err)
			}
			if got != tc.wantTax {
				t.Errorf("Tax(%q, %q, %d) = %d, want %d", tc.region, tc.category, tc.amount, got, tc.wantTax)
			}
		})
	}
}

func TestRateAndTaxErrors(t *testing.T) {
	type input struct {
		region   string
		category string
		amount   int64
	}
	cases := []struct {
		name    string
		inputs  []input
		want    error
		rateToo bool // Rate(region, category) must return the same error
	}{
		{
			name: "unknown region, checked before the amount",
			inputs: []input{
				{"FR", "books", 100},
				{"", "books", 100},
				{"FR", "books", -1},
			},
			want:    tax.ErrUnknownRegion,
			rateToo: true,
		},
		{
			name: "negative amount, even when the rate is zero",
			inputs: []input{
				{"UK", "electronics", -1},
				{"CA", "groceries", -100},
				{"OR", "", -5},
			},
			want: tax.ErrNegativeAmount,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, in := range tc.inputs {
				got, err := tax.Tax(in.region, in.category, in.amount)
				if !errors.Is(err, tc.want) {
					t.Errorf("Tax(%q, %q, %d) returned error %v, want %v", in.region, in.category, in.amount, err, tc.want)
				}
				if got != 0 {
					t.Errorf("Tax(%q, %q, %d) = %d with an error, want 0", in.region, in.category, in.amount, got)
				}
				if !tc.rateToo {
					continue
				}
				rate, err := tax.Rate(in.region, in.category)
				if !errors.Is(err, tc.want) {
					t.Errorf("Rate(%q, %q) returned error %v, want %v", in.region, in.category, err, tc.want)
				}
				if rate != 0 {
					t.Errorf("Rate(%q, %q) = %d with an error, want 0", in.region, in.category, rate)
				}
			}
		})
	}
}

func TestOrderTax(t *testing.T) {
	cases := []struct {
		name   string
		region string
		lines  []tax.Line
		want   int64
	}{
		{
			// 72.5 rounds to 73 twice, plus 0 for the exempt line. Rounding
			// the sum instead (145) would be wrong.
			name:   "each line is rounded on its own",
			region: "CA",
			lines: []tax.Line{
				{Category: "toys", Amount: 1000},
				{Category: "", Amount: 1000},
				{Category: "groceries", Amount: 5000},
			},
			want: 146,
		},
		{
			// 50.5 rounds to 51, books are exempt, 199.8 rounds to 200.
			name:   "each line uses the rate of its category",
			region: "uk",
			lines: []tax.Line{
				{Category: "energy", Amount: 1010},
				{Category: "Books", Amount: 1999},
				{Category: "electronics", Amount: 999},
			},
			want: 251,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tax.OrderTax(tc.region, tc.lines)
			if err != nil {
				t.Fatalf("OrderTax(%q, %v) returned error %v, want nil", tc.region, tc.lines, err)
			}
			if got != tc.want {
				t.Errorf("OrderTax(%q, %v) = %d, want %d", tc.region, tc.lines, got, tc.want)
			}
		})
	}
}

func TestOrderTaxErrors(t *testing.T) {
	cases := []struct {
		name   string
		region string
		orders [][]tax.Line
		want   error
	}{
		{
			name:   "unknown region, checked before the lines",
			region: "FR",
			orders: [][]tax.Line{
				nil,
				{{Category: "toys", Amount: 100}},
				{{Category: "toys", Amount: -1}},
			},
			want: tax.ErrUnknownRegion,
		},
		{
			name:   "one negative line fails the whole order",
			region: "CA",
			orders: [][]tax.Line{
				{{Category: "toys", Amount: -1}},
				{{Category: "toys", Amount: 1000}, {Category: "groceries", Amount: -1}, {Category: "toys", Amount: 500}},
			},
			want: tax.ErrNegativeAmount,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, lines := range tc.orders {
				got, err := tax.OrderTax(tc.region, lines)
				if !errors.Is(err, tc.want) {
					t.Errorf("OrderTax(%q, %v) returned error %v, want %v", tc.region, lines, err, tc.want)
				}
				if got != 0 {
					t.Errorf("OrderTax(%q, %v) = %d with an error, want 0", tc.region, lines, got)
				}
			}
		})
	}
}
