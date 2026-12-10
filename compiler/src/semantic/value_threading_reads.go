package semantic

import (
	"strconv"
	"strings"

	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// What a statement reads for the value-threading move check (value_threading_moves.go),
// and the source spelling of the rewrite its diagnostic suggests.

// valueThreadStatementReads lists the expressions a statement reads itself, leaving out its
// nested bodies and value blocks, which the walk enters on its own.
func valueThreadStatementReads(stmt ast.Stmt) []ast.Expr {
	var reads []ast.Expr
	addValue := func(value ast.Expr) {
		if _, isBlock := value.(*ast.ExprBlock); value != nil && !isBlock {
			reads = append(reads, value)
		}
	}
	addTarget := func(target ast.Expr) {
		if _, isName := target.(*ast.Ident); !isName {
			reads = append(reads, target)
		}
	}
	switch s := stmt.(type) {
	case *ast.ExprStmt:
		addValue(s.Expr)
	case *ast.AssignStmt:
		addValue(s.Value)
		addTarget(s.Target)
	case *ast.AugAssignStmt:
		addValue(s.Value)
		addTarget(s.Target)
	case *ast.TupleBindStmt:
		addValue(s.Value)
		targets := &ast.TupleExpr{Position: s.Position}
		for _, name := range s.Names {
			targets.Elems = append(targets.Elems, &ast.Ident{Position: name.Position, Name: name.Name})
		}
		reads = append(reads, targets)
	case *ast.VarDeclStmt:
		addValue(s.Value)
	case *ast.DiscardStmt:
		addValue(s.Value)
	case *ast.ReturnStmt:
		if s.Value != nil {
			reads = append(reads, s.Value)
		}
	case *ast.IfStmt:
		reads = append(reads, s.Cond)
	case *ast.WhileStmt:
		reads = append(reads, s.Cond)
	case *ast.ForStmt:
		for _, bound := range []ast.Expr{s.Start, s.End, s.Step} {
			if bound != nil {
				reads = append(reads, bound)
			}
		}
	case *ast.IterForStmt:
		reads = append(reads, s.Source)
	case *ast.ParallelForStmt:
		reads = append(reads, s.Source)
	case *ast.MatchStmt:
		reads = append(reads, s.Value)
	}
	return reads
}

// valueThreadFirstUse is the position of the first read of name inside expr.
func valueThreadFirstUse(expr ast.Expr, name string) (lexer.Pos, bool) {
	var parts []ast.Expr
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Position, e.Name == name
	case *ast.CallExpr:
		parts = append([]ast.Expr{e.Func}, e.Args...)
	case *ast.FieldExpr:
		parts = []ast.Expr{e.Object}
	case *ast.IndexExpr:
		parts = []ast.Expr{e.Object, e.Index}
	case *ast.SliceExpr:
		parts = []ast.Expr{e.Object, e.Start, e.End}
	case *ast.BinaryExpr:
		parts = []ast.Expr{e.Left, e.Right}
	case *ast.UnaryExpr:
		parts = []ast.Expr{e.Operand}
	case *ast.AddrOfExpr:
		parts = []ast.Expr{e.Operand}
	case *ast.MoveExpr:
		parts = []ast.Expr{e.Operand}
	case *ast.ParenExpr:
		parts = []ast.Expr{e.Inner}
	case *ast.CastExpr:
		parts = []ast.Expr{e.Operand}
	case *ast.ListLitExpr:
		parts = e.Elems
	case *ast.TupleExpr:
		parts = e.Elems
	case *ast.StructLitExpr:
		parts = e.Args
	case *ast.TernaryExpr:
		parts = []ast.Expr{e.Cond, e.Value, e.Alt}
	}
	for _, part := range parts {
		if part == nil {
			continue
		}
		if at, found := valueThreadFirstUse(part, name); found {
			return at, true
		}
	}
	return lexer.Pos{}, false
}

// valueThreadRender spells a simple expression as written; "…" stands for anything else.
func valueThreadRender(expr ast.Expr) string {
	var out strings.Builder
	valueThreadRenderInto(expr, &out)
	return out.String()
}

func valueThreadRenderInto(expr ast.Expr, out *strings.Builder) {
	switch e := expr.(type) {
	case *ast.Ident:
		out.WriteString(strings.ReplaceAll(e.Name, ".", "::"))
	case *ast.IntLit:
		if value, err := strconv.ParseInt(e.Value, 0, 64); err == nil {
			out.WriteString(strconv.FormatInt(value, 10))
		} else {
			out.WriteString(e.Value)
		}
	case *ast.FloatLit:
		out.WriteString(e.Value)
	case *ast.BoolLit:
		out.WriteString(strconv.FormatBool(e.Value))
	case *ast.StringLit:
		out.WriteString(e.Value)
	case *ast.FieldExpr:
		valueThreadRenderInto(e.Object, out)
		out.WriteByte('.')
		out.WriteString(e.Field)
	case *ast.IndexExpr:
		valueThreadRenderInto(e.Object, out)
		out.WriteByte('[')
		valueThreadRenderInto(e.Index, out)
		out.WriteByte(']')
	case *ast.ParenExpr:
		out.WriteByte('(')
		valueThreadRenderInto(e.Inner, out)
		out.WriteByte(')')
	case *ast.AddrOfExpr:
		out.WriteByte('&')
		valueThreadRenderInto(e.Operand, out)
	case *ast.UnaryExpr:
		switch e.Op {
		case lexer.TOKEN_MINUS:
			out.WriteByte('-')
		case lexer.TOKEN_NOT:
			out.WriteString("not ")
		}
		valueThreadRenderInto(e.Operand, out)
	case *ast.CastExpr:
		// `value.u8()` is a conversion written as a method call.
		target, isNamed := e.Target.(*ast.NamedType)
		if e.Origin != ast.CastExprOriginPostfixShorthand || !isNamed {
			out.WriteString("…")
			return
		}
		valueThreadRenderInto(e.Operand, out)
		out.WriteString("." + target.Name + "()")
	case *ast.CallExpr:
		valueThreadRenderInto(e.Func, out)
		out.WriteByte('(')
		for index, arg := range e.Args {
			if index > 0 {
				out.WriteString(", ")
			}
			valueThreadRenderInto(arg, out)
		}
		out.WriteByte(')')
	default:
		out.WriteString("…")
	}
}
