package inventory_test

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"shop/inventory"
)

// step is one call on the inventory and the error it must return.
type step struct {
	op   string // "set", "reserve", "release" or "commit"
	sku  string
	qty  int
	want error // nil means the call must succeed
}

// level is the expected state of one SKU.
type level struct {
	sku       string
	available int
	reserved  int
}

func apply(t *testing.T, inv *inventory.Inventory, steps []step) {
	t.Helper()
	for i, s := range steps {
		var err error
		switch s.op {
		case "set":
			err = inv.SetStock(s.sku, s.qty)
		case "reserve":
			err = inv.Reserve(s.sku, s.qty)
		case "release":
			err = inv.Release(s.sku, s.qty)
		case "commit":
			err = inv.Commit(s.sku, s.qty)
		default:
			t.Fatalf("step %d: bad op %q in the test table", i, s.op)
		}
		switch {
		case s.want == nil && err != nil:
			t.Errorf("step %d (%s %q %d): got error %v, want nil", i, s.op, s.sku, s.qty, err)
		case s.want != nil && !errors.Is(err, s.want):
			t.Errorf("step %d (%s %q %d): got error %v, want %v", i, s.op, s.sku, s.qty, err, s.want)
		}
	}
}

func check(t *testing.T, inv *inventory.Inventory, want []level) {
	t.Helper()
	for _, w := range want {
		if got := inv.Available(w.sku); got != w.available {
			t.Errorf("Available(%q) = %d, want %d", w.sku, got, w.available)
		}
		if got := inv.Reserved(w.sku); got != w.reserved {
			t.Errorf("Reserved(%q) = %d, want %d", w.sku, got, w.reserved)
		}
	}
}

func TestInventory(t *testing.T) {
	cases := []struct {
		name  string
		steps []step
		want  []level
	}{
		{
			name:  "set stock makes units available",
			steps: []step{{"set", "A", 10, nil}},
			want:  []level{{"A", 10, 0}},
		},
		{
			name: "reserve moves units from available to reserved",
			steps: []step{
				{"set", "A", 10, nil},
				{"reserve", "A", 4, nil},
			},
			want: []level{{"A", 6, 4}},
		},
		{
			name: "reserve can take everything that is left",
			steps: []step{
				{"set", "A", 10, nil},
				{"reserve", "A", 4, nil},
				{"reserve", "A", 6, nil},
				{"reserve", "A", 1, inventory.ErrInsufficient},
			},
			want: []level{{"A", 0, 10}},
		},
		{
			name: "reserve more than available fails and changes nothing",
			steps: []step{
				{"set", "A", 10, nil},
				{"reserve", "A", 4, nil},
				{"reserve", "A", 7, inventory.ErrInsufficient},
			},
			want: []level{{"A", 6, 4}},
		},
		{
			name: "release makes units available again",
			steps: []step{
				{"set", "A", 10, nil},
				{"reserve", "A", 4, nil},
				{"release", "A", 3, nil},
			},
			want: []level{{"A", 9, 1}},
		},
		{
			name: "release more than reserved fails and changes nothing",
			steps: []step{
				{"set", "A", 10, nil},
				{"reserve", "A", 4, nil},
				{"release", "A", 5, inventory.ErrNotReserved},
			},
			want: []level{{"A", 6, 4}},
		},
		{
			name: "commit takes reserved units out of the stock",
			steps: []step{
				{"set", "A", 10, nil},
				{"reserve", "A", 4, nil},
				{"commit", "A", 3, nil},
			},
			want: []level{{"A", 6, 1}},
		},
		{
			name: "commit more than reserved fails and changes nothing",
			steps: []step{
				{"set", "A", 10, nil},
				{"reserve", "A", 2, nil},
				{"commit", "A", 3, inventory.ErrNotReserved},
			},
			want: []level{{"A", 8, 2}},
		},
		{
			name: "unknown sku",
			steps: []step{
				{"reserve", "X", 1, inventory.ErrUnknownSKU},
				{"release", "X", 1, inventory.ErrUnknownSKU},
				{"commit", "X", 1, inventory.ErrUnknownSKU},
			},
			want: []level{{"X", 0, 0}},
		},
		{
			name: "bad quantity, checked before the sku",
			steps: []step{
				{"set", "A", 5, nil},
				{"reserve", "A", 0, inventory.ErrBadQuantity},
				{"reserve", "A", -1, inventory.ErrBadQuantity},
				{"release", "A", 0, inventory.ErrBadQuantity},
				{"commit", "A", -3, inventory.ErrBadQuantity},
				{"set", "A", -1, inventory.ErrBadQuantity},
				{"reserve", "X", 0, inventory.ErrBadQuantity},
				{"release", "X", -2, inventory.ErrBadQuantity},
				{"commit", "X", 0, inventory.ErrBadQuantity},
			},
			want: []level{{"A", 5, 0}},
		},
		{
			name: "set stock keeps reservations and cannot go below them",
			steps: []step{
				{"set", "A", 10, nil},
				{"reserve", "A", 4, nil},
				{"set", "A", 3, inventory.ErrInsufficient},
				{"set", "A", 6, nil},
			},
			want: []level{{"A", 2, 4}},
		},
		{
			name: "skus are independent",
			steps: []step{
				{"set", "A", 5, nil},
				{"set", "B", 2, nil},
				{"reserve", "A", 5, nil},
				{"reserve", "B", 1, nil},
				{"reserve", "A", 1, inventory.ErrInsufficient},
				{"commit", "A", 5, nil},
			},
			want: []level{{"A", 0, 0}, {"B", 1, 1}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			inv := inventory.New()
			apply(t, inv, tc.steps)
			check(t, inv, tc.want)
		})
	}
}

