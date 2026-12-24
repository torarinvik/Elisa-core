package retainedsyntax

import (
	"bytes"
	"elisacore/src/ast"
	"elisacore/src/lexer"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// IncludedText is the code that an include splices inside a declaration.
type IncludedText struct {
	Code string
	// Lines tells where the lines of Code stand. A comment added between them changes it and
	// leaves Code alone.
	Lines []IncludedLines
}

// IncludedLines are lines of code that follow each other: in the declaration's own file counted
// from the declaration, in an included file by their number there.
type IncludedLines struct {
	File        string
	First, Many int
}

// SameLines reports whether the code stands where it stood, apart from a move of the declaration.
func (t IncludedText) SameLines(other IncludedText) bool { return slices.Equal(t.Lines, other.Lines) }

// LineMove says that the lines of a file from Line on moved by Delta.
type LineMove struct {
	File        string
	Line, Delta int
}

// Moves tells how the lines of the same code moved from T to MOVED. The declaration stood at OLD
// and stands at CURRENT.
func (t IncludedText) Moves(moved IncludedText, old, current lexer.Pos) []LineMove {
	place := func(runs []IncludedLines, declared lexer.Pos) []LineMove {
		var lines []LineMove
		for _, run := range runs {
			first := run.First
			if run.File == declared.File {
				first += declared.Line
			}
			for i := range run.Many {
				lines = append(lines, LineMove{File: run.File, Line: first + i})
			}
		}
		return lines
	}
	before, after := place(t.Lines, old), place(moved.Lines, current)
	var moves []LineMove
	deltas := map[string]int{}
	for i, line := range before {
		if i >= len(after) || after[i].File != line.File {
			return nil
		}
		delta := after[i].Line - line.Line
		if last, known := deltas[line.File]; !known || last != delta {
			deltas[line.File] = delta
			moves = append(moves, LineMove{line.File, line.Line, delta})
		}
	}
	return moves
}

// IncludedTails returns, for each declaration, the code an include splices
// inside it. Spans stops a declaration at the first `#line` directive in its
// text, since text past a directive usually belongs to the declarations of the
// file it opens. But a struct whose fields, or a function whose body, come from
// an included file continues past that directive, and its span alone would not
// change when only the included file did. The tail runs from that directive to
// the next declaration's start, and keeps only code: directives, blank lines,
// `#` comments and `"""` comment blocks are dropped, so a comment edited at the
// top of an included file changes no tail. PLACE gives the file that a directive names as the
// declarations name it.
func IncludedTails(decls []ast.Decl, src []byte, place func(string) string) []IncludedText {
	starts := make([]int, 0, len(decls))
	for _, d := range decls {
		starts = append(starts, DeclSourceStart(d, src))
	}
	sort.Ints(starts)
	out := make([]IncludedText, len(decls))
	for i, d := range decls {
		start := DeclSourceStart(d, src)
		end := len(src)
		if k := sort.SearchInts(starts, start+1); k < len(starts) {
			end = starts[k]
		}
		if start < 0 || start > end || end > len(src) {
			continue
		}
		span := src[start:end]
		if k := bytes.Index(span, []byte("\n#line ")); k >= 0 {
			out[i] = codeLines(span[k+1:], d.Pos(), place)
		}
	}
	return out
}

// codeLines keeps the lines of text that are neither blank, `#` comments or
// directives, nor inside a `"""` comment block, and where they stand.
func codeLines(text []byte, declared lexer.Pos, place func(string) string) IncludedText {
	var code strings.Builder
	var lines []IncludedLines
	file, number := "", 0 // where the line at hand stands
	inRun := false        // whether the last code line and this one belong together
	inComment := false
	quotes := []byte(`"""`)
	for len(text) > 0 {
		line := text
		if k := bytes.IndexByte(text, '\n'); k >= 0 {
			line, text = text[:k+1], text[k+1:]
		} else {
			text = nil
		}
		if directive, ok := bytes.CutPrefix(line, []byte("#line ")); ok {
			digits, name, _ := strings.Cut(strings.TrimSpace(string(directive)), " ")
			if parsed, err := strconv.Atoi(digits); err == nil {
				file, number, inRun = place(name), parsed, false
				if file == declared.File {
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
			if last := len(lines) - 1; inRun && lines[last].First+lines[last].Many == number {
				lines[last].Many++
			} else {
				lines = append(lines, IncludedLines{file, number, 1})
			}
			inRun = true
		}
		number++
	}
	return IncludedText{Code: code.String(), Lines: lines}
}
