package render

import "testing"

type testCase struct {
	name string
	in   string
	want string
}

func run(t *testing.T, cases []testCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := HTML(c.in); got != c.want {
				t.Errorf("HTML(%q)\n got: %q\nwant: %q", c.in, got, c.want)
			}
		})
	}
}

func TestParagraphs(t *testing.T) {
	run(t, []testCase{
		{"empty input", "", ""},
		{"only blank lines", "\n  \n\t\n", ""},
		{"one line", "Hello world", "<p>Hello world</p>\n"},
		{"trailing newline", "Hello world\n", "<p>Hello world</p>\n"},
		{"lines are joined with a space", "one\ntwo\nthree\n", "<p>one two three</p>\n"},
		{"lines are trimmed", "  one  \n\ttwo\n", "<p>one two</p>\n"},
		{"blank line separates", "first\n\nsecond\n", "<p>first</p>\n<p>second</p>\n"},
		{"many blank lines", "\n\nfirst\n\n \n\nsecond\n\n", "<p>first</p>\n<p>second</p>\n"},
	})
}

func TestHeadings(t *testing.T) {
	run(t, []testCase{
		{"level 1", "# One", "<h1>One</h1>\n"},
		{"level 2", "## Two", "<h2>Two</h2>\n"},
		{"level 3", "### Three", "<h3>Three</h3>\n"},
		{"one after another", "# One\n## Two\n### Three\n", "<h1>One</h1>\n<h2>Two</h2>\n<h3>Three</h3>\n"},
		{"text is trimmed", "#   Spaced out  ", "<h1>Spaced out</h1>\n"},
		{"ends a paragraph", "before\n# Title\nafter", "<p>before</p>\n<h1>Title</h1>\n<p>after</p>\n"},
		{"four hashes are text", "#### Four", "<p>#### Four</p>\n"},
		{"no space is text", "#NoSpace", "<p>#NoSpace</p>\n"},
		{"hash inside a line is text", "issue # 5", "<p>issue # 5</p>\n"},
	})
}

func TestLists(t *testing.T) {
	run(t, []testCase{
		{"one item", "- a", "<ul>\n<li>a</li>\n</ul>\n"},
		{"three items", "- a\n- b\n- c\n", "<ul>\n<li>a</li>\n<li>b</li>\n<li>c</li>\n</ul>\n"},
		{"item text is trimmed", "-   a  ", "<ul>\n<li>a</li>\n</ul>\n"},
		{"blank line splits a list", "- a\n\n- b", "<ul>\n<li>a</li>\n</ul>\n<ul>\n<li>b</li>\n</ul>\n"},
		{
			"between paragraphs without blank lines",
			"to buy:\n- milk\n- eggs\nthat is all",
			"<p>to buy:</p>\n<ul>\n<li>milk</li>\n<li>eggs</li>\n</ul>\n<p>that is all</p>\n",
		},
		{"heading ends a list", "- a\n## B\n- c", "<ul>\n<li>a</li>\n</ul>\n<h2>B</h2>\n<ul>\n<li>c</li>\n</ul>\n"},
		{"dash without a space is text", "-not a list", "<p>-not a list</p>\n"},
		{"dash inside a line is text", "a - b", "<p>a - b</p>\n"},
		{
			"example from TASK.md",
			"# Hi\n\nsome\ntext\n- a\n- b",
			"<h1>Hi</h1>\n<p>some text</p>\n<ul>\n<li>a</li>\n<li>b</li>\n</ul>\n",
		},
	})
}

func TestInline(t *testing.T) {
	run(t, []testCase{
		{"bold", "a **b** c", "<p>a <strong>b</strong> c</p>\n"},
		{"italic", "a *b* c", "<p>a <em>b</em> c</p>\n"},
		{"code", "run `go test` now", "<p>run <code>go test</code> now</p>\n"},
		{"link", "see [the docs](/docs/intro) now", "<p>see <a href=\"/docs/intro\">the docs</a> now</p>\n"},
		{"several in one line", "**a** and *b* and `c`", "<p><strong>a</strong> and <em>b</em> and <code>c</code></p>\n"},
		{"two bold spans", "**a** then **b**", "<p><strong>a</strong> then <strong>b</strong></p>\n"},
		{"italic inside bold", "**a *b* c**", "<p><strong>a <em>b</em> c</strong></p>\n"},
		{"code inside bold", "**run `x`**", "<p><strong>run <code>x</code></strong></p>\n"},
		{"bold inside link text", "[**go** home](/)", "<p><a href=\"/\"><strong>go</strong> home</a></p>\n"},
		{"in a heading", "## The `HTML` func", "<h2>The <code>HTML</code> func</h2>\n"},
		{"in a list item", "- **bold** item\n- [link](/x)", "<ul>\n<li><strong>bold</strong> item</li>\n<li><a href=\"/x\">link</a></li>\n</ul>\n"},
		{"across joined paragraph lines", "a **b\nc** d", "<p>a <strong>b c</strong> d</p>\n"},
	})
}

