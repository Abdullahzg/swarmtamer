package cart_test

import (
	"errors"
	"testing"

	"shop/cart"
)

// step is one call on the cart and the error it must return.
type step struct {
	op    string // "add", "set" or "remove"
	sku   string
	qty   int   // for "add" and "set"
	price int64 // for "add"
	want  error // nil means the call must succeed
}

func add(sku string, qty int, price int64, want error) step {
	return step{op: "add", sku: sku, qty: qty, price: price, want: want}
}

func set(sku string, qty int, want error) step {
	return step{op: "set", sku: sku, qty: qty, want: want}
}

func remove(sku string, want error) step {
	return step{op: "remove", sku: sku, want: want}
}

// apply runs the steps on c and reports every step that returns the wrong
// error.
func apply(t *testing.T, c *cart.Cart, steps []step) {
	t.Helper()
	for i, s := range steps {
		var err error
		switch s.op {
		case "add":
			err = c.Add(s.sku, s.qty, s.price)
		case "set":
			err = c.SetQuantity(s.sku, s.qty)
		case "remove":
			err = c.Remove(s.sku)
		default:
			t.Fatalf("step %d: bad op %q in the test table", i, s.op)
		}
		switch {
		case s.want == nil && err != nil:
			t.Errorf("step %d (%s %q qty=%d price=%d): got error %v, want nil",
				i, s.op, s.sku, s.qty, s.price, err)
		case s.want != nil && !errors.Is(err, s.want):
			t.Errorf("step %d (%s %q qty=%d price=%d): got error %v, want %v",
				i, s.op, s.sku, s.qty, s.price, err, s.want)
		}
	}
}

