package semantic

import (
	"reflect"

	"elisacore/src/ast"
	"elisacore/src/lexer"
	"elisacore/src/unparse"
)

// Abstract effects and their handlers may be generic. A handler installation, an
// operation call and a helper's `can` clause each write the effect's type arguments in
// their own module, so arguments are compared and carried around in qualified form.

// abstractEffect is one use of an abstract effect: its qualified name and its type
// arguments, qualified as well.
type abstractEffect struct {
	name string
	args []ast.TypeExpr
}

func copyTypeSyntax[T any](node T) T {
	holder := &struct{ Value T }{Value: node}
	syntax := newSpecializationSyntax()
	value := reflect.ValueOf(holder).Elem().Field(0)
	syntax.prepare(value)
	var ordered []*specializationSlice
	if syntax.validate(&ordered) != nil {
		return node
	}
	copied, _ := syntax.copy(value, ordered).Interface().(T) // A nil interface stays nil.
	return copied
}

// qualifiedTypeExpr is a copy of typ that names the same types from any module. typ is
// read in the current resolution context; the names in variables stay as they are.
func (a *Analyzer) qualifiedTypeExpr(typ ast.TypeExpr, variables map[string]bool) ast.TypeExpr {
	if typ == nil {
		return nil
	}
	qualified := copyTypeSyntax(typ)
	rename := func(position lexer.Pos, name string) string {
		if variables[name] {
			return name
		}
		if _, candidate, ok := a.lookupVisibleType(name); ok {
			if a.qualifiedTypes == nil {
				a.qualifiedTypes = map[writtenName]bool{}
			}
			a.qualifiedTypes[writtenName{position, candidate}] = true
			return candidate
		}
		return name
	}
	walkSyntax(reflect.ValueOf(&qualified).Elem(), func(node any) {
		switch n := node.(type) {
		case *ast.NamedType:
			n.Name = rename(n.Position, n.Name)
			n.Spelling = ast.ModulePathSpelling(n.Name)
		case *ast.GenericType:
			n.Name = rename(n.Position, n.Name)
			n.Spelling = ast.ModulePathSpelling(n.Name)
		case *ast.ErrorSetExpr:
			for i := range n.Tags {
				n.Tags[i].SetName = rename(n.Position, n.Tags[i].SetName)
			}
		}
	})
	return qualified
}

// lookupTypeAt finds the type that a name written at position means. A name that
// qualifiedTypeExpr carried here keeps the access it had where it is written.
func (a *Analyzer) lookupTypeAt(position lexer.Pos, name string) (Type, string, bool) {
	if a.qualifiedTypes[writtenName{position, name}] {
		return a.namedTypes[name], name, true
	}
	return a.lookupVisibleType(name)
}

// walkSyntax calls visit with every syntax node pointer reachable from value.
func walkSyntax(value reflect.Value, visit func(node any)) {
	switch value.Kind() {
	case reflect.Interface:
		if !value.IsNil() {
			walkSyntax(value.Elem(), visit)
		}
	case reflect.Pointer:
		if value.IsNil() {
			return
		}
		if value.CanInterface() {
			visit(value.Interface())
		}
		walkSyntax(value.Elem(), visit)
	case reflect.Slice, reflect.Array:
		for i := 0; i < value.Len(); i++ {
			walkSyntax(value.Index(i), visit)
		}
	case reflect.Struct:
		for _, i := range syntaxWalkFields(value.Type()) {
			if field := value.Field(i); field.CanInterface() {
				walkSyntax(field, visit)
			}
		}
	}
}

