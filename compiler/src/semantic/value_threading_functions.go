package semantic

import (
	"strings"

	"elisacore/src/ast"
)

// Value threading, "owned in, owned out": a function that takes a container or struct by
// value, writes it, and hands it back threads that parameter.
//
//	def push_one(arr: mutable darray[i64], x: i64) -> darray[i64]:
//	    arr.push(x)
//	    return arr
//
//	arr <- push_one(arr, 4)        # the argument is moved in and the result moved back
//
// A parameter is threaded when all of these hold:
//   - it is passed by value with an owning type (a collection, a struct name, a qualified
//     name; never a scalar or view builtin), optionally spelled `mutable T`, with no
//     binding-level `mutable` and no default;
//   - the result type is that same type, or a two-element tuple holding it in exactly one slot;
//   - every `return` hands it back (in that slot), and there is at least one;
//   - the body writes it: a `<-` or compound assignment rooted at it, a statement-position
//     method call on it, a `&name` argument, or a mutating container method on it;
//   - the function carries no decorator other than inline, cold or hot, and is not `main`.
//
// Calls are matched by name and argument count, so a name that is not unique among all the
// file's functions and externs is left out of the table.

// valueThreadFunction is one threaded function. slot is the threaded parameter; tupleSlot
// is -1 when the whole result is that parameter, else its position in the two-element result.
type valueThreadFunction struct {
	name      string
	arity     int
	slot      int
	tupleSlot int
}

var valueThreadScalarNames = map[string]bool{
	"i8": true, "i16": true, "i32": true, "i64": true, "i128": true,
	"u8": true, "u16": true, "u32": true, "u64": true, "u128": true,
	"usize": true, "isize": true, "int": true, "uint": true,
	"f16": true, "f32": true, "f64": true,
	"bool": true, "char": true, "byte": true, "rune": true,
	"sview": true, "cstr": true, "str": true, "void": true,
	"never": true, "any": true, "fstr": true,
}

// valueThreadMutatingMethods are the builtin container methods that update their receiver.
var valueThreadMutatingMethods = map[string]bool{
	"push": true, "pop": true, "insert": true, "remove": true, "clear": true, "extend": true, "resize": true,
	"truncate": true, "put": true, "reserve": true, "append": true, "add": true, "discard": true,
	"sort": true, "reverse": true, "swap": true, "fill": true, "push_front": true, "pop_front": true,
	"retain": true, "drain": true,
}

// valueThreadFunctions lists every threaded function among decls whose name is unique there.
func valueThreadFunctions(decls []scopedDecl) []valueThreadFunction {
	uses := map[string]int{}
	var candidates []valueThreadFunction
	for _, entry := range decls {
		switch decl := entry.Decl.(type) {
		case *ast.ExternFuncDecl:
			uses[valueThreadBareName(decl.Name)]++
		case *ast.FuncDecl:
			name := valueThreadBareName(decl.Name)
			uses[name]++
			if slot, tupleSlot := valueThreadParamIndex(decl); slot >= 0 {
				candidates = append(candidates, valueThreadFunction{name: name, arity: len(decl.Params), slot: slot, tupleSlot: tupleSlot})
			}
		}
	}
	unique := candidates[:0]
	for _, candidate := range candidates {
		if uses[candidate.name] == 1 {
			unique = append(unique, candidate)
		}
	}
	return unique
}

// valueThreadBareName is the last segment of a qualified name (`Module.name` gives `name`).
func valueThreadBareName(name string) string {
	if index := strings.LastIndexByte(name, '.'); index >= 0 {
		return name[index+1:]
	}
	return name
}

