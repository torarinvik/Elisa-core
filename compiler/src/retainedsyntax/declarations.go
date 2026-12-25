// Package retainedsyntax handles syntax-only declaration matching and position rebinding.
package retainedsyntax

import (
	"bytes"
	"elisacore/src/ast"
	"elisacore/src/lexer"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
)

func LineKey(p lexer.Pos) string {
	var digits [41]byte
	suffix := strconv.AppendInt(digits[:0], int64(p.Line), 10)
	suffix = append(suffix, ':')
	suffix = strconv.AppendInt(suffix, int64(p.Col), 10)
	var key strings.Builder
	key.Grow(len(p.File) + 1 + len(suffix))
	key.WriteString(p.File)
	key.WriteByte(':')
	key.Write(suffix)
	return key.String()
}

var retainedDeclType = reflect.TypeOf((*ast.Decl)(nil)).Elem()

// WalkDecls lists every declaration in source order, descending into
// declaration containers (modules, impls, conditional blocks) but not bodies.
func WalkDecls(file *ast.File) []ast.Decl {
	var out []ast.Decl
	var visit func(v reflect.Value)
	visit = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Interface, reflect.Pointer:
			if v.IsNil() {
				return
			}
			if v.Kind() == reflect.Pointer && v.CanInterface() {
				switch node := v.Interface().(type) {
				case *ast.FuncDecl:
					out = append(out, node)
					return
				case *ast.NamespaceDecl:
					out = append(out, node)
					for _, member := range node.Decls {
						visit(reflect.ValueOf(member))
					}
					return
				case ast.Decl:
					out = append(out, node)
				case *ast.Ident, *ast.IntLit, *ast.FloatLit, *ast.StringLit,
					*ast.CharLit, *ast.BoolLit, *ast.NullLit, *ast.ZeroedLit:
					return
				}
			}
			visit(v.Elem())
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				switch f := v.Field(i); f.Kind() {
				case reflect.Slice, reflect.Interface, reflect.Pointer:
					visit(f)
				}
			}
		case reflect.Slice:
			if v.Type().Elem().Kind() == reflect.Uint8 {
				return
			}
			if v.Type() == reflect.TypeFor[[]ast.Decl]() {
				for i := 0; i < v.Len(); i++ {
					visit(v.Index(i).Elem())
				}
				return
			}
			for i := 0; i < v.Len(); i++ {
				visit(v.Index(i))
			}
		}
	}
	if file == nil {
		return nil
	}
	for _, decl := range file.Decls {
		visit(reflect.ValueOf(decl))
	}
	return out
}

var retainedPosType = reflect.TypeOf(lexer.Pos{})

func ShiftPos(p lexer.Pos, marks map[string][][2]int) lexer.Pos {
	ms := marks[p.File]
	if len(ms) == 0 || p.Line == 0 {
		return p
	}
	d := 0
	for _, m := range ms {
		if p.Line >= m[0] {
			d = m[1]
		}
	}
	if d != 0 {
		p.Line += d
		if p.EndLine != 0 {
			p.EndLine += d
		}
	}
	return p
}

// Shifter moves the positions of an update's unchanged declarations by the line
// deltas of the edits above them, each syntax node once: a declaration made from
// others can share nodes with them. Byte offsets are left as they were: they
// index the expanded buffer, are never printed, and stay consistent within a
// declaration.
type Shifter struct {
	marks map[string][][2]int
	seen  map[shiftedNode]bool
}

// shiftedNode tells a structure from its first field, which has the same address.
type shiftedNode struct {
	kind    reflect.Type
	address uintptr
}

func NewShifter(marks map[string][][2]int) *Shifter {
	return &Shifter{marks: marks, seen: map[shiftedNode]bool{}}
}

// Decl moves every position inside a declaration.
func (s *Shifter) Decl(decl ast.Decl) {
	s.shift(decl, false)
}

// Nonfunction containers and their members are paired independently. Shift only
// this declaration's own positions so nested members are never shifted twice.
func (s *Shifter) DeclOwn(decl ast.Decl) {
	s.shift(decl, true)
}