// substituteTypeVariables replaces, in place, every use of a bound type variable in
// value, which must be addressable syntax that nothing else shares.
func substituteTypeVariables(value reflect.Value, bound map[string]ast.TypeExpr) {
	if len(bound) == 0 {
		return
	}
	switch value.Kind() {
	case reflect.Interface:
		if value.IsNil() {
			return
		}
		switch node := value.Interface().(type) {
		case *ast.NamedType:
			if actual := bound[node.Name]; actual != nil && value.CanSet() {
				value.Set(reflect.ValueOf(copyTypeSyntax(actual)))
				return
			}
		case *ast.IndexExpr:
			// `helper[T]` parses as an index until its operand is known to be generic.
			if name, ok := node.Index.(*ast.Ident); ok && bound[name.Name] != nil && node.Fallback == nil && node.Index2 == nil && value.CanSet() {
				value.Set(reflect.ValueOf(&ast.SpecializeExpr{Position: node.Position, Operand: node.Object, TypeArgs: []ast.TypeExpr{copyTypeSyntax(bound[name.Name])}}))
			}
		}
		substituteTypeVariables(value.Elem(), bound)
	case reflect.Pointer:
		if !value.IsNil() {
			substituteTypeVariables(value.Elem(), bound)
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < value.Len(); i++ {
			substituteTypeVariables(value.Index(i), bound)
		}
	case reflect.Struct:
		for _, i := range syntaxWalkFields(value.Type()) {
			if field := value.Field(i); field.CanInterface() {
				substituteTypeVariables(field, bound)
			}
		}
	}
}

func substitutedTypeExpr(typ ast.TypeExpr, bound map[string]ast.TypeExpr) ast.TypeExpr {
	if typ == nil || len(bound) == 0 {
		return typ
	}
	replaced := copyTypeSyntax(typ)
	substituteTypeVariables(reflect.ValueOf(&replaced).Elem(), bound)
	return replaced
}

// matchTypeArgs reports whether the patterns equal the actual types once the names in
// variables stand for types, and records in bound what each stands for.
func matchTypeArgs(patterns, actuals []ast.TypeExpr, variables map[string]bool, bound map[string]ast.TypeExpr) bool {
	if len(patterns) != len(actuals) {
		return false
	}
	for i, pattern := range patterns {
		if !matchTypeExpr(pattern, actuals[i], variables, bound) {
			return false
		}
	}
	return true
}

func matchTypeExpr(pattern, actual ast.TypeExpr, variables map[string]bool, bound map[string]ast.TypeExpr) bool {
	switch n := pattern.(type) {
	case *ast.NamedType:
		if !variables[n.Name] {
			break
		}
		if earlier := bound[n.Name]; earlier != nil {
			return sameTypeSyntax(earlier, actual)
		}
		bound[n.Name] = actual
		return true
	case *ast.GenericType:
		other, ok := actual.(*ast.GenericType)
		return ok && n.Name == other.Name && matchTypeArgs(n.Args, other.Args, variables, bound)
	case *ast.BuiltinTypeExpr:
		other, ok := actual.(*ast.BuiltinTypeExpr)
		if ok && len(n.ValueArgs) == 0 && len(other.ValueArgs) == 0 {
			return n.Name == other.Name && matchTypeArgs(n.TypeArgs, other.TypeArgs, variables, bound)
		}
	case *ast.OptionalTypeExpr:
		other, ok := actual.(*ast.OptionalTypeExpr)
		return ok && matchTypeExpr(n.Value, other.Value, variables, bound)
	}
	return sameTypeSyntax(pattern, actual)
}

func sameTypeSyntax(left, right ast.TypeExpr) bool {
	return unparse.FormatType(left) == unparse.FormatType(right)
}

func effectTypeArgs(effect ast.TypeExpr) []ast.TypeExpr {
	if generic, ok := effect.(*ast.GenericType); ok && generic != nil {
		return generic.Args
	}
	return nil
}

func mentionsTypeVariable(typ ast.TypeExpr, variables map[string]bool) bool {
	mentions := false
	walkSyntax(reflect.ValueOf(&typ).Elem(), func(node any) {
		named, ok := node.(*ast.NamedType)
		mentions = mentions || ok && variables[named.Name]
	})
	return mentions
}

func nameSet(names []string) map[string]bool {
	set := make(map[string]bool, len(names))
	for _, name := range names {
		set[name] = true
	}
	return set
}

func (a *Analyzer) qualifiedTypeArgs(args []ast.TypeExpr, variables map[string]bool) []ast.TypeExpr {
	qualified := make([]ast.TypeExpr, len(args))
	for i, arg := range args {
		qualified[i] = a.qualifiedTypeExpr(arg, variables)
	}
	return qualified
}

// abstractEffectRef reads a permission as an abstract effect in the current context.
func (a *Analyzer) abstractEffectRef(ref ast.PermissionRef, variables map[string]bool) (abstractEffect, bool) {
	permission, name, ok := a.lookupVisiblePermission(ref.Name)
	if !ok || !permission.Abstract || ref.Member != "" {
		return abstractEffect{}, false
	}
	return abstractEffect{name: name, args: a.qualifiedTypeArgs(ref.TypeArgs, variables)}, true
}

// typeWrittenAsExpr is the type that the single argument of `Effect[T]` names. It parses
// as an index, so `view[i64]` there is an expression.
func typeWrittenAsExpr(index ast.Expr) ast.TypeExpr {
	if argument, ok := exprAsSpecializeTypeArg(index); ok {
		return argument
	}
	statements, err := parseGeneratedStatements(index.Pos(), "written: "+unparse.FormatExpr(index)+" = zeroed")
	if err != nil || len(statements) != 1 {
		return nil
	}
	if written, ok := statements[0].(*ast.VarDeclStmt); ok {
		return written.Type
	}
	return nil
}

// effectOperationOwner reads the object of `Effect[Args].operation`.
func effectOperationOwner(object ast.Expr) (string, []ast.TypeExpr, bool) {
	switch n := object.(type) {
	case *ast.SpecializeExpr:
		name, ok := qualifiedTypePathFromExpr(n.Operand)
		return name, n.TypeArgs, ok
	case *ast.IndexExpr:
		if n.Index2 != nil || n.Fallback != nil {
			return "", nil, false
		}
		argument := typeWrittenAsExpr(n.Index)
		if argument == nil {
			return "", nil, false
		}
		name, ok := qualifiedTypePathFromExpr(n.Object)
		return name, []ast.TypeExpr{argument}, ok
	default:
		name, ok := qualifiedTypePathFromExpr(object)
		return name, nil, ok
	}
}

func (h *EffectHandler) typeVariables() map[string]bool {
	if h == nil || h.Decl == nil {
		return nil
	}
	variables := make(map[string]bool, len(h.Decl.GenericParams))
	for _, param := range h.Decl.GenericParams {
		variables[param.Name] = true
	}
	return variables
}

// typeBindings gives the type arguments of a generic handler that handles effect, and
// whether the handler handles that instance of its effect at all.
func (h *EffectHandler) typeBindings(effect abstractEffect) (map[string]ast.TypeExpr, bool) {
	if h == nil || h.Decl == nil || h.EffectName != effect.name {
		return nil, false
	}
	bound := map[string]ast.TypeExpr{}
	return bound, matchTypeArgs(h.EffectArgs, effect.args, h.typeVariables(), bound)
}

// permissionRefMatchesHandler requires an exact abstract-effect specialization.
// Matching only the family would let a handler for Writer[sview] silently handle
// Writer[i64], which is both unsound and incompatible with direct-call lowering.
func (a *Analyzer) permissionRefMatchesHandler(ref ast.PermissionRef, handler *EffectHandler) bool {
	effect, ok := a.abstractEffectRef(ref, nil)
	if !ok {
		return false
	}
	_, ok = handler.typeBindings(effect)
	return ok
}

// Unused helpers are checked against a synthetic root-level operation.
// Keep the operation's own type bindings, even if the root declares
// unrelated types with the same names.
func (a *Analyzer) abstractOperationSignature(effect string, op *ast.ExternFuncDecl) ast.ExternFuncDecl {
	signature := *op
	if iface := a.staticInterfaces[effect]; iface != nil {
		a.withResolutionContext(iface.Namespace, iface.Usings, func() {
			variables := make(map[string]bool, len(op.GenericParams))
			for _, param := range op.GenericParams {
				variables[param.Name] = true
			}
			signature.Params = append([]ast.ParamDecl(nil), op.Params...)
			for i, param := range op.Params {
				signature.Params[i].Type = a.qualifiedTypeExpr(param.Type, variables)
			}
			signature.ReturnType = a.qualifiedTypeExpr(op.ReturnType, variables)
		})
	}
	return signature
}
