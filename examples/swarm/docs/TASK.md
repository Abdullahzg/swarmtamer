# Task: document the money package

This project is a small Go package, `money` (module `docs`, file `money/money.go`). It does exact arithmetic on amounts of money held as whole cents: it parses text such as "12.50", formats amounts, adds them, multiplies by a quantity and takes a percentage. The code and its tests are finished and correct. The documentation is missing, and writing it is the task.

Read `money/money.go`, then write two Markdown files in the project root. Describe what the code really does; do not invent features.

`README.md`:
- It has these four headings, each alone on its line, exactly as written here: `# money`, `## Install`, `## Usage`, `## Rounding`.
- It has at least one fenced code block that opens with three backticks followed by `go` and holds a short usage example.
- The `## Rounding` section explains how `Percent` rounds.
- It is at least 120 words long.

`API.md`:
- It has the heading `# API`, alone on its line.
- It documents EVERY exported identifier of package `money`: types, functions, methods, constants and variables. The test reads them from `money/money.go`.
- For each identifier there is a line that has the name alone in backticks and, after it on the same line, at least three words of description, for example: ``- `Parse` reads an amount from text.``
- Write a method as `Type.Method` or as just `Method`. A signature inside the backticks, or a description on the next line, does not count.

Check with: go test ./...
Edit only README.md and API.md (both are new files). Do not edit the test file. Do not change anything in money/ either.
