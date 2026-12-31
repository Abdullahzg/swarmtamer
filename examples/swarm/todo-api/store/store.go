// Package store is an in-memory todo store that is safe for concurrent use.
// The full rules are in TASK.md.
package store

import "errors"

// Errors returned by the store. Callers compare them with errors.Is.
var (
	ErrNotFound   = errors.New("store: todo not found")
	ErrEmptyTitle = errors.New("store: empty title")
)

// Todo is one item on the list.
type Todo struct {
	ID    int
	Title string
	Done  bool
}

// Filter selects which todos List returns.
type Filter int

const (
	All      Filter = iota // every todo
	OnlyDone               // only todos that are done
	OnlyOpen               // only todos that are not done
)

// Store holds todos in memory. Create one with New. All its methods may be
// called from many goroutines at the same time.
type Store struct {
	// TODO: add fields.
}

// New returns an empty store.
func New() *Store {
	return &Store{}
}

// Add stores a new todo and returns it. The title is trimmed of surrounding
// white space; an empty title gives ErrEmptyTitle. Ids start at 1, go up by 1
// and are never used twice.
func (s *Store) Add(title string) (Todo, error) {
	// TODO: implement.
	return Todo{}, nil
}

// Get returns the todo with the given id, or ErrNotFound.
func (s *Store) Get(id int) (Todo, error) {
	// TODO: implement.
	return Todo{}, nil
}

// List returns the todos selected by f, sorted by id. The caller owns the
// returned slice.
func (s *Store) List(f Filter) []Todo {
	// TODO: implement.
	return nil
}

// MarkDone marks the todo with the given id as done, or returns ErrNotFound.
func (s *Store) MarkDone(id int) error {
	// TODO: implement.
	return nil
}

// Delete removes the todo with the given id, or returns ErrNotFound.
func (s *Store) Delete(id int) error {
	// TODO: implement.
	return nil
}
