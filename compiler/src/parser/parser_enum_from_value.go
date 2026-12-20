package parser

import (
	"strings"

	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// `Kind.from_value(raw)` is the checked conversion from an integer to a const enum: the
// member of `Kind` whose value is `raw`, or `null` when no member has that value. Elisa has
// no static methods, so the parser rewrites the call to a function it synthesizes beside
// the caller, once per module and spelling of `Kind`:
//
//	def Native__SignalKind__from_value(raw: i64) -> Native::SignalKind?:
//	    return Native::SignalKind.Given if raw == Native::SignalKind.Given.i64()
//	    return Native::SignalKind.Stale if raw == Native::SignalKind.Stale.i64()
//	    return null
//
// The body only compares `raw` with each member's own value in the enum's storage type, so
// it never reinterprets an integer as the enum, and a sparse enum's gaps are refused. `raw`
// has the storage type the enum declares with `of`, or `i64` when it declares none. The
// enum must be declared earlier in the compilation unit, and a name that several const
// enums with different members share must be qualified by its module; otherwise the call
// is left as written and fails to resolve. The function is synthesized only when a call
// names it, so programs that never convert are unchanged. Mirrors stage1's
// parser_enum_from_value.elisa.

const enumValueConversionField = "from_value"

// constEnumRecord is what the conversion needs of a const enum parsed so far.
type constEnumRecord struct {
	at      lexer.Pos // the declaration, with no width: where its conversion is placed
	name    string
	owner   string // the enclosing module's path, "." separated; "" at file scope
	storage string // the `of` type's name; "" when the enum declares none
	members []string
}

func (p *Parser) recordConstEnum(decl *ast.ConstEnumDecl, owner string) {
	storage := ""
	if named, ok := decl.Storage.(*ast.NamedType); ok && named != nil {
		storage = named.Name
	}
	members := make([]string, len(decl.Members))
	for index, member := range decl.Members {
		members[index] = member.Name
	}
	at := decl.Position
	at.EndLine, at.EndCol, at.EndOffset = at.Line, at.Col, at.Offset
	p.constEnums = append(p.constEnums, constEnumRecord{at: at, name: decl.Name, owner: owner, storage: storage, members: members})
}

func sameConstEnumShape(first, second constEnumRecord) bool {
	if first.storage != second.storage || len(first.members) != len(second.members) {
		return false
	}
	for index := range first.members {
		if first.members[index] != second.members[index] {
			return false
		}
	}
	return true
}

// constEnumNamed finds the const enum the "."-joined path `qualified` denotes: the one its
// module qualifier names, or any of those sharing its name when they agree on members and
// storage.
func (p *Parser) constEnumNamed(qualified string) (constEnumRecord, bool) {
	qualifier, name := "", qualified
	if index := strings.LastIndex(qualified, "."); index >= 0 {
		qualifier, name = qualified[:index], qualified[index+1:]
	}
	var candidates []constEnumRecord
	for _, record := range p.constEnums {
		if record.name == name {
			candidates = append(candidates, record)
		}
	}
	if len(candidates) == 0 {
		return constEnumRecord{}, false
	}
	var qualifiedMatches []constEnumRecord
	for _, record := range candidates {
		if qualifier != "" && record.owner == qualifier {
			qualifiedMatches = append(qualifiedMatches, record)
		}
	}
	if len(qualifiedMatches) == 1 {
		return qualifiedMatches[0], true
	}
	for _, record := range candidates[1:] {
		if !sameConstEnumShape(candidates[0], record) {
			return constEnumRecord{}, false
		}
	}
	return candidates[0], true
}

func isBuiltinIntegerName(name string) bool {
	switch name {
	case "i8", "i16", "i32", "i64", "isize", "u8", "u16", "u32", "u64", "usize":
		return true
	}
	return false
}

// enumValueConversionCallee rewrites `Head.from_value` to the conversion synthesized for
// `Head`, building it on first use. Any other callee is returned unchanged, so a function
// or method named `from_value` still resolves.
func (p *Parser) enumValueConversionCallee(callee ast.Expr) ast.Expr {
	field, ok := callee.(*ast.FieldExpr)
	if !ok || field == nil || field.Safe || field.Field != enumValueConversionField {
		return callee
	}
	head, ok := field.Object.(*ast.Ident)
	if !ok || head == nil {
		return callee
	}
	record, found := p.constEnumNamed(head.Name)
	if !found {
		return callee
	}
	storage := record.storage
	if storage == "" {
		storage = "i64"
	}
	if !isBuiltinIntegerName(storage) {
		return callee
	}
	pos := field.Position
	segments := strings.Split(head.Name, ".")
	functionName := strings.Join(segments, "__") + "__" + enumValueConversionField
	key := p.currentModule + "\x00" + functionName
	if !p.valueConversions[key] {
		if p.valueConversions == nil {
			p.valueConversions = map[string]bool{}
		}
		p.valueConversions[key] = true
		// The synthesized nodes sit where the enum is declared, with no width: at the call
		// they would lie inside the calling function, and an analysis that keys a node by
		// its span would take one of them for the call's own nodes.
		p.pendingDecls = append(p.pendingDecls, synthesizeEnumValueConversion(record.at, functionName, head.Name, record.members, storage))
	}
	return &ast.Ident{Position: pos, Name: functionName}
}

func synthesizeEnumValueConversion(pos lexer.Pos, functionName, enumName string, members []string, storage string) *ast.FuncDecl {
	spelling := strings.ReplaceAll(enumName, ".", "::")
	if spelling == enumName {
		spelling = ""
	}
	enumHead := func() ast.Expr { return &ast.Ident{Position: pos, Name: enumName} }
	member := func(name string) ast.Expr { return &ast.FieldExpr{Position: pos, Object: enumHead(), Field: name} }
	body := make([]ast.Stmt, 0, len(members)+1)
	for _, name := range members {
		// return Head.Member if raw == Head.Member.storage()
		memberValue := &ast.CastExpr{Position: pos, Operand: member(name), Target: &ast.NamedType{Position: pos, Name: storage}, Origin: ast.CastExprOriginPostfixShorthand}
		body = append(body, &ast.IfStmt{
			Position: pos,
			Cond:     &ast.BinaryExpr{Position: pos, Op: lexer.TOKEN_EQEQ, Left: &ast.Ident{Position: pos, Name: "raw"}, Right: memberValue},
			Then:     []ast.Stmt{&ast.ReturnStmt{Position: pos, Value: member(name)}},
		})
	}
	body = append(body, &ast.ReturnStmt{Position: pos, Value: &ast.NullLit{Position: pos}})
	return &ast.FuncDecl{
		Position:   pos,
		Name:       functionName,
		Params:     []ast.ParamDecl{{Position: pos, Name: "raw", Type: &ast.NamedType{Position: pos, Name: storage}}},
		ReturnType: &ast.OptionalTypeExpr{Position: pos, Value: &ast.NamedType{Position: pos, Name: enumName, Spelling: spelling}},
		Body:       body,
	}
}

// restoreEnumConversionState rebuilds, from a reused prefix's declarations, the const enums
// and synthesized conversions that a full parse would have recorded by that point.
func (p *Parser) restoreEnumConversionState(decls []ast.Decl, module string) {
	for _, decl := range decls {
		switch typed := decl.(type) {
		case *ast.ConstEnumDecl:
			p.recordConstEnum(typed, module)
		case *ast.FuncDecl:
			if strings.HasSuffix(typed.Name, "__"+enumValueConversionField) {
				if p.valueConversions == nil {
					p.valueConversions = map[string]bool{}
				}
				p.valueConversions[module+"\x00"+typed.Name] = true
			}
		case *ast.NamespaceDecl:
			if typed.Module && !typed.Const {
				p.restoreEnumConversionState(typed.Decls, typed.Name)
			}
		}
	}
}
