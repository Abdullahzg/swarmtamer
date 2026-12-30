// Package setup wires the governor into agent tools and takes it out again.
//
// Settings files belong to the user. They are edited as text: the file keeps
// its own indentation, line endings, key order and spelling of every value,
// and only our entries are added or removed. Nothing here re-encodes a whole
// document.
package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// node is one JSON value and where it sits in the source text.
type node struct {
	kind       byte // 'o' object, 'a' array, 's' string, 'v' any other value
	start, end int  // the value's text is src[start:end]
	keys       []keySpan
	elems      []*node // array elements, or object values (parallel to keys)
	str        string  // decoded text of a string
}

type keySpan struct {
	name       string
	start, end int
}

// member returns the value of the last member called name (the one JSON
// readers use when a key is repeated) and its index.
func (n *node) member(name string) (*node, int) {
	if n == nil || n.kind != 'o' {
		return nil, -1
	}
	for i := len(n.keys) - 1; i >= 0; i-- {
		if n.keys[i].name == name {
			return n.elems[i], i
		}
	}
	return nil, -1
}

// elemStart is where element i begins, including its key in an object.
func (n *node) elemStart(i int) int {
	if n.kind == 'o' {
		return n.keys[i].start
	}
	return n.elems[i].start
}

type parser struct {
	src []byte
	pos int
}

// parseJSON reads a document that json.Valid has already accepted, so the
// scanner only has to find where things are.
func parseJSON(src []byte) (*node, error) {
	if !json.Valid(src) {
		var v any
		err := json.Unmarshal(src, &v)
		if err == nil {
			err = errors.New("not valid JSON")
		}
		return nil, err
	}
	p := &parser{src: src}
	n := p.value()
	if n == nil {
		return nil, errors.New("not valid JSON")
	}
	return n, nil
}

func (p *parser) ws() {
	for p.pos < len(p.src) {
		switch p.src[p.pos] {
		case ' ', '\t', '\r', '\n':
			p.pos++
		default:
			return
		}
	}
}

func (p *parser) value() *node {
	p.ws()
	if p.pos >= len(p.src) {
		return nil
	}
	n := &node{start: p.pos}
	switch p.src[p.pos] {
	case '{':
		n.kind = 'o'
		p.pos++
		for {
			p.ws()
			if p.src[p.pos] == '}' {
				p.pos++
				break
			}
			if p.src[p.pos] == ',' {
				p.pos++
				continue
			}
			k := p.value() // a string
			p.ws()
			p.pos++ // the colon
			v := p.value()
			n.keys = append(n.keys, keySpan{name: k.str, start: k.start, end: k.end})
			n.elems = append(n.elems, v)
		}
	case '[':
		n.kind = 'a'
		p.pos++
		for {
			p.ws()
			if p.src[p.pos] == ']' {
				p.pos++
				break
			}
			if p.src[p.pos] == ',' {
				p.pos++
				continue
			}
			n.elems = append(n.elems, p.value())
		}
	case '"':
		n.kind = 's'
		p.pos++
		for p.src[p.pos] != '"' {
			if p.src[p.pos] == '\\' {
				p.pos++
			}
			p.pos++
		}
		p.pos++
		json.Unmarshal(p.src[n.start:p.pos], &n.str)
	default:
		n.kind = 'v'
		for p.pos < len(p.src) && !strings.ContainsRune(",]} \t\r\n", rune(p.src[p.pos])) {
			p.pos++
		}
	}
	n.end = p.pos
	return n
}

// edit replaces src[start:end] with text.
type edit struct {
	start, end int
	text       string
}

// apply makes the edits, which must not overlap.
func apply(src []byte, edits []edit) []byte {
	sort.SliceStable(edits, func(i, j int) bool { return edits[i].start < edits[j].start })
	var out bytes.Buffer
	pos := 0
	for _, e := range edits {
		if e.start < pos {
			continue // overlapping: the earlier, wider edit wins
		}
		out.Write(src[pos:e.start])
		out.WriteString(e.text)
		pos = e.end
	}
	out.Write(src[pos:])
	return out.Bytes()
}

