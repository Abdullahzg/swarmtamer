# Task: search

Implement the product search in `search.go`: New, Add and Search.
Edit only search.go. Do not edit the test file.
Check with: go test ./search/

Rules:
- Words: split text at every character that is not an ASCII letter or digit, and lower-case
  the pieces. "Stainless-steel, 750ml" has the words stainless, steel and 750ml.
- Add(p) stores a product. Adding a product whose ID is already stored replaces the old one
  (its old name and description no longer match anything).
- Search(query) splits the query into words the same way. A query with no words ("" or only
  spaces and punctuation) returns no products.
- A product matches when every query word is a prefix of at least one word of its Name or
  of its Description ("bot" and "bottle" match "Bottle"; "ottle" and "bottles" do not).
  The order of the query words does not matter.
- Order of the results:
  1. more name matches first, where a product's name matches are the number of query words
     that are a prefix of some word of its Name (a query word found only in the Description
     adds nothing; a word that appears twice in the query counts twice);
  2. then by Name, ascending (Go's < on strings);
  3. then by ID, ascending (Go's < on strings).
- Results are the products exactly as they were added (same ID, Name and Description).
- When nothing matches, return an empty result (nil or an empty slice).
