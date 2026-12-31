// Package search is a tiny in-memory product search: add products, then
// query them with one or more words.
//
// The exact matching and ranking rules are in TASK.md.
package search

// Product is one searchable product.
type Product struct {
	ID          string
	Name        string
	Description string
}

// Index holds the products that can be searched. Create one with New. An
// Index is not safe for concurrent use.
type Index struct {
	// TODO: add the fields you need.
}

// New returns an empty index.
func New() *Index {
	// TODO: implement.
	return &Index{}
}

// Add stores p in the index. If a product with the same ID is already
// stored, p replaces it.
func (ix *Index) Add(p Product) {
	// TODO: implement.
}

// Search returns the products that match query, best match first.
//
// Text is split into lower-case words at every character that is not an
// ASCII letter or digit. A product matches when every word of the query is a
// prefix of at least one word of its Name or Description. Results are ordered
// by the number of query words that match the Name (most first), then by
// Name, then by ID. A query without words returns no products.
func (ix *Index) Search(query string) []Product {
	// TODO: implement.
	return nil
}