func (s *Shifter) shift(decl ast.Decl, ownOnly bool) {
	root := reflect.ValueOf(decl).Pointer()
	var visit func(v reflect.Value)
	visit = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Pointer:
			if ownOnly && !v.IsNil() && v.Pointer() != root && v.Type().Implements(retainedDeclType) {
				return
			}
			if v.IsNil() {
				return
			}
			node := shiftedNode{v.Type(), v.Pointer()}
			if s.seen[node] {
				return
			}
			s.seen[node] = true
			visit(v.Elem())
		case reflect.Interface:
			if !v.IsNil() && v.Elem().Kind() == reflect.Pointer {
				visit(v.Elem())
			}
		case reflect.Struct:
			if v.Type() == retainedPosType {
				if v.CanSet() {
					v.Set(reflect.ValueOf(ShiftPos(v.Interface().(lexer.Pos), s.marks)))
				}
				return
			}
			for i := 0; i < v.NumField(); i++ {
				visit(v.Field(i))
			}
		case reflect.Slice, reflect.Array:
			for i := 0; i < v.Len(); i++ {
				visit(v.Index(i))
			}
		}
	}
	visit(reflect.ValueOf(decl))
}

// DeclSourceStart returns where the text of a declaration starts in SRC: at its annotations
// and the words before its keyword, as in `private linear struct`. Pos() names the keyword or
// a word near it. What stands before it would otherwise count as text of the declaration above.
func DeclSourceStart(d ast.Decl, src []byte) int {
	start := d.Pos().Offset
	var annotations []ast.Annotation
	switch d := d.(type) {
	case *ast.StructDecl:
		annotations = d.Annotations
	case *ast.EnumDecl:
		annotations = d.Annotations
	case *ast.FuncDecl:
		annotations = d.Annotations
	case *ast.StoreDecl:
		annotations = d.Annotations
	case *ast.ExternFuncDecl:
		annotations = d.Annotations
	case *ast.ExternVarDecl:
		annotations = d.Annotations
	case *ast.ExternTypeDecl:
		annotations = d.Annotations
	case *ast.ExportFuncDecl:
		annotations = d.Annotations
	case *ast.ImplDecl:
		annotations = d.Annotations
	}
	for _, annotation := range annotations {
		if offset := annotation.Position.Offset; offset >= 0 && offset < start {
			start = offset
		}
	}
	if start < 0 || start > len(src) {
		return start
	}
	line := bytes.LastIndexByte(src[:start], '\n') + 1
	lead := bytes.TrimLeft(src[line:start], " \t")
	for _, char := range lead {
		if (char < 'a' || char > 'z') && !bytes.ContainsRune([]byte(" \t@["), rune(char)) {
			return start // the declaration starts inside a line
		}
	}
	start -= len(lead)
	if len(annotations) != 0 && !bytes.HasPrefix(lead, []byte("@")) {
		// The list of `@[` may start on a later line.
		if list := bytes.TrimRight(src[:start], " \t\n"); bytes.HasSuffix(list, []byte("@[")) {
			start = len(list) - len("@[")
		}
	}
	return start
}

// inGeneratedSource reports whether the parser wrote D's source itself, as it does for the
// functions of a `typestate`. Such a source has a file name in angle brackets, and an offset in
// it says nothing about the user's source.
func inGeneratedSource(d ast.Decl) bool { return strings.HasPrefix(d.Pos().File, "<") }

// generatedText is the text of a declaration in a generated source. The bodies there follow from
// the headers and the struct, and a stored analysis does not keep them.
func generatedText(d ast.Decl) string {
	if fn, isFunction := d.(*ast.FuncDecl); isFunction {
		return Header(fn)
	}
	var b strings.Builder
	retainedWriteSyntax(&b, reflect.ValueOf(d).Elem())
	return b.String()
}

