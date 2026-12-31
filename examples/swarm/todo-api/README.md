# todo-api

A small todo service, standard library only.

- `store/` is an in-memory todo store that is safe for concurrent use.
- `api/` is a JSON HTTP API over a `Store` interface that the `api` package itself defines.

The two packages are independent: `api` does not import `store`, and each has its own `TASK.md`.
