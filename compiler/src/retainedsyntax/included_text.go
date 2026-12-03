package retainedsyntax

import (
	"bytes"
	"elisacore/src/ast"
	"sort"
	"strings"
)

// IncludedTails returns, for each declaration, the code an include splices
// inside it. Spans stops a declaration at the first `#line` directive in its
// text, since text past a directive usually belongs to the declarations of the
// file it opens. But a struct whose fields, or a function whose body, come from
// an included file continues past that directive, and its span alone would not
// change when only the included file did. The tail runs from that directive to
// the next declaration's start, and keeps only code: directives, blank lines,
// `#` comments and `"""` comment blocks are dropped, so a comment edited at the
// top of an included file changes no tail.
func IncludedTails(decls []ast.Decl, src []byte) []string {
	starts := make([]int, 0, len(decls))
	for _, d := range decls {
		starts = append(starts, DeclSourceStart(d))
	}
	sort.Ints(starts)
	out := make([]string, len(decls))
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
			out[i] = codeLines(span[k+1:])
		}
	}
	return out
}

// codeLines keeps the lines of text that are neither blank, `#` comments or
// directives, nor inside a `"""` comment block.
func codeLines(text []byte) string {
	var code strings.Builder
	inComment := false
	quotes := []byte(`"""`)
	for len(text) > 0 {
		line := text
		if k := bytes.IndexByte(text, '\n'); k >= 0 {
			line, text = text[:k+1], text[k+1:]
		} else {
			text = nil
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
		}
	}
	return code.String()
}
