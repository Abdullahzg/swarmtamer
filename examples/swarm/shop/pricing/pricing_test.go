package pricing_test

import (
	"errors"
	"testing"

	"shop/pricing"
)

func TestPrice(t *testing.T) {
	cases := []struct {
		name     string
		subtotal int64
		items    int
		coupon   string
		want     pricing.Breakdown
	}{
		{
			name:     "9 items get no quantity discount",
			subtotal: 1999, items: 9, coupon: "",
			want: pricing.Breakdown{Subtotal: 1999, QuantityDiscount: 0, CouponDiscount: 0, Total: 1999},
		},
		{
			// 5% of 1010 is 50.5, which rounds up to 51.
			name:     "10 items get 5 percent and half a cent rounds up",
			subtotal: 1010, items: 10, coupon: "",
			want: pricing.Breakdown{Subtotal: 1010, QuantityDiscount: 51, CouponDiscount: 0, Total: 959},
		},
		{
			// 5% of 1009 is 50.45, which rounds down to 50.
			name:     "49 items still get 5 percent and below half a cent rounds down",
			subtotal: 1009, items: 49, coupon: "",
			want: pricing.Breakdown{Subtotal: 1009, QuantityDiscount: 50, CouponDiscount: 0, Total: 959},
		},
		{
			name:     "50 items get 10 percent",
			subtotal: 10000, items: 50, coupon: "",
			want: pricing.Breakdown{Subtotal: 10000, QuantityDiscount: 1000, CouponDiscount: 0, Total: 9000},
		},
		{
			// 10% of 9999 is 999.9, which rounds to 1000.
			name:     "99 items still get 10 percent",
			subtotal: 9999, items: 99, coupon: "",
			want: pricing.Breakdown{Subtotal: 9999, QuantityDiscount: 1000, CouponDiscount: 0, Total: 8999},
		},
		{
			// 15% of 9999 is 1499.85, which rounds to 1500.
			name:     "100 items get 15 percent",
			subtotal: 9999, items: 100, coupon: "",
			want: pricing.Breakdown{Subtotal: 9999, QuantityDiscount: 1500, CouponDiscount: 0, Total: 8499},
		},
		{
			name:     "SAVE10 at exactly its minimum",
			subtotal: 2000, items: 1, coupon: "SAVE10",
			want: pricing.Breakdown{Subtotal: 2000, QuantityDiscount: 0, CouponDiscount: 200, Total: 1800},
		},
		{
			// 5% of 2100 is 105, leaving 1995. That is below SAVE10's
			// minimum of 2000, but the minimum looks at the 2100 passed in.
			// 10% of 1995 is 199.5, which rounds up to 200.
			name:     "coupon applies after the quantity discount and its minimum uses the subtotal passed in",
			subtotal: 2100, items: 10, coupon: "SAVE10",
			want: pricing.Breakdown{Subtotal: 2100, QuantityDiscount: 105, CouponDiscount: 200, Total: 1795},
		},
		{
			name:     "coupon code is trimmed and case-insensitive",
			subtotal: 20000, items: 60, coupon: " save20 ",
			want: pricing.Breakdown{Subtotal: 20000, QuantityDiscount: 2000, CouponDiscount: 3600, Total: 14400},
		},
		{
			// 5% of 520 is 26, leaving 494; TAKE5 can only take those 494.
			name:     "fixed coupon never takes the total below zero",
			subtotal: 520, items: 10, coupon: "TAKE5",
			want: pricing.Breakdown{Subtotal: 520, QuantityDiscount: 26, CouponDiscount: 494, Total: 0},
		},
		{
			name:     "fixed coupon after a quantity discount",
			subtotal: 8000, items: 50, coupon: "TAKE25",
			want: pricing.Breakdown{Subtotal: 8000, QuantityDiscount: 800, CouponDiscount: 2500, Total: 4700},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := pricing.Price(tc.subtotal, tc.items, tc.coupon)
			if err != nil {
				t.Fatalf("Price(%d, %d, %q) returned error %v, want nil", tc.subtotal, tc.items, tc.coupon, err)
			}
			if got != tc.want {
				t.Errorf("Price(%d, %d, %q)\n got %+v\nwant %+v", tc.subtotal, tc.items, tc.coupon, got, tc.want)
			}
		})
	}
}

func TestPriceErrors(t *testing.T) {
	type input struct {
		subtotal int64
		items    int
		coupon   string
	}
	cases := []struct {
		name   string
		inputs []input
		want   error
	}{
		{
			name: "unknown coupon code",
			inputs: []input{
				{5000, 1, "FREE"},
				{5000, 1, "SAVE"},
				{0, 0, "SAVE100"},
			},
			want: pricing.ErrUnknownCoupon,
		},
		{
			name: "subtotal below the coupon minimum",
			inputs: []input{
				{1999, 1, "SAVE10"},
				{9999, 1, "SAVE20"},
				{7499, 200, "TAKE25"},
			},
			want: pricing.ErrMinimumNotMet,
		},
		{
			name: "negative subtotal or item count",
			inputs: []input{
				{-1, 1, ""},
				{1000, -1, ""},
			},
			want: pricing.ErrInvalidInput,
		},
		{
			name: "invalid input is reported before coupon problems",
			inputs: []input{
				{-1, 1, "FREE"},
				{1000, -1, "SAVE10"},
			},
			want: pricing.ErrInvalidInput,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, in := range tc.inputs {
				got, err := pricing.Price(in.subtotal, in.items, in.coupon)
				if !errors.Is(err, tc.want) {
					t.Errorf("Price(%d, %d, %q) returned error %v, want %v", in.subtotal, in.items, in.coupon, err, tc.want)
				}
				if got != (pricing.Breakdown{}) {
					t.Errorf("Price(%d, %d, %q) returned %+v with an error, want the zero Breakdown", in.subtotal, in.items, in.coupon, got)
				}
			}
		})
	}
}