// TestConcurrentReserve has many goroutines fight over one SKU that does not
// have enough stock for all of them. Exactly the stock must be handed out.
func TestConcurrentReserve(t *testing.T) {
	const (
		workers  = 64
		attempts = 250  // Reserve calls on "widget" per worker
		stock    = 8000 // half of workers * attempts
	)
	inv := inventory.New()
	apply(t, inv, []step{{"set", "widget", stock, nil}})

	var ok, insufficient, other atomic.Int64
	start := make(chan struct{})
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			own := fmt.Sprintf("own-%d", w) // a SKU only this worker uses
			<-start
			if err := inv.SetStock(own, attempts); err != nil {
				other.Add(1)
			}
			for i := 0; i < attempts; i++ {
				err := inv.Reserve("widget", 1)
				switch {
				case err == nil:
					ok.Add(1)
				case errors.Is(err, inventory.ErrInsufficient):
					insufficient.Add(1)
				default:
					other.Add(1)
				}
				if err := inv.Reserve(own, 1); err != nil {
					other.Add(1)
				}
			}
		}(w)
	}
	close(start)
	wg.Wait()

	if got := ok.Load(); got != stock {
		t.Errorf("%d reserves of widget succeeded, want exactly %d", got, stock)
	}
	if got := insufficient.Load(); got != workers*attempts-stock {
		t.Errorf("%d reserves of widget returned ErrInsufficient, want %d", got, workers*attempts-stock)
	}
	if got := other.Load(); got != 0 {
		t.Errorf("%d calls returned an unexpected error, want 0", got)
	}
	want := []level{{"widget", 0, stock}}
	for w := 0; w < workers; w++ {
		want = append(want, level{fmt.Sprintf("own-%d", w), 0, attempts})
	}
	check(t, inv, want)
}

// TestConcurrentReserveCommitRelease has many goroutines reserve one unit and
// then either commit or release it. No update may be lost.
func TestConcurrentReserveCommitRelease(t *testing.T) {
	const (
		workers = 40
		rounds  = 200 // per worker: even rounds commit, odd rounds release
		stock   = workers * rounds
	)
	inv := inventory.New()
	apply(t, inv, []step{{"set", "gadget", stock, nil}})

	var failed atomic.Int64
	start := make(chan struct{})
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < rounds; i++ {
				if err := inv.Reserve("gadget", 1); err != nil {
					failed.Add(1)
					continue
				}
				var err error
				if i%2 == 0 {
					err = inv.Commit("gadget", 1)
				} else {
					err = inv.Release("gadget", 1)
				}
				if err != nil {
					failed.Add(1)
				}
			}
		}()
	}
	close(start)
	wg.Wait()

	if got := failed.Load(); got != 0 {
		t.Errorf("%d calls returned an error, want 0", got)
	}
	// Half of the rounds committed their unit; the other half gave it back.
	check(t, inv, []level{{"gadget", stock / 2, 0}})
}

// TestConcurrentLastUnit has many goroutines pass one single unit around:
// each reserves it, holds it for a moment and releases it. Two goroutines
// must never hold the unit at the same time.
func TestConcurrentLastUnit(t *testing.T) {
	const (
		workers = 32
		rounds  = 300 // Reserve calls per worker
	)
	inv := inventory.New()
	apply(t, inv, []step{{"set", "last", 1, nil}})

	var holders, held, clashes, other atomic.Int64
	start := make(chan struct{})
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < rounds; i++ {
				err := inv.Reserve("last", 1)
				if errors.Is(err, inventory.ErrInsufficient) {
					continue // another goroutine holds the unit
				}
				if err != nil {
					other.Add(1)
					continue
				}
				held.Add(1)
				if holders.Add(1) > 1 {
					clashes.Add(1)
				}
				runtime.Gosched() // hold the unit for a moment
				holders.Add(-1)
				if err := inv.Release("last", 1); err != nil {
					other.Add(1)
				}
			}
		}()
	}
	close(start)
	wg.Wait()

	if got := clashes.Load(); got != 0 {
		t.Errorf("the single unit was reserved by two goroutines at once %d times, want 0", got)
	}
	if got := other.Load(); got != 0 {
		t.Errorf("%d calls returned an unexpected error, want 0", got)
	}
	if held.Load() == 0 {
		t.Errorf("no goroutine ever reserved the unit")
	}
	check(t, inv, []level{{"last", 1, 0}})
}
