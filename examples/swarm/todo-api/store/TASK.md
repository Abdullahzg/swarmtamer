# Task: in-memory todo store

Implement the methods of `Store` in `store/store.go` (standard library only). Add the fields you need to the `Store` struct and set them up in `New`. Keep the exported names, the signatures, `Todo`, `Filter` and the two errors as they are.

Rules:
- `Add(title)`: trim the title with `strings.TrimSpace`. If it is then empty, return `ErrEmptyTitle`, store nothing and use up no id. Otherwise store and return a new `Todo` with the trimmed title and `Done == false`.
- Ids start at 1 and go up by 1 with every stored todo. An id is never used twice, also not after its todo was deleted.
- `Get(id)`: the todo with that id, or `ErrNotFound` (also for 0 and negative ids).
- `List(f)`: the todos sorted by id ascending. `All` gives every todo, `OnlyDone` only those with `Done == true`, `OnlyOpen` only those with `Done == false`. If nothing matches, the result has length 0. Changing the returned slice must not change the store.
- `MarkDone(id)`: sets `Done` to true, or returns `ErrNotFound`. Marking a todo that is already done is not an error.
- `Delete(id)`: removes the todo, or returns `ErrNotFound`.
- The tests check errors with `errors.Is`.
- All methods must be safe to call from many goroutines at once. One test runs 20 goroutines that add, get, mark and list at the same time, and expects the ids 1 to 1000 to be handed out exactly once each. It runs under plain `go test`, without `-race`.

Check with: go test ./store/
Edit only store/store.go. Do not edit the test file.
