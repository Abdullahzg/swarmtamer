package templates

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

func sample() []Product {
	return []Product{
		{Name: "Mug", PriceCents: 1250, InStock: true},
		{Name: "Candle", PriceCents: 899, InStock: false},
		{Name: "Tea towel", PriceCents: 5, InStock: true},
	}
}

func render(t *testing.T, title string, products []Product) string {
	t.Helper()
	page, err := ProductList(title, products)
	if err != nil {
		t.Fatalf("ProductList returned an error: %v", err)
	}
	return page
}

// items returns the text between each "<li>" and the "</li>" that follows it.
func items(t *testing.T, page string) []string {
	t.Helper()
	var out []string
	rest := page
	for {
		i := strings.Index(rest, "<li>")
		if i < 0 {
			return out
		}
		rest = rest[i+len("<li>"):]
		j := strings.Index(rest, "</li>")
		if j < 0 {
			t.Fatalf("<li> without </li> in page:\n%s", page)
		}
		out = append(out, rest[:j])
		rest = rest[j+len("</li>"):]
	}
}

func TestFormatPrice(t *testing.T) {
	cases := []struct {
		cents int
		want  string
	}{
		{1250, "$12.50"},
		{5, "$0.05"},
		{0, "$0.00"},
		{99, "$0.99"},
		{100, "$1.00"},
		{1999, "$19.99"},
		{100000, "$1000.00"},
	}
	for _, c := range cases {
		if got := FormatPrice(c.cents); got != c.want {
			t.Errorf("FormatPrice(%d) = %q, want %q", c.cents, got, c.want)
		}
	}
}

func TestUsesHTMLTemplate(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "templates.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatalf("cannot parse templates.go: %v", err)
	}
	for _, imp := range f.Imports {
		if imp.Path.Value == `"html/template"` {
			return
		}
	}
	t.Errorf(`templates.go does not import "html/template"`)
}

func TestTitle(t *testing.T) {
	page := render(t, "Shop & Co", sample())
	if !strings.HasPrefix(page, "<!DOCTYPE html>") {
		t.Errorf("page does not start with <!DOCTYPE html>:\n%s", page)
	}
	for _, want := range []string{"<title>Shop &amp; Co</title>", "<h1>Shop &amp; Co</h1>"} {
		if !strings.Contains(page, want) {
			t.Errorf("page does not contain %q:\n%s", want, page)
		}
	}
}

func TestProductItems(t *testing.T) {
	page := render(t, "Corner Shop", sample())
	if n := strings.Count(page, `<ul class="products">`); n != 1 {
		t.Errorf(`found %d <ul class="products">, want 1`, n)
	}
	if strings.Contains(page, `class="empty"`) || strings.Contains(page, "No products.") {
		t.Errorf("page with products shows the empty message:\n%s", page)
	}
	got := items(t, page)
	want := []struct {
		name, price string
		out         bool
	}{
		{`<span class="name">Mug</span>`, `<span class="price">$12.50</span>`, false},
		{`<span class="name">Candle</span>`, `<span class="price">$8.99</span>`, true},
		{`<span class="name">Tea towel</span>`, `<span class="price">$0.05</span>`, false},
	}
	if len(got) != len(want) {
		t.Fatalf("found %d <li> items, want %d:\n%s", len(got), len(want), page)
	}
	for i, w := range want {
		if !strings.Contains(got[i], w.name) {
			t.Errorf("item %d = %q, want it to contain %q", i, got[i], w.name)
		}
		if !strings.Contains(got[i], w.price) {
			t.Errorf("item %d = %q, want it to contain %q", i, got[i], w.price)
		}
		marker := `<span class="out">out of stock</span>`
		if w.out && !strings.Contains(got[i], marker) {
			t.Errorf("item %d = %q, want it to contain %q", i, got[i], marker)
		}
		if !w.out && strings.Contains(got[i], "out of stock") {
			t.Errorf("item %d = %q, an in-stock product must not say out of stock", i, got[i])
		}
	}
}

func TestEmptyList(t *testing.T) {
	for _, products := range [][]Product{nil, {}} {
		page := render(t, "Corner Shop", products)
		if !strings.Contains(page, `<p class="empty">No products.</p>`) {
			t.Errorf("empty page does not contain the empty message:\n%s", page)
		}
		if strings.Contains(page, "<ul") || strings.Contains(page, "<li>") {
			t.Errorf("empty page must not contain a <ul or a <li>:\n%s", page)
		}
		if !strings.Contains(page, "<h1>Corner Shop</h1>") {
			t.Errorf("empty page does not contain the heading:\n%s", page)
		}
	}
}

func TestEscapesNames(t *testing.T) {
	products := []Product{
		{Name: "<script>alert(1)</script>", PriceCents: 100, InStock: true},
		{Name: "Salt & Pepper", PriceCents: 250, InStock: true},
	}
	page := render(t, "Corner Shop", products)
	if strings.Contains(page, "<script>alert(1)</script>") {
		t.Errorf("page contains the unescaped name <script>alert(1)</script>:\n%s", page)
	}
	got := items(t, page)
	want := []string{
		`<span class="name">&lt;script&gt;alert(1)&lt;/script&gt;</span>`,
		`<span class="name">Salt &amp; Pepper</span>`,
	}
	if len(got) != len(want) {
		t.Fatalf("found %d <li> items, want %d:\n%s", len(got), len(want), page)
	}
	for i, w := range want {
		if !strings.Contains(got[i], w) {
			t.Errorf("item %d = %q, want it to contain %q", i, got[i], w)
		}
	}
}
