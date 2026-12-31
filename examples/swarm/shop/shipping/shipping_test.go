package shipping_test

import (
	"errors"
	"testing"

	"shop/shipping"
)

func TestGetQuote(t *testing.T) {
	cases := []struct {
		name    string
		weight  int
		zone    string
		express bool
		want    shipping.Quote
	}{
		{name: "1 g local", weight: 1, zone: "local", express: false,
			want: shipping.Quote{Price: 400, Days: 2}},
		// 40% of 400 is 160, so the surcharge is the 300 minimum.
		{name: "500 g is in the first tier and the express surcharge is at least 300", weight: 500, zone: "local", express: true,
			want: shipping.Quote{Price: 700, Days: 1}},
		// 40% of 700 is 280, so the surcharge is the 300 minimum.
		{name: "501 g is in the second tier", weight: 501, zone: "local", express: true,
			want: shipping.Quote{Price: 1000, Days: 1}},
		// 700 * 150 / 100 = 1050
		{name: "2000 g national", weight: 2000, zone: "national", express: false,
			want: shipping.Quote{Price: 1050, Days: 4}},
		// 1200 * 150 / 100 = 1800, plus 40% (720)
		{name: "2001 g national express", weight: 2001, zone: "national", express: true,
			want: shipping.Quote{Price: 2520, Days: 2}},
		// 1200 * 325 / 100 = 3900
		{name: "5000 g international", weight: 5000, zone: "international", express: false,
			want: shipping.Quote{Price: 3900, Days: 10}},
		// 2000 * 325 / 100 = 6500, plus 40% (2600)
		{name: "5001 g international express", weight: 5001, zone: "international", express: true,
			want: shipping.Quote{Price: 9100, Days: 4}},
		{name: "10000 g local", weight: 10000, zone: "local", express: false,
			want: shipping.Quote{Price: 2000, Days: 2}},
		// 3500 * 150 / 100 = 5250
		{name: "10001 g national", weight: 10001, zone: "national", express: false,
			want: shipping.Quote{Price: 5250, Days: 4}},
		// 5250 plus 40% (2100)
		{name: "the maximum weight, national express", weight: shipping.MaxWeight, zone: "national", express: true,
			want: shipping.Quote{Price: 7350, Days: 2}},
		// 3500 * 325 / 100 = 11375
		{name: "the maximum international weight", weight: shipping.MaxInternationalWeight, zone: "international", express: false,
			want: shipping.Quote{Price: 11375, Days: 10}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := shipping.GetQuote(tc.weight, tc.zone, tc.express)
			if err != nil {
				t.Fatalf("GetQuote(%d, %q, %v) returned error %v, want nil", tc.weight, tc.zone, tc.express, err)
			}
			if got != tc.want {
				t.Errorf("GetQuote(%d, %q, %v) = %+v, want %+v", tc.weight, tc.zone, tc.express, got, tc.want)
			}
		})
	}
}

func TestGetQuoteErrors(t *testing.T) {
	type input struct {
		weight  int
		zone    string
		express bool
	}
	cases := []struct {
		name   string
		inputs []input
		want   error
	}{
		{
			name: "weight below 1, checked before the zone",
			inputs: []input{
				{0, "local", false},
				{-5, "national", true},
				{0, "mars", false},
			},
			want: shipping.ErrBadWeight,
		},
		{
			name: "over the maximum weight, checked before the zone",
			inputs: []input{
				{30001, "local", false},
				{1000000, "national", true},
				{30001, "mars", false},
			},
			want: shipping.ErrTooHeavy,
		},
		{
			name: "unknown zone",
			inputs: []input{
				{100, "mars", false},
				{100, "Local", false},
				{100, "", true},
				{25000, "mars", false},
			},
			want: shipping.ErrUnknownZone,
		},
		{
			name: "international over 20000 g",
			inputs: []input{
				{20001, "international", false},
				{30000, "international", true},
			},
			want: shipping.ErrTooHeavy,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, in := range tc.inputs {
				got, err := shipping.GetQuote(in.weight, in.zone, in.express)
				if !errors.Is(err, tc.want) {
					t.Errorf("GetQuote(%d, %q, %v) returned error %v, want %v", in.weight, in.zone, in.express, err, tc.want)
				}
				if got != (shipping.Quote{}) {
					t.Errorf("GetQuote(%d, %q, %v) = %+v with an error, want the zero Quote", in.weight, in.zone, in.express, got)
				}
			}
		})
	}
}
