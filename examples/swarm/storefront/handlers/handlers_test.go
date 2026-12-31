package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// sample returns three products in an order that is not sorted by id.
func sample() []Product {
	return []Product{
		{ID: 3, Name: "Tea towel", PriceCents: 450, InStock: true},
		{ID: 1, Name: "Mug", PriceCents: 1250, InStock: true},
		{ID: 2, Name: "Candle", PriceCents: 899, InStock: false},
	}
}

func do(t *testing.T, h http.Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func wantStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d (body %q)", rec.Code, want, rec.Body.String())
	}
}

// wantJSON checks the Content-Type header and decodes the body into v.
func wantJSON(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("body is not the expected JSON: %v (body %q)", err, rec.Body.String())
	}
}

func TestHealthz(t *testing.T) {
	rec := do(t, New(sample()), http.MethodGet, "/healthz")
	wantStatus(t, rec, http.StatusOK)
	if got := strings.TrimSpace(rec.Body.String()); got != "ok" {
		t.Errorf("body = %q, want %q", got, "ok")
	}
}

func TestListProductsSortedByID(t *testing.T) {
	in := sample()
	rec := do(t, New(in), http.MethodGet, "/products")
	wantStatus(t, rec, http.StatusOK)
	var got []Product
	wantJSON(t, rec, &got)
	want := []Product{
		{ID: 1, Name: "Mug", PriceCents: 1250, InStock: true},
		{ID: 2, Name: "Candle", PriceCents: 899, InStock: false},
		{ID: 3, Name: "Tea towel", PriceCents: 450, InStock: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("products = %+v, want %+v", got, want)
	}
	if !reflect.DeepEqual(in, sample()) {
		t.Errorf("New changed the slice it was given: %+v", in)
	}
}

func TestListProductsEmpty(t *testing.T) {
	for _, in := range [][]Product{nil, {}} {
		rec := do(t, New(in), http.MethodGet, "/products")
		wantStatus(t, rec, http.StatusOK)
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Errorf("Content-Type = %q, want application/json", ct)
		}
		if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
			t.Errorf("body = %q, want %q", got, "[]")
		}
	}
}

func TestGetProduct(t *testing.T) {
	rec := do(t, New(sample()), http.MethodGet, "/products/2")
	wantStatus(t, rec, http.StatusOK)
	var got map[string]any
	wantJSON(t, rec, &got)
	want := map[string]any{
		"id":          float64(2),
		"name":        "Candle",
		"price_cents": float64(899),
		"in_stock":    false,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("product = %v, want %v", got, want)
	}
}

func TestGetProductNotFound(t *testing.T) {
	h := New(sample())
	for _, path := range []string{"/products/99", "/products/0", "/products/-1", "/products/abc", "/products/2x"} {
		t.Run(path, func(t *testing.T) {
			rec := do(t, h, http.MethodGet, path)
			wantStatus(t, rec, http.StatusNotFound)
			var got map[string]string
			wantJSON(t, rec, &got)
			want := map[string]string{"error": "product not found"}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("body = %v, want %v", got, want)
			}
		})
	}
}

func TestWrongMethod(t *testing.T) {
	h := New(sample())
	for _, path := range []string{"/healthz", "/products", "/products/1"} {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
			if rec := do(t, h, method, path); rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s %s: status = %d, want 405", method, path, rec.Code)
			}
		}
	}
}

func TestUnknownPath(t *testing.T) {
	h := New(sample())
	for _, path := range []string{"/", "/nope", "/healthz/extra", "/products/1/reviews"} {
		if rec := do(t, h, http.MethodGet, path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
}