// valueThreadParamIndex returns the threaded parameter of fn and its tuple slot, or -1.
func valueThreadParamIndex(fn *ast.FuncDecl) (int, int) {
	if fn.Name == "main" || fn.ReturnType == nil {
		return -1, -1
	}
	for _, annotation := range fn.Annotations {
		if annotation.Name != "inline" && annotation.Name != "cold" && annotation.Name != "hot" {
			return -1, -1
		}
	}
	for index, param := range fn.Params {
		declared := valueThreadDeclaredType(param.Type)
		if param.Mutable || param.DefaultValue != nil || !valueThreadOwningType(declared) {
			continue
		}
		tupleSlot := valueThreadResultSlot(fn.ReturnType, declared)
		if tupleSlot < -1 {
			continue
		}
		if valueThreadReturnCount(fn.Body, param.Name, tupleSlot) > 0 && valueThreadBodyWrites(fn.Body, param.Name) {
			return index, tupleSlot
		}
	}
	return -1, -1
}

// valueThreadDeclaredType drops a leading `mutable` from a by-value parameter type.
func valueThreadDeclaredType(typ ast.TypeExpr) ast.TypeExpr {
	if mutable, ok := typ.(*ast.MutableType); ok && !mutable.Linear {
		return mutable.Elem
	}
	return typ
}

func valueThreadOwningType(typ ast.TypeExpr) bool {
	switch t := typ.(type) {
	case *ast.NamedType:
		return !valueThreadScalarNames[t.Name]
	case *ast.BuiltinTypeExpr:
		return len(t.TypeArgs)+len(t.ValueArgs) > 0 || !valueThreadScalarNames[t.Name]
	case *ast.GenericType:
		return true
	}
	return false
}

// valueThreadResultSlot is -1 when result is paramType, 0 or 1 when result is a two-element
// tuple holding it in exactly that slot, and -2 otherwise.
func valueThreadResultSlot(result ast.TypeExpr, paramType ast.TypeExpr) int {
	if valueThreadTypeEqual(result, paramType) {
		return -1
	}
	tuple, ok := result.(*ast.TupleTypeExpr)
	if !ok || len(tuple.Fields) != 2 {
		return -2
	}
	first := valueThreadTypeEqual(tuple.Fields[0].Type, paramType)
	second := valueThreadTypeEqual(tuple.Fields[1].Type, paramType)
	switch {
	case first && !second:
		return 0
	case second && !first:
		return 1
	}
	return -2
}

// valueThreadTypeEqual compares two type annotations by structure, ignoring positions and
// regions. A type with value arguments (`array[i64, 4]`) never compares equal.
func valueThreadTypeEqual(left, right ast.TypeExpr) bool {
	switch l := left.(type) {
	case *ast.NamedType:
		r, ok := right.(*ast.NamedType)
		return ok && l.Name == r.Name
	case *ast.BuiltinTypeExpr:
		r, ok := right.(*ast.BuiltinTypeExpr)
		if !ok || l.Name != r.Name || len(l.ValueArgs)+len(r.ValueArgs) > 0 {
			return false
		}
		return valueThreadTypeListEqual(l.TypeArgs, r.TypeArgs)
	case *ast.GenericType:
		r, ok := right.(*ast.GenericType)
		return ok && l.Name == r.Name && valueThreadTypeListEqual(l.Args, r.Args)
	}
	return false
}

func valueThreadTypeListEqual(left, right []ast.TypeExpr) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if !valueThreadTypeEqual(left[index], right[index]) {
			return false
		}
	}
	return true
}

func valueThreadIsName(expr ast.Expr, name string) bool {
	ident, ok := expr.(*ast.Ident)
	return ok && ident.Name == name
}

// valueThreadPlaceRoot is the binding a place (`x`, `x.f.g`, `x[i]`) is rooted at, or "".
func valueThreadPlaceRoot(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.FieldExpr:
		return valueThreadPlaceRoot(e.Object)
	case *ast.IndexExpr:
		return valueThreadPlaceRoot(e.Object)
	case *ast.ParenExpr:
		return valueThreadPlaceRoot(e.Inner)
	}
	return ""
}

// valueThreadReturnCount is -1 when some `return` in stmts does not hand back name (in
// tupleSlot of a two-element tuple, or whole when tupleSlot is -1), else the number of returns.
func valueThreadReturnCount(stmts []ast.Stmt, name string, tupleSlot int) int {
	total := 0
	for _, stmt := range stmts {
		found := valueThreadStatementReturns(stmt, name, tupleSlot)
		if found < 0 {
			return -1
		}
		total += found
	}
	return total
}

