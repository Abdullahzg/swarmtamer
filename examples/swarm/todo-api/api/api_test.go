package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// fakeStore is the Store the tests run the API against.
type fakeStore struct {
	todos  map[int]Todo
	lastID int
	calls  int   // number of method calls
	addErr error // returned by Add when it is not nil
}

func newFake(titles ...string) *fakeStore {
	f := &fakeStore{todos: make(map[int]Todo)}
	for _, title := range titles {
		f.lastID++
		f.todos[f.lastID] = Todo{ID: f.lastID, Title: title}
	}
	return f
}

func (f *fakeStore) Add(title string) (Todo, error) {
	f.calls++
	if f.addErr != nil {
		return Todo{}, f.addErr
	}
	f.lastID++
	td := Todo{ID: f.lastID, Title: title}
	f.todos[td.ID] = td
	return td, nil
}

func (f *fakeStore) Get(id int) (Todo, error) {
	f.calls++
	td, ok := f.todos[id]
	if !ok {
		return Todo{}, fmt.Errorf("get %d: %w", id, ErrNotFound)
	}
	return td, nil
}

func (f *fakeStore) List() []Todo {
	f.calls++
	var out []Todo // stays nil when there are no todos
	for _, td := range f.todos {
		out = append(out, td)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (f *fakeStore) MarkDone(id int) (Todo, error) {
	f.calls++
	td, ok := f.todos[id]
	if !ok {
		return Todo{}, fmt.Errorf("mark %d done: %w", id, ErrNotFound)
	}
	td.Done = true
	f.todos[id] = td
	return td, nil
}

func (f *fakeStore) Delete(id int) error {
	f.calls++
	if _, ok := f.todos[id]; !ok {
		return fmt.Errorf("delete %d: %w", id, ErrNotFound)
	}
	delete(f.todos, id)
	return nil
}

func do(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// wantJSON checks the status and the Content-Type and decodes the body into v.
func wantJSON(t *testing.T, rec *httptest.ResponseRecorder, status int, v any) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d (body %q)", rec.Code, status, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("body is not the expected JSON: %v (body %q)", err, rec.Body.String())
	}
}

// wantError checks the status and that the body is {"error":"<message>"}.
func wantError(t *testing.T, rec *httptest.ResponseRecorder, status int) {
	t.Helper()
	var body map[string]string
	wantJSON(t, rec, status, &body)
	if len(body) != 1 || body["error"] == "" {
		t.Errorf(`body = %q, want {"error":"<message>"}`, rec.Body.String())
	}
}

func TestCreate(t *testing.T) {
	f := newFake()
	rec := do(t, New(f), http.MethodPost, "/todos", `{"title":"  buy milk  "}`)
	var got Todo
	wantJSON(t, rec, http.StatusCreated, &got)
	want := Todo{ID: 1, Title: "buy milk", Done: false}
	if got != want {
		t.Errorf("response = %+v, want %+v", got, want)
	}
	if f.todos[1] != want {
		t.Errorf("stored todo = %+v, want %+v", f.todos[1], want)
	}
}

func TestCreateBadRequest(t *testing.T) {
	bodies := []string{
		``,
		`not json`,
		`{"title":`,
		`{}`,
		`{"title":""}`,
		`{"title":"   "}`,
		`{"title":5}`,
		`["buy milk"]`,
	}
	for _, body := range bodies {
		t.Run(body, func(t *testing.T) {
			f := newFake()
			rec := do(t, New(f), http.MethodPost, "/todos", body)
			wantError(t, rec, http.StatusBadRequest)
			if f.calls != 0 {
				t.Errorf("the store was called %d times, want 0", f.calls)
			}
		})
	}
}

func TestCreateStoreError(t *testing.T) {
	f := newFake()
	f.addErr = errors.New("disk full")
	rec := do(t, New(f), http.MethodPost, "/todos", `{"title":"buy milk"}`)
	wantError(t, rec, http.StatusInternalServerError)
}

func TestList(t *testing.T) {
	rec := do(t, New(newFake()), http.MethodGet, "/todos", "")
	var none []Todo
	wantJSON(t, rec, http.StatusOK, &none)
	if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
		t.Errorf("empty list body = %q, want %q", got, "[]")
	}

	f := newFake("a", "b", "c")
	f.todos[2] = Todo{ID: 2, Title: "b", Done: true}
	rec = do(t, New(f), http.MethodGet, "/todos", "")
	var got []Todo
	wantJSON(t, rec, http.StatusOK, &got)
	want := []Todo{{ID: 1, Title: "a"}, {ID: 2, Title: "b", Done: true}, {ID: 3, Title: "c"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("list = %+v, want %+v", got, want)
	}
}

func TestGet(t *testing.T) {
	f := newFake("a", "b")
	h := New(f)
	rec := do(t, h, http.MethodGet, "/todos/2", "")
	var got map[string]any
	wantJSON(t, rec, http.StatusOK, &got)
	want := map[string]any{"id": float64(2), "title": "b", "done": false}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("todo = %v, want %v", got, want)
	}

	wantError(t, do(t, h, http.MethodGet, "/todos/9", ""), http.StatusNotFound)

	f.calls = 0
	wantError(t, do(t, h, http.MethodGet, "/todos/abc", ""), http.StatusBadRequest)
	if f.calls != 0 {
		t.Errorf("GET /todos/abc called the store %d times, want 0", f.calls)
	}
}

