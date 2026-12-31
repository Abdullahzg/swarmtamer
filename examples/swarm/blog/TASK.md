# Task: Markdown to HTML

Implement `func HTML(src string) string` in `render/render.go` (standard library only).
The tests compare the output as exact strings, so follow this format exactly.

Blocks. Split `src` into lines on `\n`. A marker counts only at the very start of a line.
- A blank line (empty, or only spaces and tabs) ends the paragraph or list in progress.
- A line starting with `# `, `## ` or `### ` (one to three `#`, then a space) is a heading: `<h1>TEXT</h1>`, `<h2>TEXT</h2>` or `<h3>TEXT</h3>`. It ends the paragraph or list in progress. `#### x` and `#x` are ordinary text.
- A line starting with `- ` is a list item; it ends the paragraph in progress. Items on consecutive lines form one list: a line `<ul>`, one line `<li>TEXT</li>` per item, a line `</ul>`. `-x` is ordinary text.
- Any other line is paragraph text; it ends the list in progress. The lines of one paragraph are each trimmed, then joined with one space: `<p>TEXT</p>`.
- TEXT is the rest of the line after the marker (or the joined paragraph), trimmed with `strings.TrimSpace` and then converted by the inline rules below.
- Every output line ends with `\n`. `HTML("# Hi\n\nsome\ntext\n- a\n- b")` is `"<h1>Hi</h1>\n<p>some text</p>\n<ul>\n<li>a</li>\n<li>b</li>\n</ul>\n"`. Input without any block gives `""`.

Inline rules. Scan TEXT from left to right and look at what starts at the current position:
1. A backtick. If another backtick comes later: `<code>X</code>`. X, the text between the two, is only escaped: nothing is interpreted inside a code span.
2. Two stars `**`. If another `**` comes later: `<strong>X</strong>`, where X is the text up to the nearest such `**`.
3. One star `*` (two stars in a row are always rule 2). If another `*` comes later: `<em>X</em>`, where X is the text up to the nearest such `*`.
4. `[`. If the next `]` after it is directly followed by `(` and a `)` comes after that: `<a href="URL">X</a>`. X is the text between `[` and `]`; URL, the text between `(` and the nearest `)`, is only escaped.
5. Any other character is copied, escaped as `html.EscapeString` does it (`&` `<` `>` `"` `'` become `&amp;` `&lt;` `&gt;` `&#34;` `&#39;`).
- In rules 2, 3 and 4, X is itself converted by these inline rules (so `**a *b* c**` is `<strong>a <em>b</em> c</strong>`).
- When the "if" of rule 1, 2, 3 or 4 is not met, the marker itself (the backtick, both stars of `**`, the `*` or the `[`) is copied as plain text and scanning goes on right after it: `**oops` stays `**oops`, `2 * 3` stays `2 * 3`, `[x] y` stays `[x] y`.

Check with: go test ./render/
Edit only render/render.go. Do not edit the test file.
