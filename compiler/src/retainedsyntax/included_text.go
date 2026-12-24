package retainedsyntax

import (
	"bytes"
	"elisacore/src/ast"
	"elisacore/src/lexer"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// IncludedText is the code that an include splices inside a declaration.
type IncludedText struct {
	Code string
	// Lines tells where the lines of Code stand: in the declaration's own file counted from
	// the declaration, in an included file by their number there. A comment added between them
	// changes it and leaves Code alone.
	Lines string
}

// IncludedTails returns, for each declaration, the code an include splices
// inside it. Spans stops a declaration at the first `#line` directive in its
// text, since text past a directive usually belongs to the declarations of the
// file it opens. But a struct whose fields, or a function whose body, come from
// an included file continues past that directive, and its span alone would not
// change when only the included file did. The tail runs from that directive to
// the next declaration's start, and keeps only code: directives, blank lines,
// `#` comments and `"""` comment blocks are dropped, so a comment edited at the
// top of an included file changes no tail.
func IncludedTails(decls []ast.Decl, src []byte) []IncludedText {
	starts := make([]int, 0, len(decls))
	for _, d := range decls {
		starts = append(starts, DeclSourceStart(d))
	}
	sort.Ints(starts)
	out := make([]IncludedText, len(decls))
	for i, d := range decls {
		start := DeclSourceStart(d)
		end := len(src)
		if k := sort.SearchInts(starts, start+1); k < len(starts) {
			end = starts[k]
		}
		if start < 0 || start > end || end > len(src) {
			continue
		}
		span := src[start:end]
		if k := bytes.Index(span, []byte("\n#line ")); k >= 0 {
			out[i] = codeLines(span[k+1:], d.Pos())
		}
	}
	return out
}

// codeLines keeps the lines of text that are neither blank, `#` comments or
// directives, nor inside a `"""` comment block, and where they stand.
func codeLines(text []byte, declared lexer.Pos) IncludedText {
	var code, lines strings.Builder
	file, number := "", 0   // where the line at hand stands
	inRun, next := false, 0 // whether the last code line and this one belong together, and its number
	inComment := false
	quotes := []byte(`"""`)
	for len(text) > 0 {
		line := text
		if k := bytes.IndexByte(text, '\n'); k >= 0 {
			line, text = text[:k+1], text[k+1:]
		} else {
			text = nil
		}
		if place, ok := bytes.CutPrefix(line, []byte("#line ")); ok {
			digits, name, _ := strings.Cut(strings.TrimSpace(string(place)), " ")
			if parsed, err := strconv.Atoi(digits); err == nil {
				file, number, inRun = name, parsed, false
				if name == declared.File {
					number -= declared.Line
				}
				continue
			}
		}
		trimmed := bytes.TrimSpace(line)
		switch {
		case inComment:
			inComment = !bytes.Contains(trimmed, quotes)
		case bytes.HasPrefix(trimmed, quotes):
			inComment = bytes.Count(trimmed, quotes) == 1
		case len(trimmed) == 0 || trimmed[0] == '#':
		default:
			code.Write(line)
			if !inRun || number != next {
				fmt.Fprintf(&lines, "%s:%d\n", file, number)
			}
			inRun, next = true, number+1
		}
		number++
	}
	return IncludedText{Code: code.String(), Lines: lines.String()}
}
