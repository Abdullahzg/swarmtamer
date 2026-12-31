# Task: storefront HTTP handlers

Implement `New(products []Product) http.Handler` in `handlers/handlers.go`. It serves an in-memory product list with `net/http` (standard library only).

Rules:
- `GET /healthz`: status 200, body `ok`.
- `GET /products`: status 200, header `Content-Type: application/json`, body a JSON array of all products sorted by `id` ascending. An empty or nil list gives `[]`, not `null`.
- `GET /products/{id}`: status 200, `Content-Type: application/json`, body the JSON object of the product with that id.
- If `{id}` is not a whole number (`abc`, `2x`) or no product has that id: status 404, `Content-Type: application/json`, body `{"error":"product not found"}`.
- Any other method (POST, PUT, DELETE) on these three paths: status 405.
- Any other path (`/`, `/nope`, `/healthz/extra`, `/products/1/reviews`): status 404.
- The JSON field names come from the struct tags on `Product`: `id`, `name`, `price_cents`, `in_stock`.
- `New` must not change the slice it is given: sort a copy.
- Do not import the `templates` package.

Check with: go test ./handlers/
Edit only handlers/handlers.go. Do not edit the test file.