// removeElems returns the edits that take the listed elements out of an
// array or object, commas included, leaving the text around them untouched.
func removeElems(n *node, drop map[int]bool) []edit {
	total := len(n.elems)
	if len(drop) == 0 || total == 0 {
		return nil
	}
	if len(drop) >= total {
		return []edit{{n.start + 1, n.end - 1, ""}} // nothing left: [] or {}
	}
	var out []edit
	for i := 0; i < total; i++ {
		if !drop[i] {
			continue
		}
		j := i
		for j+1 < total && drop[j+1] {
			j++
		}
		if i > 0 {
			// From the end of the element before the run to the end of the run:
			// that takes the comma in front with it.
			out = append(out, edit{n.elems[i-1].end, n.elems[j].end, ""})
		} else {
			// A run at the start: up to where the first kept element begins.
			out = append(out, edit{n.elemStart(0), n.elemStart(j + 1), ""})
		}
		i = j
	}
	return out
}

// style is how a document is laid out, so additions match it.
type style struct {
	nl   string
	unit string
}

func styleOf(src []byte, top *node) style {
	st := style{nl: "\n", unit: "  "}
	if bytes.Contains(src, []byte("\r\n")) {
		st.nl = "\r\n"
	}
	// The indentation of the first member of the top object is one unit.
	if top != nil && top.kind == 'o' && len(top.keys) > 0 {
		at := top.keys[0].start
		i := at
		for i > 0 && (src[i-1] == ' ' || src[i-1] == '\t') {
			i--
		}
		if i > 0 && src[i-1] == '\n' && i < at {
			st.unit = string(src[i:at])
		}
	}
	return st
}

// ov is an object we write: keys in the order given.
type ov []kv

type kv struct {
	k string
	v any
}

// render writes a value of ours (ov, []any, string, int, bool) as JSON text
// whose inner lines are indented for a value that sits at the given depth.
func render(v any, depth int, st style) string {
	in := strings.Repeat(st.unit, depth+1)
	out := strings.Repeat(st.unit, depth)
	switch x := v.(type) {
	case ov:
		if len(x) == 0 {
			return "{}"
		}
		var b strings.Builder
		b.WriteString("{")
		for i, m := range x {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(st.nl + in + quote(m.k) + ": " + render(m.v, depth+1, st))
		}
		b.WriteString(st.nl + out + "}")
		return b.String()
	case []any:
		if len(x) == 0 {
			return "[]"
		}
		// A list of plain strings stays on one line, as people write them.
		plain := true
		for _, e := range x {
			if _, ok := e.(string); !ok {
				plain = false
			}
		}
		var b strings.Builder
		b.WriteString("[")
		for i, e := range x {
			if i > 0 {
				b.WriteString(",")
			}
			if plain {
				if i > 0 {
					b.WriteString(" ")
				}
				b.WriteString(quote(e.(string)))
			} else {
				b.WriteString(st.nl + in + render(e, depth+1, st))
			}
		}
		if !plain {
			b.WriteString(st.nl + out)
		}
		b.WriteString("]")
		return b.String()
	case string:
		return quote(x)
	case int:
		return fmt.Sprint(x)
	case bool:
		return fmt.Sprint(x)
	}
	return "null"
}

func quote(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(s)
	return strings.TrimRight(b.String(), "\n")
}

// appendElems returns the edit that adds texts as the last elements of an
// array or object whose own depth is depth. Each text is already rendered
// for depth+1.
func appendElems(n *node, depth int, texts []string, st style) edit {
	in := strings.Repeat(st.unit, depth+1)
	sep := "," + st.nl + in
	if len(n.elems) > 0 {
		last := n.elems[len(n.elems)-1].end
		return edit{last, last, sep + strings.Join(texts, sep)}
	}
	return edit{n.start + 1, n.end - 1, st.nl + in + strings.Join(texts, sep) + st.nl + strings.Repeat(st.unit, depth)}
}
