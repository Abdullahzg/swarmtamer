package ui

import (
	"strings"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
)

// logoHeight is the number of rows of a big letter.
const logoHeight = 5

// glyphs are the big letters of the start banner: solid block letters, five
// rows each, plain ASCII, so every terminal can show them and the name reads
// from far away. Only the letters the name needs.
var glyphs = map[rune][logoHeight]string{
	'S': {` #####`, `##    `, ` #### `, `    ##`, `##### `},
	'W': {`##   ##`, `##   ##`, `## # ##`, `#######`, ` ## ## `},
	'A': {` #### `, `##  ##`, `######`, `##  ##`, `##  ##`},
	'R': {`##### `, `##  ##`, `##### `, `## ## `, `##  ##`},
	'M': {`##   ##`, `### ###`, `#######`, `## # ##`, `##   ##`},
	'T': {`######`, `  ##  `, `  ##  `, `  ##  `, `  ##  `},
	'E': {`######`, `##    `, `##### `, `##    `, `######`},
}

const cLogo = "\x1b[1;36m"

// LogoRows draws name in big letters, logoHeight rows of the same width. It
// returns nil when the name holds a letter that has no big form.
func LogoRows(name string) []string {
	rows := make([]string, logoHeight)
	for i, r := range strings.ToUpper(name) {
		g, ok := glyphs[r]
		if !ok {
			return nil
		}
		for j := range rows {
			if i > 0 {
				rows[j] += " "
			}
			rows[j] += g[j]
		}
	}
	return rows
}

// Logo is the start banner: the name in big letters, then what the program
// is for and its version. In a terminal narrower than the letters (o.Width)
// the name is written plainly instead. It ends with an empty line.
func Logo(o Options) string {
	const indent = "  "
	version := "v" + brand.Version
	var b strings.Builder
	rows := LogoRows(brand.Name)
	wide := 0
	if len(rows) > 0 {
		wide = len(rows[0])
	}
	if wide == 0 || (o.Width > 0 && wide > o.Width) {
		b.WriteString(o.paint(cLogo, brand.Title) + "\n")
		wide = 0
	} else {
		b.WriteString("\n") // the letters stand clear of the command line above them
		for _, r := range rows {
			b.WriteString(o.paint(cLogo, strings.TrimRight(r, " ")) + "\n")
		}
	}
	b.WriteString("\n" + indent + o.paint(cBold, brand.Tagline) + "\n")
	// The version sits at the right end of the letters when there is room.
	gap := wide - len(indent) - len(brand.Promise) - len(version)
	if gap < 3 {
		gap = 3
	}
	b.WriteString(indent + brand.Promise + strings.Repeat(" ", gap) + o.paint(cDim, version) + "\n\n")
	return b.String()
}