func TestEscaping(t *testing.T) {
	run(t, []testCase{
		{"angle brackets and ampersand", "a < b & c > d", "<p>a &lt; b &amp; c &gt; d</p>\n"},
		{"quotes", `say "hi" to Bob's cat`, "<p>say &#34;hi&#34; to Bob&#39;s cat</p>\n"},
		{"raw html", "<script>alert(1)</script>", "<p>&lt;script&gt;alert(1)&lt;/script&gt;</p>\n"},
		{"in a heading", "# Tom & Jerry", "<h1>Tom &amp; Jerry</h1>\n"},
		{"in a list item", "- 1 < 2", "<ul>\n<li>1 &lt; 2</li>\n</ul>\n"},
		{"inside bold", "**a & b**", "<p><strong>a &amp; b</strong></p>\n"},
		{"in a link", `[R&D](/search?q=a&b="c")`, "<p><a href=\"/search?q=a&amp;b=&#34;c&#34;\">R&amp;D</a></p>\n"},
	})
}

func TestCodeSpans(t *testing.T) {
	run(t, []testCase{
		{"nothing is interpreted inside", "`**x** *y* [z](u)`", "<p><code>**x** *y* [z](u)</code></p>\n"},
		{"content is escaped", "`<b> & </b>`", "<p><code>&lt;b&gt; &amp; &lt;/b&gt;</code></p>\n"},
		{"stars after a code span still work", "`a*b` and *c*", "<p><code>a*b</code> and <em>c</em></p>\n"},
		{"two code spans", "`a` and `b`", "<p><code>a</code> and <code>b</code></p>\n"},
	})
}

func TestUnclosedMarkers(t *testing.T) {
	run(t, []testCase{
		{"single star", "2 * 3 = 6", "<p>2 * 3 = 6</p>\n"},
		{"double star", "**oops", "<p>**oops</p>\n"},
		{"backtick", "a ` b", "<p>a ` b</p>\n"},
		{"open bracket", "a [b c", "<p>a [b c</p>\n"},
		{"bracket without a url", "[note] (later)", "<p>[note] (later)</p>\n"},
		{"bracket at the start", "[x] y", "<p>[x] y</p>\n"},
		{"url without a closing paren", "[a](b", "<p>[a](b</p>\n"},
		{"plain brackets before a link", "[x] and [y](/z)", "<p>[x] and <a href=\"/z\">y</a></p>\n"},
		{"markers do not pair across blocks", "*a\n\nb*", "<p>*a</p>\n<p>b*</p>\n"},
	})
}

func TestDocument(t *testing.T) {
	in := "# Corner Shop news\n" +
		"\n" +
		"We are *open* again,\n" +
		"**every day** from 8 to 8.\n" +
		"\n" +
		"## New this week\n" +
		"- Fresh `sourdough` bread\n" +
		"- Tea & biscuits\n" +
		"- A [price list](/prices?week=12&sort=name)\n" +
		"\n" +
		"### Note\n" +
		"Prices < 1.00 are not listed.\n"
	want := "<h1>Corner Shop news</h1>\n" +
		"<p>We are <em>open</em> again, <strong>every day</strong> from 8 to 8.</p>\n" +
		"<h2>New this week</h2>\n" +
		"<ul>\n" +
		"<li>Fresh <code>sourdough</code> bread</li>\n" +
		"<li>Tea &amp; biscuits</li>\n" +
		"<li>A <a href=\"/prices?week=12&amp;sort=name\">price list</a></li>\n" +
		"</ul>\n" +
		"<h3>Note</h3>\n" +
		"<p>Prices &lt; 1.00 are not listed.</p>\n"
	if got := HTML(in); got != want {
		t.Errorf("HTML(document)\n got: %q\nwant: %q", got, want)
	}
}
