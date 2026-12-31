package logo

import (
	"encoding/xml"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"
)

const svgNS = "http://www.w3.org/2000/svg"

// shapes are the elements that count as shape elements.
var shapes = map[string]bool{
	"rect": true, "circle": true, "ellipse": true, "path": true,
	"polygon": true, "line": true, "polyline": true,
}

// svgFile is what the tests need to know about one SVG file.
type svgFile struct {
	name    string
	raw     string   // the file as it is on disk
	root    xml.Name // name of the root element
	viewBox string   // viewBox attribute of the root element
	shapes  int      // number of shape elements
	titles  []string // text of every <title> element
	texts   []string // text of every <text> element, its children included
}

// load reads and parses the file. It fails the test if the file is missing
// or is not well-formed XML with a single root element.
func load(t *testing.T, name string) svgFile {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatalf("cannot read %s: %v", name, err)
	}
	f := svgFile{name: name, raw: string(data)}

	type collector struct {
		depth int
		text  strings.Builder
	}
	var open []*collector // <title> and <text> elements that are not closed yet
	depth, roots := 0, 0
	dec := xml.NewDecoder(strings.NewReader(f.raw))
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("%s is not well-formed XML: %v", name, err)
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			depth++
			if depth == 1 {
				roots++
				f.root = tok.Name
				for _, a := range tok.Attr {
					if a.Name.Space == "" && a.Name.Local == "viewBox" {
						f.viewBox = a.Value
					}
				}
			}
			if tok.Name.Space != svgNS {
				continue
			}
			if shapes[tok.Name.Local] {
				f.shapes++
			}
			if tok.Name.Local == "title" || tok.Name.Local == "text" {
				open = append(open, &collector{depth: depth})
			}
		case xml.CharData:
			for _, c := range open {
				c.text.Write(tok)
			}
		case xml.EndElement:
			if n := len(open); n > 0 && open[n-1].depth == depth {
				text := strings.Join(strings.Fields(open[n-1].text.String()), " ")
				if tok.Name.Local == "title" {
					f.titles = append(f.titles, text)
				} else {
					f.texts = append(f.texts, text)
				}
				open = open[:n-1]
			}
			depth--
		}
	}
	if roots != 1 {
		t.Fatalf("%s has %d root elements, want 1", name, roots)
	}
	return f
}

// checkRoot checks the root element, the viewBox and the file size.
func checkRoot(t *testing.T, f svgFile, viewBox string, maxBytes int) {
	t.Helper()
	if f.root.Local != "svg" || f.root.Space != svgNS {
		t.Errorf("%s: root element is <%s> in namespace %q, want <svg> in namespace %q",
			f.name, f.root.Local, f.root.Space, svgNS)
	}
	if f.viewBox != viewBox {
		t.Errorf("%s: viewBox = %q, want %q", f.name, f.viewBox, viewBox)
	}
	if len(f.raw) > maxBytes {
		t.Errorf("%s is %d bytes, want at most %d", f.name, len(f.raw), maxBytes)
	}
}

func TestLogoFile(t *testing.T) {
	checkRoot(t, load(t, "logo.svg"), "0 0 256 256", 6000)
}

func TestLogoContent(t *testing.T) {
	f := load(t, "logo.svg")
	hasTitle := false
	for _, title := range f.titles {
		if title != "" {
			hasTitle = true
		}
	}
	if !hasTitle {
		t.Errorf("logo.svg has no <title> element with text")
	}
	if f.shapes < 4 {
		t.Errorf("logo.svg has %d shape elements, want at least 4", f.shapes)
	}
	hasName := false
	for _, text := range f.texts {
		if strings.Contains(text, "Corner Shop") {
			hasName = true
		}
	}
	if !hasName {
		t.Errorf("logo.svg has no <text> element that contains %q; found %q", "Corner Shop", f.texts)
	}
}

func TestFaviconFile(t *testing.T) {
	checkRoot(t, load(t, "favicon.svg"), "0 0 32 32", 1500)
}

func TestFaviconContent(t *testing.T) {
	f := load(t, "favicon.svg")
	if f.shapes < 2 {
		t.Errorf("favicon.svg has %d shape elements, want at least 2", f.shapes)
	}
}

var (
	externalHref = regexp.MustCompile(`href\s*=\s*["']\s*http`)
	externalURL  = regexp.MustCompile(`url\(\s*["']?\s*http`)
)

func TestSelfContained(t *testing.T) {
	for _, name := range []string{"logo.svg", "favicon.svg"} {
		lower := strings.ToLower(load(t, name).raw)
		for _, banned := range []string{"<script", "<image", "<foreignobject", "data:"} {
			if strings.Contains(lower, banned) {
				t.Errorf("%s contains %q", name, banned)
			}
		}
		if externalHref.MatchString(lower) {
			t.Errorf("%s has an href that points to an http address", name)
		}
		if externalURL.MatchString(lower) {
			t.Errorf("%s has a url(...) that points to an http address", name)
		}
	}
}