// sourceStarts returns in order where the declarations that stand in SRC start.
func sourceStarts(decls []ast.Decl, src []byte) []int {
	starts := make([]int, 0, len(decls))
	for _, d := range decls {
		if !inGeneratedSource(d) {
			starts = append(starts, DeclSourceStart(d, src))
		}
	}
	sort.Ints(starts)
	return starts
}

// Spans returns each declaration's source text: from its start to the
// next declaration's start in the expanded buffer (the last runs to the end).
// A container's span is therefore its own header, and comments and blank lines
// count as changes, so a declaration whose positions moved is re-analyzed.
func Spans(decls []ast.Decl, src []byte) []string {
	// A span runs to the next declaration start in the source, not in walk
	// order: synthesized declarations (machine expansions) are walked out of
	// source order, and a walk-order span would cover unrelated edits.
	starts := sourceStarts(decls, src)
	out := make([]string, len(decls))
	for i, d := range decls {
		if inGeneratedSource(d) {
			out[i] = generatedText(d)
			continue
		}
		start := DeclSourceStart(d, src)
		end := len(src)
		if k := sort.SearchInts(starts, start+1); k < len(starts) {
			end = starts[k]
		}
		if start < 0 || start > end || end > len(src) {
			out[i] = fmt.Sprintf("\x00unordered %d", i) // never equal: forces a fallback or splice
			continue
		}
		span := src[start:end]
		// The span stays in its own file region: text past a directive belongs to the
		// region the directive opens.
		if k := bytes.Index(span, []byte("\n#line ")); k >= 0 {
			span = span[:k+1]
		}
		// The first directive after a newline was already trimmed above, so
		// only a directive at the beginning of this span can remain. Avoid a
		// second scan of ordinary declaration text.
		if bytes.HasPrefix(span, []byte("#line ")) {
			out[i] = WithoutLineDirectives(span)
		} else {
			out[i] = string(span)
		}
	}
	return out
}

// WithoutLineDirectives drops include-splice `#line` directives from a
// span. They restate positions, which the update tracks per file from the
// declarations themselves; an edit above an include renumbers the directive
// that resumes the parent file without changing any declaration.
func WithoutLineDirectives(span []byte) string {
	if !bytes.Contains(span, []byte("#line ")) {
		return string(span)
	}
	var b strings.Builder
	b.Grow(len(span))
	for len(span) > 0 {
		line := span
		if k := bytes.IndexByte(span, '\n'); k >= 0 {
			line, span = span[:k+1], span[k+1:]
		} else {
			span = nil
		}
		if bytes.HasPrefix(line, []byte("#line ")) {
			continue
		}
		b.Write(line)
	}
	return b.String()
}

// SameDeclKind reports whether two declarations can be the same one
// across an edit: the same node type, and for functions the same name.
func SameDeclKind(a, b ast.Decl) bool {
	if reflect.TypeOf(a) != reflect.TypeOf(b) {
		return false
	}
	switch fa := a.(type) {
	case *ast.FuncDecl:
		return fa.Name == b.(*ast.FuncDecl).Name
	case *ast.ConstDecl:
		// By name, so an added const is not paired with the next one; the same for types.
		return fa.Name == b.(*ast.ConstDecl).Name
	case *ast.StructDecl:
		return fa.Name == b.(*ast.StructDecl).Name
	case *ast.ConstEnumDecl:
		return fa.Name == b.(*ast.ConstEnumDecl).Name
	case *ast.EnumDecl:
		return fa.Name == b.(*ast.EnumDecl).Name
	case *ast.GlobalDecl:
		return fa.Name == b.(*ast.GlobalDecl).Name
	case *ast.ExternFuncDecl:
		return fa.Name == b.(*ast.ExternFuncDecl).Name
	case *ast.UsingDecl:
		fb := b.(*ast.UsingDecl)
		return fa.Name == fb.Name && fa.Member == fb.Member && fa.Alias == fb.Alias
	case *ast.NamespaceDecl:
		// Many files add to one module, so the file counts too.
		fb := b.(*ast.NamespaceDecl)
		return fa.Name == fb.Name && fa.Extend == fb.Extend && fa.Position.File == fb.Position.File
	}
	return true
}
