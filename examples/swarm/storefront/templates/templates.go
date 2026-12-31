// Package templates renders the storefront's HTML pages. The full rules are
// in TASK.md.
package templates

// Product is one item shown on the product-list page.
type Product struct {
	Name       string
	PriceCents int
	InStock    bool
}

// FormatPrice formats a price in cents as dollars and cents: 1250 gives
// "$12.50" and 5 gives "$0.05". Prices are never negative.
func FormatPrice(cents int) string {
	// TODO: implement.
	return ""
}

// ProductList renders the product-list page as HTML with html/template.
// The title and the product names are escaped by the template.
func ProductList(title string, products []Product) (string, error) {
	// TODO: implement.
	return "", nil
}
