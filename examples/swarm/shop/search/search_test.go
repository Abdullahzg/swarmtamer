package search_test

import (
	"testing"

	"shop/search"
)

// catalog is added to the index in this order, which is neither the ID order
// nor the name order.
var catalog = []search.Product{
	{ID: "p6", Name: "Travel Mug", Description: "Bigger travel mug, 500ml."},
	{ID: "p2", Name: "Glass Bottle", Description: "Clear glass with a steel cap."},
	{ID: "p7", Name: "Tea Strainer", Description: "Fine mesh; fits a mug or teapot."},
	{ID: "p1", Name: "Steel Water Bottle", Description: "Keeps drinks cold. 750ml, stainless-steel body."},
	{ID: "p5", Name: "Coffee Grinder", Description: "Burr grinder, stainless steel."},
	{ID: "p3", Name: "Travel Mug", Description: "Insulated steel bottle alternative for coffee."},
	{ID: "p4", Name: "Bottle Brush", Description: "Cleans any bottle or mug."},
}

// expect checks that got is exactly the products with the wanted IDs, in
// that order, with the fields they were added with.
func expect(t *testing.T, query string, got []search.Product, products []search.Product, wantIDs []string) {
	t.Helper()
	byID := make(map[string]search.Product)
	for _, p := range products {
		byID[p.ID] = p
	}
	gotIDs := make([]string, 0, len(got))
	for _, p := range got {
		gotIDs = append(gotIDs, p.ID)
	}
	if len(got) != len(wantIDs) {
		t.Fatalf("Search(%q) returned %v, want %v", query, gotIDs, wantIDs)
	}
	for i, id := range wantIDs {
		if got[i].ID != id {
			t.Fatalf("Search(%q) returned %v, want %v", query, gotIDs, wantIDs)
		}
		if got[i] != byID[id] {
			t.Errorf("Search(%q) result %d is %+v, want the product as added: %+v", query, i, got[i], byID[id])
		}
	}
}

func TestSearch(t *testing.T) {
	cases := []struct {
		name  string
		query string
		want  []string // expected product IDs, in order
	}{
		{name: "one word in a name", query: "grinder", want: []string{"p5"}},
		// p4, p2 and p1 have the word in the name and sort by name; p3 has
		// it only in the description.
		{name: "upper-case query, name matches first, then by name", query: "BOTTLE", want: []string{"p4", "p2", "p1", "p3"}},
		// p1 matches both words in the name, p2 one, p3 none; p4 and p5
		// lack one of the words.
		{name: "every word must match and more name matches rank first", query: "steel bottle", want: []string{"p1", "p2", "p3"}},
		{name: "the order of the query words does not matter", query: "bottle steel", want: []string{"p1", "p2", "p3"}},
		{name: "prefix match, same name falls back to the id", query: "trav", want: []string{"p3", "p6"}},
		// p3 and p6 match both words in the name; p7 has "mug" only in the
		// description; p4 has no word that starts with "t".
		{name: "a one-letter prefix", query: "mug t", want: []string{"p3", "p6", "p7"}},
		{name: "the middle of a word does not match", query: "ottle", want: nil},
		{name: "a query word longer than the word does not match", query: "bottles", want: nil},
		// The query words are "stainless" and "steel". p1 has "steel" in the
		// name; p5 has both words only in the description.
		{name: "punctuation splits words", query: "stainless-steel", want: []string{"p1", "p5"}},
		{name: "digits are part of a word", query: "750", want: []string{"p1"}},
		{name: "punctuation in the query is ignored", query: "bottle, brush!", want: []string{"p4"}},
		{name: "no product matches", query: "kettle", want: nil},
		{name: "empty query", query: "", want: nil},
		{name: "query with no words", query: "  ,;-!  ", want: nil},
	}
	ix := search.New()
	for _, p := range catalog {
		ix.Add(p)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			expect(t, tc.query, ix.Search(tc.query), catalog, tc.want)
		})
	}
}

func TestAddReplacesProductWithSameID(t *testing.T) {
	ix := search.New()
	ix.Add(search.Product{ID: "k1", Name: "Red Kettle", Description: "Whistles when ready."})
	ix.Add(search.Product{ID: "k2", Name: "Kettle Descaler", Description: "For any kettle."})
	ix.Add(search.Product{ID: "k1", Name: "Blue Teapot", Description: "Holds one litre."})
	current := []search.Product{
		{ID: "k1", Name: "Blue Teapot", Description: "Holds one litre."},
		{ID: "k2", Name: "Kettle Descaler", Description: "For any kettle."},
	}
	expect(t, "kettle", ix.Search("kettle"), current, []string{"k2"})
	expect(t, "teapot", ix.Search("teapot"), current, []string{"k1"})
	expect(t, "red", ix.Search("red"), current, nil)
	expect(t, "whistles", ix.Search("whistles"), current, nil)
}
