# Task: storefront product-list page

Implement `FormatPrice` and `ProductList` in `templates/templates.go` (standard library only).

`FormatPrice(cents int) string` gives a dollar sign, the dollars, a dot and two digits of cents, with no thousands separators: 1250 is `$12.50`, 5 is `$0.05`, 0 is `$0.00`, 100000 is `$1000.00`. Prices are never negative.

`ProductList(title string, products []Product) (string, error)` returns one HTML page:
- Build it with the package `html/template` (the test checks that templates.go imports it).
- The page starts with `<!DOCTYPE html>`.
- The title appears twice: `<title>TITLE</title>` and `<h1>TITLE</h1>`.
- With products: exactly one `<ul class="products">` holding one `<li>...</li>` per product, in the order given. Write `<li>` with no attributes.
- Each `<li>` contains `<span class="name">NAME</span>` and `<span class="price">PRICE</span>`, where PRICE is `FormatPrice(PriceCents)`.
- A product with `InStock == false` also has `<span class="out">out of stock</span>` inside its `<li>`. The words `out of stock` must not appear in the `<li>` of an in-stock product.
- With no products (nil or empty slice): no `<ul` and no `<li>` anywhere; instead the page has `<p class="empty">No products.</p>`. Neither `class="empty"` nor the words `No products.` may appear when there are products.
- The title and the names are escaped by the template: the name `<script>alert(1)</script>` comes out as `&lt;script&gt;alert(1)&lt;/script&gt;` and `Salt & Pepper` as `Salt &amp; Pepper`.
- Spaces and line breaks between tags are up to you.
- Do not import the `handlers` package.

Check with: go test ./templates/
Edit only templates/templates.go. Do not edit the test file.