func sameLines(a, b []cart.Line) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestCart(t *testing.T) {
	cases := []struct {
		name     string
		steps    []step
		lines    []cart.Line // expected Lines() after the steps
		subtotal int64       // expected Subtotal() after the steps
	}{
		{
			name:     "one line",
			steps:    []step{add("A1", 2, 500, nil)},
			lines:    []cart.Line{{SKU: "A1", Quantity: 2, UnitPrice: 500}},
			subtotal: 1000,
		},
		{
			name: "lines are sorted by sku in byte order",
			steps: []step{
				add("pear", 1, 300, nil),
				add("apple", 3, 120, nil),
				add("Zest", 1, 50, nil),
				add("fig", 2, 75, nil),
			},
			lines: []cart.Line{
				{SKU: "Zest", Quantity: 1, UnitPrice: 50},
				{SKU: "apple", Quantity: 3, UnitPrice: 120},
				{SKU: "fig", Quantity: 2, UnitPrice: 75},
				{SKU: "pear", Quantity: 1, UnitPrice: 300},
			},
			subtotal: 860,
		},
		{
			name: "same sku adds to the quantity and takes the latest price",
			steps: []step{
				add("A1", 2, 500, nil),
				add("A1", 3, 450, nil),
			},
			lines:    []cart.Line{{SKU: "A1", Quantity: 5, UnitPrice: 450}},
			subtotal: 2250,
		},
		{
			name: "add trims the sku",
			steps: []step{
				add("  A1 ", 1, 100, nil),
				add("A1", 2, 100, nil),
			},
			lines:    []cart.Line{{SKU: "A1", Quantity: 3, UnitPrice: 100}},
			subtotal: 300,
		},
		{
			name: "add rejects bad input and changes nothing",
			steps: []step{
				add("B2", 1, 250, nil),
				add("", 1, 100, cart.ErrEmptySKU),
				add("   ", 1, 100, cart.ErrEmptySKU),
				add("C3", 0, 100, cart.ErrBadQuantity),
				add("C3", -2, 100, cart.ErrBadQuantity),
				add("C3", 1, -1, cart.ErrNegativePrice),
				add("B2", 0, 999, cart.ErrBadQuantity),
				add("B2", 5, -5, cart.ErrNegativePrice),
			},
			lines:    []cart.Line{{SKU: "B2", Quantity: 1, UnitPrice: 250}},
			subtotal: 250,
		},
		{
			name: "add checks the sku, then the quantity, then the price",
			steps: []step{
				add("", 0, -1, cart.ErrEmptySKU),
				add("X", 0, -1, cart.ErrBadQuantity),
			},
			lines:    nil,
			subtotal: 0,
		},
		{
			name: "a price of zero is allowed",
			steps: []step{
				add("FREE", 3, 0, nil),
				add("A", 1, 199, nil),
			},
			lines: []cart.Line{
				{SKU: "A", Quantity: 1, UnitPrice: 199},
				{SKU: "FREE", Quantity: 3, UnitPrice: 0},
			},
			subtotal: 199,
		},
		{
			name: "set quantity replaces the quantity",
			steps: []step{
				add("A1", 2, 500, nil),
				add("B2", 1, 250, nil),
				set("A1", 7, nil),
			},
			lines: []cart.Line{
				{SKU: "A1", Quantity: 7, UnitPrice: 500},
				{SKU: "B2", Quantity: 1, UnitPrice: 250},
			},
			subtotal: 3750,
		},
		{
			name: "set quantity errors change nothing",
			steps: []step{
				add("A1", 2, 500, nil),
				set("A1", 0, cart.ErrBadQuantity),
				set("A1", -1, cart.ErrBadQuantity),
				set("NOPE", 3, cart.ErrNotFound),
				set("NOPE", 0, cart.ErrBadQuantity),
				set("", 1, cart.ErrNotFound),
			},
			lines:    []cart.Line{{SKU: "A1", Quantity: 2, UnitPrice: 500}},
			subtotal: 1000,
		},
		{
			name: "remove deletes the line",
			steps: []step{
				add("A", 1, 100, nil),
				add("B", 2, 200, nil),
				remove("A", nil),
			},
			lines:    []cart.Line{{SKU: "B", Quantity: 2, UnitPrice: 200}},
			subtotal: 400,
		},
		{
			name: "remove of a sku that is not in the cart",
			steps: []step{
				add("A", 1, 100, nil),
				remove("B", cart.ErrNotFound),
				remove("A", nil),
				remove("A", cart.ErrNotFound),
			},
			lines:    nil,
			subtotal: 0,
		},
		{
			name: "set quantity and remove trim the sku",
			steps: []step{
				add("A1", 1, 100, nil),
				add("B2", 1, 50, nil),
				set(" A1 ", 4, nil),
				remove("B2  ", nil),
			},
			lines:    []cart.Line{{SKU: "A1", Quantity: 4, UnitPrice: 100}},
			subtotal: 400,
		},
		{
			name: "a removed sku starts fresh when added again",
			steps: []step{
				add("A", 5, 100, nil),
				remove("A", nil),
				add("A", 1, 300, nil),
			},
			lines:    []cart.Line{{SKU: "A", Quantity: 1, UnitPrice: 300}},
			subtotal: 300,
		},
		{
			name: "subtotal needs 64 bits",
			steps: []step{
				add("BULK", 3000000, 1000000, nil),
				add("PEN", 2, 150, nil),
			},
			lines: []cart.Line{
				{SKU: "BULK", Quantity: 3000000, UnitPrice: 1000000},
				{SKU: "PEN", Quantity: 2, UnitPrice: 150},
			},
			subtotal: 3000000000300,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := cart.New()
			apply(t, c, tc.steps)
			if got := c.Lines(); !sameLines(got, tc.lines) {
				t.Errorf("Lines() = %v, want %v", got, tc.lines)
			}
			if got := c.Subtotal(); got != tc.subtotal {
				t.Errorf("Subtotal() = %d, want %d", got, tc.subtotal)
			}
		})
	}
}

func TestLinesReturnsACopy(t *testing.T) {
	c := cart.New()
	apply(t, c, []step{
		add("A1", 2, 500, nil),
		add("B2", 1, 250, nil),
	})
	want := []cart.Line{
		{SKU: "A1", Quantity: 2, UnitPrice: 500},
		{SKU: "B2", Quantity: 1, UnitPrice: 250},
	}
	lines := c.Lines()
	if !sameLines(lines, want) {
		t.Fatalf("Lines() = %v, want %v", lines, want)
	}
	// Scribbling on the returned slice must not reach the cart.
	lines[0].Quantity = 99
	lines[1].SKU = "ZZ"
	lines[1].UnitPrice = 1
	if got := c.Lines(); !sameLines(got, want) {
		t.Errorf("after changing the returned slice, Lines() = %v, want %v", got, want)
	}
	if got := c.Subtotal(); got != 1250 {
		t.Errorf("after changing the returned slice, Subtotal() = %d, want 1250", got)
	}
}
