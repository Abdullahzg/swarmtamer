// Package api is a JSON HTTP API for todos. It reaches its storage through
// the Store interface defined here and does not import the store package.
// The full rules are in TASK.md.
package api

import (
	"errors"
	"net/http"
)

// ErrNotFound is the error a Store returns, possibly wrapped, when no todo
// has the given id. Check for it with errors.Is.
var ErrNotFound = errors.New("api: todo not found")

// Todo is one item on the list, as sent in JSON.
type Todo struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
	Done  bool   `json:"done"`
}

// Store is the storage the API needs.
type Store interface {
	// Add stores a new todo with the given title and returns it.
	Add(title string) (Todo, error)
	// Get returns the todo with the given id.
	Get(id int) (Todo, error)
	// List returns every todo, sorted by id. It may return nil for none.
	List() []Todo
	// MarkDone marks the todo with the given id as done and returns it.
	MarkDone(id int) (Todo, error)
	// Delete removes the todo with the given id.
	Delete(id int) error
}

// New returns the handler of the API over s:
//
//	POST   /todos            create a todo from {"title":"..."}
//	GET    /todos            list all todos
//	GET    /todos/{id}       get one todo
//	POST   /todos/{id}/done  mark one todo as done
//	DELETE /todos/{id}       delete one todo
func New(s Store) http.Handler {
	// TODO: implement.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
}