func TestMarkDone(t *testing.T) {
	f := newFake("a", "b")
	h := New(f)
	rec := do(t, h, http.MethodPost, "/todos/2/done", "")
	var got Todo
	wantJSON(t, rec, http.StatusOK, &got)
	want := Todo{ID: 2, Title: "b", Done: true}
	if got != want {
		t.Errorf("response = %+v, want %+v", got, want)
	}
	if !f.todos[2].Done {
		t.Errorf("todo 2 is not done in the store")
	}
	if f.todos[1].Done {
		t.Errorf("todo 1 is done in the store, want only todo 2")
	}
	wantError(t, do(t, h, http.MethodPost, "/todos/9/done", ""), http.StatusNotFound)
	wantError(t, do(t, h, http.MethodPost, "/todos/abc/done", ""), http.StatusBadRequest)
}

func TestDelete(t *testing.T) {
	f := newFake("a", "b")
	h := New(f)
	rec := do(t, h, http.MethodDelete, "/todos/1", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body %q)", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != 0 {
		t.Errorf("body = %q, want an empty body", rec.Body.String())
	}
	if _, ok := f.todos[1]; ok {
		t.Errorf("todo 1 is still in the store")
	}
	if _, ok := f.todos[2]; !ok {
		t.Errorf("todo 2 is gone from the store, want only todo 1 deleted")
	}
	wantError(t, do(t, h, http.MethodDelete, "/todos/1", ""), http.StatusNotFound)
	wantError(t, do(t, h, http.MethodDelete, "/todos/abc", ""), http.StatusBadRequest)
}

func TestWrongMethod(t *testing.T) {
	f := newFake("a")
	h := New(f)
	cases := []struct{ method, path string }{
		{http.MethodPut, "/todos"},
		{http.MethodDelete, "/todos"},
		{http.MethodPut, "/todos/1"},
		{http.MethodPost, "/todos/1"},
		{http.MethodGet, "/todos/1/done"},
		{http.MethodDelete, "/todos/1/done"},
	}
	for _, c := range cases {
		if rec := do(t, h, c.method, c.path, ""); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s: status = %d, want 405", c.method, c.path, rec.Code)
		}
	}
	if len(f.todos) != 1 || f.todos[1].Done {
		t.Errorf("a request with a wrong method changed the store: %+v", f.todos)
	}
}
