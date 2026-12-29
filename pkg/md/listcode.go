package md

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const (
	tabWidth      = 4
	minItemIndent = 2
)

var (
	listItemRegex = regexp.MustCompile(`^[ \t]*(?:[-*+]|\d+\.)[ \t]+`)
	fenceRegex    = regexp.MustCompile("^[ \t]*(`{3,}|~{3,})[ \t]*([^`]*)$")

	// Placeholders are wrapped in characters from the private use area.
	placeholderRegex = regexp.MustCompile(`\x{E000}(\d+)\x{E001}`)
)

// listCode holds the fenced code blocks found in lists.
//
// Blackfriday reads the content of most list items as inline text and turns the
// code blocks in there into inline code. They are swapped for a placeholder
// before the text is parsed, and are put back after it is rendered.
type listCode struct {
	lines  []string
	out    []string
	blocks []string
	inList bool
	inText bool // a list can't start in the middle of a paragraph
}

// extract replaces the code blocks in lists with placeholders.
func (lc *listCode) extract(md string) string {
	lc.lines = strings.Split(md, "\n")

	for i := 0; i < len(lc.lines); i++ {
		line := lc.lines[i]
		indented := indentWidth(line) >= tabWidth

		marker := listItemRegex.FindString(line)
		if marker != "" && !indented && !lc.inText {
			lc.inList = true
		}

		fence := fenceRegex.FindStringSubmatch(line[len(marker):])
		if fence == nil || (indented && !lc.inList) {
			lc.addText(i, marker != "" || indented)
			continue
		}

		end := closingFence(lc.lines, i+1, fence[1])
		if lc.inList && end < len(lc.lines) {
			lc.addBlock(i, end, marker, fence[2])
		} else {
			end = min(end, len(lc.lines)-1)
			lc.out = append(lc.out, lc.lines[i:end+1]...)
		}
		lc.inText = false
		i = end
	}

	return strings.Join(lc.out, "\n")
}

// addText adds a line that has no code block. A line after a blank line
// ends the list unless it is an item or is indented.
func (lc *listCode) addText(i int, inItem bool) {
	line := lc.lines[i]

	if !isBlank(line) && !inItem && lc.isAfterBlank(i) {
		lc.inList = false
	}
	lc.inText = !lc.inList && !isBlank(line) && !strings.HasPrefix(line, "#")
	lc.out = append(lc.out, line)
}

// addBlock adds a placeholder for the code block between the given lines.
func (lc *listCode) addBlock(start, end int, marker, info string) {
	next := end + 1
	for next < len(lc.lines) && isBlank(lc.lines[next]) {
		next++
	}
	isLast := next == len(lc.lines) || !listItemRegex.MatchString(lc.lines[next])

	if marker == "" {
		if isLast && indentWidth(lc.lines[start]) == 0 && lc.isAfterBlank(start) {
			lc.inList = false // the block comes after the list
		} else {
			// The placeholder has to follow the text of the item.
			lc.out = trimBlankLines(lc.out)
		}
	}

	indent := blockIndent(lc.lines[start], marker)
	block := codeMacro(info, lc.lines[start+1:end], indent)
	lc.out = append(lc.out, fmt.Sprintf("%s\uE000%d\uE001", marker, len(lc.blocks)))

	// Text without indentation right after the block isn't a part of the item.
	if isLast && next == end+1 && next < len(lc.lines) && indentWidth(lc.lines[next]) < minItemIndent {
		if strings.ContainsAny(lc.lines[next][:1], "#>|") {
			lc.out = append(lc.out, "")
			lc.inList = false
		} else {
			block += "\n"
		}
	}
	lc.blocks = append(lc.blocks, block)
}

func (lc *listCode) isAfterBlank(i int) bool {
	return i == 0 || isBlank(lc.lines[i-1])
}

// restore puts the code blocks back as Jira macros. It reports false
// if the renderer has dropped one of them, together with raw HTML for instance.
func (lc *listCode) restore(wiki string) (string, bool) {
	var found int
	wiki = placeholderRegex.ReplaceAllStringFunc(wiki, func(s string) string {
		n, err := strconv.Atoi(placeholderRegex.FindStringSubmatch(s)[1])
		if err != nil || n >= len(lc.blocks) {
			return s
		}
		found++
		return lc.blocks[n]
	})
	return wiki, found == len(lc.blocks)
}

func codeMacro(info string, lines []string, indent int) string {
	var b strings.Builder

	b.WriteString("{code")
	if lang := strings.Fields(info); len(lang) > 0 && !strings.ContainsAny(lang[0], "{}|") {
		b.WriteString(":language=" + lang[0])
	}
	b.WriteString("}\n")
	for _, line := range lines {
		b.WriteString(trimIndent(line, indent) + "\n")
	}
	b.WriteString("{code}")

	return b.String()
}

// closingFence returns the line that closes a code block, or len(lines).
func closingFence(lines []string, from int, fence string) int {
	for i := from; i < len(lines); i++ {
		s := strings.TrimSpace(lines[i])
		if len(s) >= len(fence) && strings.Trim(s, fence[:1]) == "" {
			return i
		}
	}
	return len(lines)
}

func isBlank(s string) bool {
	return strings.TrimSpace(s) == ""
}

func trimBlankLines(lines []string) []string {
	for len(lines) > 0 && isBlank(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// blockIndent returns the indentation of a code block that may start
// on the same line as the list item.
func blockIndent(line, marker string) int {
	pad := strings.Map(func(r rune) rune {
		if r == '\t' {
			return r
		}
		return ' '
	}, marker)
	return indentWidth(pad + line[len(marker):])
}

// indentWidth returns the number of columns before the text of a line.
func indentWidth(line string) int {
	var width int
	for _, c := range line {
		switch c {
		case ' ':
			width++
		case '\t':
			width += tabWidth - width%tabWidth
		default:
			return width
		}
	}
	return width
}

// trimIndent removes up to the given number of columns from the start of a line.
func trimIndent(line string, width int) string {
	var col int
	for i, c := range line {
		if col >= width || (c != ' ' && c != '\t') {
			return line[i:]
		}
		if c == '\t' {
			col += tabWidth - col%tabWidth
		} else {
			col++
		}
		if col > width {
			return strings.Repeat(" ", col-width) + line[i+1:]
		}
	}
	return ""
}
