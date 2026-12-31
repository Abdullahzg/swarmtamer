// Package handlers serves the storefront's HTTP endpoints over an in-memory
// product list. The full rules are in TASK.md.
package handlers

import "net/http"

// Product is one item for sale. The JSON field names are part of the API.
type Product struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	PriceCents int    `json:"price_cents"`
	InStock    bool   `json:"in_stock"`
}

// New returns a handler that serves:
//
//	GET /healthz        200, body "ok"
//	GET /products       200, JSON array of all products sorted by id
//	GET /products/{id}  200, JSON object; 404 with a JSON error body
//
// Any other method on these paths gives 405 and any other path gives 404.
// New does not change the slice it is given.
func New(products []Product) http.Handler {
	// TODO: implement.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
}