func valueThreadReturnValueOK(value ast.Expr, name string, tupleSlot int) bool {
	if tupleSlot < 0 {
		return valueThreadIsName(value, name)
	}
	tuple, ok := value.(*ast.TupleExpr)
	return ok && len(tuple.Elems) == 2 && valueThreadIsName(tuple.Elems[tupleSlot], name) && !valueThreadIsName(tuple.Elems[1-tupleSlot], name)
}

func valueThreadStatementReturns(stmt ast.Stmt, name string, tupleSlot int) int {
	switch s := stmt.(type) {
	case *ast.ReturnStmt:
		if s.Value != nil && valueThreadReturnValueOK(s.Value, name, tupleSlot) {
			return 1
		}
		return -1
	case *ast.IfStmt:
		total := 0
		for _, body := range valueThreadIfBodies(s) {
			count := valueThreadReturnCount(body, name, tupleSlot)
			if count < 0 {
				return -1
			}
			total += count
		}
		return total
	case *ast.MatchStmt:
		total := 0
		for _, arm := range s.Arms {
			count := valueThreadReturnCount(arm.Body, name, tupleSlot)
			if count < 0 {
				return -1
			}
			total += count
		}
		return total
	case *ast.ExprStmt:
		return valueThreadBlockReturns(s.Expr, name, tupleSlot)
	case *ast.VarDeclStmt:
		return valueThreadBlockReturns(s.Value, name, tupleSlot)
	case *ast.AssignStmt:
		return valueThreadBlockReturns(s.Value, name, tupleSlot)
	case *ast.DiscardStmt:
		return valueThreadBlockReturns(s.Value, name, tupleSlot)
	}
	if body, ok := valueThreadNestedBody(stmt); ok {
		return valueThreadReturnCount(body, name, tupleSlot)
	}
	return 0
}

// valueThreadBlockReturns counts the returns inside a value block that is a statement's value.
func valueThreadBlockReturns(value ast.Expr, name string, tupleSlot int) int {
	block, ok := value.(*ast.ExprBlock)
	if !ok {
		return 0
	}
	inner := valueThreadReturnCount(block.Stmts, name, tupleSlot)
	tail := valueThreadBlockReturns(block.Value, name, tupleSlot)
	if inner < 0 || tail < 0 {
		return -1
	}
	return inner + tail
}

// valueThreadIfBodies lists an if statement's then, elif and else bodies.
func valueThreadIfBodies(stmt *ast.IfStmt) [][]ast.Stmt {
	bodies := [][]ast.Stmt{stmt.Then}
	for _, elif := range stmt.Elifs {
		bodies = append(bodies, elif.Body)
	}
	return append(bodies, stmt.Else)
}

// valueThreadNestedBody is the body of a loop or of a scoped block (`can`, `region`, `lock`,
// ...): a statement list that runs in sequence with its surroundings.
func valueThreadNestedBody(stmt ast.Stmt) ([]ast.Stmt, bool) {
	switch s := stmt.(type) {
	case *ast.WhileStmt:
		return s.Body, true
	case *ast.ForStmt:
		return s.Body, true
	case *ast.IterForStmt:
		return s.Body, true
	case *ast.ParallelForStmt:
		return s.Body, true
	}
	return valueThreadScopedBody(stmt)
}

// valueThreadScopedBody is the body of a scoped block statement.
func valueThreadScopedBody(stmt ast.Stmt) ([]ast.Stmt, bool) {
	switch s := stmt.(type) {
	case *ast.CanStmt:
		return s.Body, true
	case *ast.RegionStmt:
		return s.Body, true
	case *ast.ScopeStmt:
		return s.Body, true
	case *ast.PoolStmt:
		return s.Body, true
	case *ast.LockStmt:
		return s.Body, true
	case *ast.InStoreStmt:
		return s.Body, true
	case *ast.StaticBlockStmt:
		return s.Body, true
	case *ast.DeferStmt:
		return s.Body, true
	}
	return nil, false
}
