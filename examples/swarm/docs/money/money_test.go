package money

import (
	"errors"
	"testing"
)

func TestParse(t *testing.T) {
	cases := []struct {
		in   string
		want Cents
	}{
		{"12.50", 1250},
		{"12.5", 1250},
		{"12", 1200},
		{"0.05", 5},
		{"0", 0},
		{"-0.05", -5},
		{"-3.25", -325},
		{"1000000.99", 100000099},
	}
	for _, c := range cases {
		got, err := Parse(c.in)
		if err != nil || got != c.want {
			t.Errorf("Parse(%q) = %d, %v; want %d, nil", c.in, got, err, c.want)
		}
	}
}

func TestParseErrors(t *testing.T) {
	for _, in := range []string{"", "abc", "1.234", "1.", ".5", "+5", "-", "--1", "1e3", "1,50", " 1"} {
		if _, err := Parse(in); !errors.Is(err, ErrSyntax) {
			t.Errorf("Parse(%q) error = %v, want ErrSyntax", in, err)
		}
	}
}

func TestString(t *testing.T) {
	cases := []struct {
		in   Cents
		want string
	}{
		{1250, "12.50"},
		{5, "0.05"},
		{0, "0.00"},
		{-5, "-0.05"},
		{-325, "-3.25"},
		{100000099, "1000000.99"},
	}
	for _, c := range cases {
		if got := c.in.String(); got != c.want {
			t.Errorf("Cents(%d).String() = %q, want %q", int64(c.in), got, c.want)
		}
	}
}

func TestAdd(t *testing.T) {
	if got := Cents(1250).Add(-325); got != 925 {
		t.Errorf("1250 + -325 = %d, want 925", int64(got))
	}
}

func TestTimes(t *testing.T) {
	got, err := Cents(250).Times(3)
	if err != nil || got != 750 {
		t.Errorf("250 times 3 = %d, %v; want 750, nil", int64(got), err)
	}
	got, err = Cents(250).Times(0)
	if err != nil || got != 0 {
		t.Errorf("250 times 0 = %d, %v; want 0, nil", int64(got), err)
	}
	if _, err := Cents(250).Times(-1); !errors.Is(err, ErrNegativeQuantity) {
		t.Errorf("250 times -1: error = %v, want ErrNegativeQuantity", err)
	}
}

func TestPercent(t *testing.T) {
	cases := []struct {
		c    Cents
		p    int
		want Cents
	}{
		{1000, 15, 150},
		{30, 15, 5},   // 4.5 cents rounds away from zero
		{-30, 15, -5}, // -4.5 cents rounds away from zero
		{33, 10, 3},   // 3.3 cents rounds down
		{37, 10, 4},   // 3.7 cents rounds up
		{-37, 10, -4},
		{999, 0, 0},
		{999, 100, 999},
		{200, -50, -100},
	}
	for _, c := range cases {
		if got := c.c.Percent(c.p); got != c.want {
			t.Errorf("Cents(%d).Percent(%d) = %d, want %d", int64(c.c), c.p, int64(got), int64(c.want))
		}
	}
}
