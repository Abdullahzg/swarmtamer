# Task: draw the Corner Shop logo

Draw two images by hand, as SVG files in the project root, for a small online shop called "Corner Shop": `logo.svg`, the logo, and `favicon.svg`, a small icon that is still clear at 32 by 32 pixels. There is no Go code to write. Make them look good: a simple, friendly picture in a few flat colours, with shapes that line up.

Rules for both files (checked by `logo_test.go`):
- The file is well-formed XML in UTF-8 with one root element `svg` in the SVG namespace: `<svg xmlns="http://www.w3.org/2000/svg" ...>`.
- The file is self-contained. It has no `<script`, `<image` or `<foreignObject` element, no `href` attribute and no `url(...)` that points to an `http` or `https` address, and the text `data:` appears nowhere in it (so no data URIs). `url(#id)` is fine.
- The shape elements are `rect`, `circle`, `ellipse`, `path`, `polygon`, `line` and `polyline`.

`logo.svg`:
- The root element has exactly `viewBox="0 0 256 256"`. The file is at most 6000 bytes.
- It has a `<title>` element with text in it.
- It has at least 4 shape elements.
- It has at least one `<text>` element whose text contains `Corner Shop`, in one piece.

`favicon.svg`:
- The root element has exactly `viewBox="0 0 32 32"`. The file is at most 1500 bytes.
- It has at least 2 shape elements.

Check with: go test ./...
Edit only logo.svg and favicon.svg (both are new files). Do not edit the test file.
