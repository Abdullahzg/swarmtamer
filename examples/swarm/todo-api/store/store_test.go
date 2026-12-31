package store

import (
	"errors"
	"reflect"
	"sync"
	"testing"
)

// mustAdd adds the titles in order and fails the test on any error.
func mustAdd(t *testing.T, s *Store, titles ...string) {
	t.Helper()
	for _, title := range titles {
		if _, err := s.Add(title); err != nil {
			t.Fatalf("Add(%q): %v", title, err)
		}
	}
}

// ids returns the ids of the todos in order.
func ids(todos []Todo) []int {
	out := []int{}
	for _, td := range todos {
		out = append(out, td.ID)
	}
	return out
}

func TestAddAssignsIncreasingIDs(t *testing.T) {
	s := New()
	for i, title := range []string{"a", "b", "c"} {
		got, err := s.Add(title)
		if err != nil {
			t.Fatalf("Add(%q): %v", title, err)
		}
		want := Todo{ID: i + 1, Title: title, Done: false}
		if got != want {
			t.Errorf("Add(%q) = %+v, want %+v", title, got, want)
		}
	}
}

func TestAddTrimsTitleAndRejectsEmpty(t *testing.T) {
	s := New()
	got, err := s.Add("  buy milk \t")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if want := (Todo{ID: 1, Title: "buy milk"}); got != want {
		t.Errorf("Add = %+v, want %+v", got, want)
	}
	for _, title := range []string{"", "   ", " \t\n"} {
		if _, err := s.Add(title); !errors.Is(err, ErrEmptyTitle) {
			t.Errorf("Add(%q) error = %v, want ErrEmptyTitle", title, err)
		}
	}
	next, err := s.Add("next")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if next.ID != 2 {
		t.Errorf("id after rejected titles = %d, want 2 (a rejected title uses no id)", next.ID)
	}
	if got := ids(s.List(All)); !reflect.DeepEqual(got, []int{1, 2}) {
		t.Errorf("List ids = %v, want [1 2]", got)
	}
}

func TestGet(t *testing.T) {
	s := New()
	mustAdd(t, s, "a", "b")
	got, err := s.Get(2)
	if err != nil {
		t.Fatalf("Get(2): %v", err)
	}
	if want := (Todo{ID: 2, Title: "b"}); got != want {
		t.Errorf("Get(2) = %+v, want %+v", got, want)
	}
	for _, id := range []int{0, 3, -1} {
		if _, err := s.Get(id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get(%d) error = %v, want ErrNotFound", id, err)
		}
	}
}

func TestListSortedAndFiltered(t *testing.T) {
	s := New()
	for _, f := range []Filter{All, OnlyDone, OnlyOpen} {
		if got := s.List(f); len(got) != 0 {
			t.Errorf("empty store: List(%d) = %+v, want no todos", f, got)
		}
	}
	mustAdd(t, s, "a", "b", "c", "d", "e")
	for _, id := range []int{4, 2} {
		if err := s.MarkDone(id); err != nil {
			t.Fatalf("MarkDone(%d): %v", id, err)
		}
	}
	cases := []struct {
		name string
		f    Filter
		want []int
	}{
		{"All", All, []int{1, 2, 3, 4, 5}},
		{"OnlyDone", OnlyDone, []int{2, 4}},
		{"OnlyOpen", OnlyOpen, []int{1, 3, 5}},
	}
	for _, c := range cases {
		got := s.List(c.f)
		if !reflect.DeepEqual(ids(got), c.want) {
			t.Errorf("List(%s) ids = %v, want %v", c.name, ids(got), c.want)
		}
		for _, td := range got {
			if wantDone := td.ID == 2 || td.ID == 4; td.Done != wantDone {
				t.Errorf("List(%s): todo %d has Done = %v, want %v", c.name, td.ID, td.Done, wantDone)
			}
		}
	}
}

func TestListReturnsCopy(t *testing.T) {
	s := New()
	mustAdd(t, s, "a")
	list := s.List(All)
	if len(list) != 1 {
		t.Fatalf("List returned %d todos, want 1", len(list))
	}
	list[0].Title = "changed"
	list[0].Done = true
	got, err := s.Get(1)
	if err != nil {
		t.Fatalf("Get(1): %v", err)
	}
	if want := (Todo{ID: 1, Title: "a"}); got != want {
		t.Errorf("after changing the slice from List, Get(1) = %+v, want %+v", got, want)
	}
}

func TestMarkDone(t *testing.T) {
	s := New()
	mustAdd(t, s, "a")
	if err := s.MarkDone(7); !errors.Is(err, ErrNotFound) {
		t.Errorf("MarkDone(7) error = %v, want ErrNotFound", err)
	}
	for i := 0; i < 2; i++ {
		if err := s.MarkDone(1); err != nil {
			t.Errorf("MarkDone(1), call %d: %v", i+1, err)
		}
	}
	got, err := s.Get(1)
	if err != nil {
		t.Fatalf("Get(1): %v", err)
	}
	if want := (Todo{ID: 1, Title: "a", Done: true}); got != want {
		t.Errorf("Get(1) = %+v, want %+v", got, want)
	}
}

func TestDelete(t *testing.T) {
	s := New()
	mustAdd(t, s, "a", "b", "c")
	if err := s.Delete(2); err != nil {
		t.Fatalf("Delete(2): %v", err)
	}
	if _, err := s.Get(2); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get(2) after Delete: error = %v, want ErrNotFound", err)
	}
	if err := s.Delete(2); !errors.Is(err, ErrNotFound) {
		t.Errorf("second Delete(2) error = %v, want ErrNotFound", err)
	}
	if err := s.MarkDone(2); !errors.Is(err, ErrNotFound) {
		t.Errorf("MarkDone(2) after Delete: error = %v, want ErrNotFound", err)
	}
	if err := s.Delete(3); err != nil {
		t.Fatalf("Delete(3): %v", err)
	}
	next, err := s.Add("d")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if next.ID != 4 {
		t.Errorf("id after deletes = %d, want 4 (ids are never used twice)", next.ID)
	}
	if got := ids(s.List(All)); !reflect.DeepEqual(got, []int{1, 4}) {
		t.Errorf("List ids = %v, want [1 4]", got)
	}
}

func TestConcurrentUse(t *testing.T) {
	const workers, each = 20, 50
	const total = workers * each
	s := New()
	got := make(chan int, total)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < each; i++ {
				td, err := s.Add("job")
				if err != nil {
					t.Errorf("Add: %v", err)
					return
				}
				got <- td.ID
				if _, err := s.Get(td.ID); err != nil {
					t.Errorf("Get(%d) right after Add: %v", td.ID, err)
					return
				}
				if td.ID%2 == 0 {
					if err := s.MarkDone(td.ID); err != nil {
						t.Errorf("MarkDone(%d): %v", td.ID, err)
						return
					}
				}
				s.List(OnlyDone)
			}
		}()
	}
	wg.Wait()
	close(got)

	seen := make(map[int]bool)
	for id := range got {
		if id < 1 || id > total {
			t.Fatalf("Add returned id %d, want ids 1 to %d", id, total)
		}
		if seen[id] {
			t.Fatalf("Add returned id %d twice", id)
		}
		seen[id] = true
	}
	if len(seen) != total {
		t.Fatalf("Add returned %d different ids, want %d", len(seen), total)
	}
	if n := len(s.List(All)); n != total {
		t.Errorf("List(All) has %d todos, want %d", n, total)
	}
	if n := len(s.List(OnlyDone)); n != total/2 {
		t.Errorf("List(OnlyDone) has %d todos, want %d", n, total/2)
	}
}
