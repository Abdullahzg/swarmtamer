# Task: todo JSON API

Implement `New(s Store) http.Handler` in `api/api.go` with `net/http` and `encoding/json` (standard library only). `Store`, `Todo` and `ErrNotFound` are already defined there: keep them as they are. Do not import the `store` package; the test uses its own fake store.

Routes:
- `POST /todos` with a body like `{"title":"buy milk"}`: trim the title with `strings.TrimSpace`, call `s.Add(title)`, answer 201 with the new todo as JSON. Answer 400, without calling the store, if the body is not a JSON object, if `title` is missing or not a JSON string, or if the trimmed title is empty.
- `GET /todos`: 200 with the JSON array from `s.List()`. When the list is empty or nil the body is `[]`, not `null`.
- `GET /todos/{id}`: call `s.Get(id)`, 200 with the todo as JSON.
- `POST /todos/{id}/done`: call `s.MarkDone(id)`, 200 with the updated todo as JSON.
- `DELETE /todos/{id}`: call `s.Delete(id)`, 204 with an empty body.

Errors:
- `{id}` is not a whole number (`abc`): 400, without calling the store.
- The store returns an error for which `errors.Is(err, ErrNotFound)` is true: 404.
- The store returns any other error: 500.
- Any other method on these paths (`PUT /todos`, `POST /todos/1`, `GET /todos/1/done`): 405, and the store is not changed.
- Every 400, 404 and 500 answer has the JSON body `{"error":"MESSAGE"}`, with a message of your choice that is not empty, and no other fields.
- Every answer that has a JSON body has the header `Content-Type: application/json`.

Check with: go test ./api/
Edit only api/api.go. Do not edit the test file.
