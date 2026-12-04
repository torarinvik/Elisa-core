package semantic

import (
	"maps"

	"elisacore/src/ast"
	"elisacore/src/astscan"
)

// A callee's `requires` may read a field of a parameter:
//
//	def retry_round(retry: (inversion: Inversion, round: u32)) -> i32:
//	    requires retry.round > 0
//
// At a call that writes the argument as a tuple or struct literal in place,
// `retry_round((inversion: inversion, round: round))`, that field is the literal's own element,
// the caller's `round`. The literal as a whole has no scalar form, so substituting it for the
// parameter left `(inversion, round).round` outside what the provers read, and the caller's facts
// about `round` (a loop's range, a branch's guard) never reached the precondition. Each such
// field read is therefore given a name of its own bound to the element, so the provers read it
// as they read an argument passed directly.

// projectLiteralArgumentFields returns clause with each read of a field of a literal argument
// replaced by a name of its own, and subst with that name bound to the element. A parameter
// the clause no longer names after this is dropped from the returned subst. Without such a read
// it returns clause and subst unchanged.
func (a *Analyzer) projectLiteralArgumentFields(clause ast.Expr, subst map[string]ast.Expr) (ast.Expr, map[string]ast.Expr) {
	fieldsByParameter := map[string]map[string]ast.Expr{}
	for name, argument := range subst {
		if fields := a.literalArgumentFields(argument); len(fields) != 0 {
			fieldsByParameter[name] = fields
		}
	}
	if len(fieldsByParameter) == 0 {
		return clause, subst
	}
	projections := map[ast.Expr]ast.Expr{}
	elements := map[string]ast.Expr{}
	astscan.Walk(clause, func(node any) {
		read, ok := node.(*ast.FieldExpr)
		if !ok || read == nil || read.Safe {
			return
		}
		parameter, ok := stripOptimizationParens(read.Object).(*ast.Ident)
		if !ok || parameter == nil {
			return
		}
		element, ok := fieldsByParameter[parameter.Name][read.Field]
		if !ok {
			return
		}
		// A dot never occurs in a source name, so the projected name cannot meet one.
		name := parameter.Name + "." + read.Field
		elements[name] = element
		projections[read] = &ast.Ident{Position: read.Position, Name: name}
	}, map[uintptr]bool{})
	if len(projections) == 0 {
		return clause, subst
	}
	projected := substituteIdentsMemo(clause, nil, projections)
	extended := maps.Clone(subst)
	maps.Copy(extended, elements)
	stillNamed := map[string]bool{}
	visitExprIdentNames(projected, func(name string) { stillNamed[name] = true })
	for name := range fieldsByParameter {
		if !stillNamed[name] {
			delete(extended, name)
		}
	}
	return projected, extended
}

// literalArgumentFields maps each field of a tuple or struct literal argument to the element
// that gives it, or returns nil for any other argument.
func (a *Analyzer) literalArgumentFields(argument ast.Expr) map[string]ast.Expr {
	switch literal := stripOptimizationParens(argument).(type) {
	case *ast.TupleExpr:
		return a.tupleLiteralFieldMap(literal)
	case *ast.StructLitExpr:
		return a.structLitFieldMap(literal)
	}
	return nil
}
