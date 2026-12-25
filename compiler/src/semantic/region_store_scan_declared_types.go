package semantic

import (
	"slices"

	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// A store scan can read a body that has no expression types: a view of a member of the cycle
// being analysed (region_store_scan_cycle_view.go), or a body the serial pass has not reached.
// The types below come from declarations alone: parameter and local declarations, struct
// declarations, callee signatures and builtin rules.

// storeScanDeclaredType is one memoized storeScanExprType answer.
type storeScanDeclaredType struct {
	declared Type
	known    bool
}

// storeScanExprType is the analysed type of expr inside decl's body, or else the type its
// declarations give it. A declared type computed at the top level (no enclosing binder
// recursion, so no depth cutoff) depends only on decl's declarations and is memoized in decl's
// scan index.
func (a *Analyzer) storeScanExprType(decl *ast.FuncDecl, expr ast.Expr) (Type, bool) {
	if analysed, known := a.lookupExprType(expr); known && analysed != nil {
		return analysed, true
	}
	inner := storeScanUnwrap(expr)
	if inner == nil {
		return nil, false
	}
	if analysed, known := a.lookupExprType(inner); known && analysed != nil {
		return analysed, true
	}
	decl = a.storeScanDecl(decl)
	if decl == nil || a.storeScanLoopDepth != 0 {
		return a.storeScanExprTypeUncached(decl, inner)
	}
	index := a.storeScanIndex(decl)
	if memo, ok := index.declaredTypes[inner]; ok {
		return memo.declared, memo.known
	}
	defer a.enterDeclarationNamespace(decl)()
	declared, known := a.storeScanExprTypeUncached(decl, inner)
	if index.declaredTypes == nil {
		index.declaredTypes = map[ast.Expr]storeScanDeclaredType{}
	}
	index.declaredTypes[inner] = storeScanDeclaredType{declared, known}
	return declared, known
}

func (a *Analyzer) storeScanExprTypeUncached(decl *ast.FuncDecl, inner ast.Expr) (Type, bool) {
	if decl == nil {
		return nil, false
	}
	switch expression := inner.(type) {
	case *ast.StructLitExpr:
		if expression == nil {
			return nil, false
		}
		literalType := a.storeScanDeclaredStructLiteralType(decl, expression)
		return literalType, literalType != nil
	case *ast.CallExpr:
		if expression == nil {
			return nil, false
		}
		if returnType := a.storeScanCallReturnType(expression); returnType != nil && !a.containsTypeParamCached(returnType) {
			return returnType, true
		}
		return nil, false
	case *ast.Ident:
		if expression == nil {
			return nil, false
		}
		if local, ok := a.storeScanLocalDeclaredType(decl, expression.Name); ok {
			return local, true
		}
		if binder, ok := a.storeScanComprehensionBinderType(decl, expression.Name); ok {
			return binder, true
		}
		if binder, ok := a.storeScanTupleBinderType(decl, expression.Name); ok {
			return binder, true
		}
		if binder, ok := a.storeScanArmBinderUseType(decl, expression); ok {
			return binder, true
		}
	case *ast.BinaryExpr:
		if expression == nil {
			return nil, false
		}
		return a.storeScanBinaryExprType(decl, expression)
	case *ast.FieldExpr:
		if expression != nil && storeScanSizeFields[expression.Field] {
			if objectType, ok := a.storeScanDeclTypeOf(decl, storeScanUnwrap(expression.Object)); ok && objectType != nil {
				switch stripRefForBounds(objectType).(type) {
				case *DArrayType, *ArrayType, *SViewType, *CStrType:
					usize := a.namedTypes["usize"]
					return usize, usize != nil
				}
			}
		}
	}
	if declared, ok := a.storeScanDeclTypeOf(decl, inner); ok && declared != nil {
		return declared, true
	}
	return a.storeScanParamProjectionType(decl, inner)
}

// storeScanCallResultField splits a field read out of what a call returns (`f(x).a.b`) into the
// call and the names of the fields, outermost first; the call is nil for any other expression.
func storeScanCallResultField(expr ast.Expr) (*ast.CallExpr, []string) {
	var fields []string
	for {
		field, ok := storeScanUnwrap(expr).(*ast.FieldExpr)
		if !ok || field == nil {
			break
		}
		fields = append(fields, field.Field)
		expr = field.Object
	}
	slices.Reverse(fields)
	call, _ := storeScanUnwrap(expr).(*ast.CallExpr)
	return call, fields
}

// storeScanCallResultFieldType is the declared type of a field read out of what a call returns.
func (a *Analyzer) storeScanCallResultFieldType(decl *ast.FuncDecl, expr ast.Expr) (Type, bool) {
	call, fields := storeScanCallResultField(expr)
	if call == nil || len(fields) == 0 {
		return nil, false
	}
	result, ok := a.storeScanExprType(decl, call)
	if !ok || result == nil {
		return nil, false
	}
	return storeScanWalkFields(result, fields)
}

// storeScanSizeFields are the builtin size reads of a container or view: always a usize.
var storeScanSizeFields = map[string]bool{"count": true, "len": true, "capacity": true}

// storeScanComparisonOperators produce a bool whatever their operands are.
var storeScanComparisonOperators = map[lexer.TokenKind]bool{
	lexer.TOKEN_EQEQ: true, lexer.TOKEN_BANGEQ: true, lexer.TOKEN_LT: true, lexer.TOKEN_GT: true,
	lexer.TOKEN_LTEQ: true, lexer.TOKEN_GTEQ: true, lexer.TOKEN_AND: true, lexer.TOKEN_OR: true,
}

// storeScanBinaryExprType: a comparison or connective is a bool; any other operator on a
// plain scalar operand yields that scalar, when the other operand is a numeric literal or
// has the same declared type.
func (a *Analyzer) storeScanBinaryExprType(decl *ast.FuncDecl, binary *ast.BinaryExpr) (Type, bool) {
	if storeScanComparisonOperators[binary.Op] {
		boolean := a.namedTypes["bool"]
		return boolean, boolean != nil
	}
	left, leftKnown := a.storeScanExprType(decl, binary.Left)
	right, rightKnown := a.storeScanExprType(decl, binary.Right)
	switch {
	case leftKnown && storeScanPlainScalarType(left) && ((rightKnown && typeString(left) == typeString(right)) || storeScanIsNumericLiteral(binary.Right)):
		return left, true
	case rightKnown && storeScanPlainScalarType(right) && storeScanIsNumericLiteral(binary.Left):
		return right, true
	}
	return nil, false
}

// storeScanIsNumericLiteral: an integer or float literal, which takes its type from the
// other operand.
func storeScanIsNumericLiteral(expr ast.Expr) bool {
	switch storeScanUnwrap(expr).(type) {
	case *ast.IntLit, *ast.FloatLit:
		return true
	}
	return false
}

// storeScanExprTypeOrNil is storeScanExprType for callers that read an unknown type as nil.
func (a *Analyzer) storeScanExprTypeOrNil(decl *ast.FuncDecl, expr ast.Expr) Type {
	declared, _ := a.storeScanExprType(decl, expr)
	return declared
}

// storeScanLocalDeclaredType types a body local bound only by declarations: each one spells a
// builtin type (`name: sview`, `index: usize`) or, unspelled, initializes from a value of a
// declaration-only type. Every declaration must agree.
func (a *Analyzer) storeScanLocalDeclaredType(decl *ast.FuncDecl, name string) (Type, bool) {
	decl = a.storeScanDecl(decl)
	if decl == nil || a.storeScanLoopDepth >= 16 {
		return nil, false
	}
	for _, parameter := range decl.Params {
		if parameter.Name == name {
			return nil, false
		}
	}
	index := a.storeScanIndex(decl)
	if index.otherBound[name] || len(index.decls[name]) == 0 {
		return nil, false
	}
	a.storeScanLoopDepth++
	defer func() { a.storeScanLoopDepth-- }()
	var agreed Type
	for _, declaration := range index.decls[name] {
		declared, ok := a.storeScanBuiltinTypeExpr(declaration.Type)
		if !ok && declaration.Type == nil && declaration.Value != nil {
			declared, ok = a.storeScanExprType(decl, declaration.Value)
		}
		if !ok || declared == nil || (agreed != nil && typeString(agreed) != typeString(declared)) {
			return nil, false
		}
		agreed = declared
	}
	return agreed, agreed != nil
}

// storeScanBuiltinTypeExpr resolves a spelled builtin scalar or view type without the
// resolver, whose answers depend on the scope being analysed.
func (a *Analyzer) storeScanBuiltinTypeExpr(spelled ast.TypeExpr) (Type, bool) {
	named, ok := spelled.(*ast.NamedType)
	if !ok || named == nil || named.Region != "" {
		return nil, false
	}
	switch builtin := a.namedTypes[named.Name].(type) {
	case *BuiltinType, *SViewType, *CStrType:
		if storeScanPlainScalarType(builtin) || storeScanTypeIsViewOnly(builtin) {
			return builtin, true
		}
	}
	return nil, false
}

// storeScanComprehensionBinderType types the binder of the one comprehension in decl that
// binds name (`[x for x in xs]`) as an element of its declaration-typed source.
func (a *Analyzer) storeScanComprehensionBinderType(decl *ast.FuncDecl, name string) (Type, bool) {
	decl = a.storeScanDecl(decl)
	if decl == nil || a.storeScanLoopDepth >= 16 {
		return nil, false
	}
	for _, parameter := range decl.Params {
		if parameter.Name == name {
			return nil, false
		}
	}
	index := a.storeScanIndex(decl)
	if index.otherBound[name] || len(index.decls[name]) != 0 {
		return nil, false
	}
	var binding *ast.ListComprehensionExpr
	for _, node := range index.flat {
		comprehension, ok := node.(*ast.ListComprehensionExpr)
		if !ok || comprehension == nil || !storeScanComprehensionBinds(comprehension, name) {
			continue
		}
		if binding != nil || comprehension.Name != name || comprehension.SecondName != "" || comprehension.RangeEnd != nil || comprehension.Key != nil || comprehension.Set {
			return nil, false
		}
		binding = comprehension
	}
	if binding == nil {
		return nil, false
	}
	a.storeScanLoopDepth++
	defer func() { a.storeScanLoopDepth-- }()
	source, ok := a.storeScanExprType(decl, binding.Source)
	if !ok || source == nil {
		return nil, false
	}
	switch container := stripRefForBounds(source).(type) {
	case *DArrayType:
		if container != nil && container.Elem != nil {
			return container.Elem, true
		}
	case *ArrayType:
		if container != nil && container.Elem != nil {
			return container.Elem, true
		}
	}
	return nil, false
}

// storeScanComprehensionBinds: the comprehension's head or one of its per-element lets binds name.
func storeScanComprehensionBinds(comprehension *ast.ListComprehensionExpr, name string) bool {
	if comprehension.Name == name || comprehension.SecondName == name {
		return true
	}
	for _, binding := range comprehension.Bindings {
		if declaration, ok := binding.(*ast.VarDeclStmt); ok && declaration != nil && declaration.Name == name {
			return true
		}
	}
	return false
}

// storeScanTupleBinderType types a name bound only by destructuring binds
// (`slot, found = probe(..)`) as its position in the declaration-typed tuple value.
// Every bind of the name must agree.
func (a *Analyzer) storeScanTupleBinderType(decl *ast.FuncDecl, name string) (Type, bool) {
	decl = a.storeScanDecl(decl)
	if decl == nil || a.storeScanLoopDepth >= 16 {
		return nil, false
	}
	for _, parameter := range decl.Params {
		if parameter.Name == name {
			return nil, false
		}
	}
	index := a.storeScanIndex(decl)
	if !index.otherBound[name] || len(index.decls[name]) != 0 || len(index.iterBinders[name]) != 0 {
		return nil, false
	}
	a.storeScanLoopDepth++
	defer func() { a.storeScanLoopDepth-- }()
	var agreed Type
	// index.bound holds the names each binding statement binds, computed once per function.
	for statement, bound := range index.bound {
		if !storeScanNamesContain(bound, name) {
			continue
		}
		bind, isBind := statement.(*ast.TupleBindStmt)
		if !isBind || bind == nil || bind.ArgManifest || bind.Value == nil {
			return nil, false
		}
		valueType, known := a.storeScanExprType(decl, bind.Value)
		tuple, isTuple := valueType.(*TupleType)
		if !known || !isTuple || tuple == nil || len(tuple.Fields) != len(bind.Names) {
			return nil, false
		}
		for position, binder := range bind.Names {
			if binder.Name != name {
				continue
			}
			field := tuple.Fields[position].Type
			if field == nil || (agreed != nil && typeString(agreed) != typeString(field)) {
				return nil, false
			}
			agreed = field
		}
	}
	return agreed, agreed != nil
}

// storeScanNamesContain: name is one of names.
func storeScanNamesContain(names []string, name string) bool {
	for _, each := range names {
		if each == name {
			return true
		}
	}
	return false
}

// storeScanArmBinding is the match arm whose variant pattern binds a use of a name.
type storeScanArmBinding struct {
	match *ast.MatchStmt
	arm   int
}

// storeScanArmBinderUseType types one use of a match-arm binder (`Decl.Module(name, body, line)`)
// at the payload type of the arm that binds that use. Unlike storeScanPatternBinderType the name
// may be bound by many arms at different types: each use is typed by its own innermost arm.
// Names that any declaration, loop or destructuring bind also binds are left untyped, since one
// of those could shadow the arm's binder.
func (a *Analyzer) storeScanArmBinderUseType(decl *ast.FuncDecl, use *ast.Ident) (Type, bool) {
	decl = a.storeScanDecl(decl)
	if decl == nil || a.storeScanLoopDepth >= 16 {
		return nil, false
	}
	index := a.storeScanIndex(decl)
	binding, found := a.storeScanArmBinders(index, decl)[use]
	if !found {
		return nil, false
	}
	a.storeScanLoopDepth++
	defer func() { a.storeScanLoopDepth-- }()
	binderType, _, ok := a.storeScanArmBinderType(decl, binding.match, binding.match.Arms[binding.arm], use.Name)
	return binderType, ok && binderType != nil
}

// storeScanArmBinders maps every use of an arm binder in decl's body to its innermost binding arm.
func (a *Analyzer) storeScanArmBinders(index *storeScanDeclIndex, decl *ast.FuncDecl) map[*ast.Ident]storeScanArmBinding {
	if index.armBindersReady {
		return index.armBinders
	}
	index.armBindersReady = true
	shadowable := func(name string) bool {
		for _, parameter := range decl.Params {
			if parameter.Name == name {
				return true
			}
		}
		return len(index.decls[name]) != 0 || len(index.iterBinders[name]) != 0
	}
	armBinds := map[string]int{}
	// flat lists an enclosing match before the matches nested in its arms, so a later
	// (inner) arm overrides the outer binding of the same name.
	for _, node := range index.flat {
		match, ok := node.(*ast.MatchStmt)
		if !ok || match == nil {
			continue
		}
		for armIndex, arm := range match.Arms {
			_, _, arguments, _, ok := storeScanArmVariant(arm.Pattern)
			if !ok {
				continue
			}
			names := map[string]bool{}
			for _, argument := range arguments {
				if bind, isBind := argument.Pattern.(*ast.MatchBindPattern); isBind && bind != nil && bind.Binder == "" && !shadowable(bind.Name) {
					names[bind.Name] = true
					armBinds[bind.Name]++
				}
			}
			if len(names) == 0 {
				continue
			}
			walkStoreScanNodes(arm.Body, func(node any) {
				if use, isIdent := node.(*ast.Ident); isIdent && use != nil && names[use.Name] {
					if index.armBinders == nil {
						index.armBinders = map[*ast.Ident]storeScanArmBinding{}
					}
					index.armBinders[use] = storeScanArmBinding{match: match, arm: armIndex}
				}
			})
		}
	}
	// Every binding of a typed name must be one of those variant arms: any other construct
	// binding it (another pattern form, a with-binder) could shadow an arm's binder.
	for use := range index.armBinders {
		if index.bindingWriteCount(decl.Body, use.Name) != armBinds[use.Name] {
			delete(index.armBinders, use)
		}
	}
	return index.armBinders
}
