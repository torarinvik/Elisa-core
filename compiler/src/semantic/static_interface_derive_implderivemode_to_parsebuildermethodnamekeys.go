package semantic

import (
	"elisacore/src/ast"
	"elisacore/src/lexer"
	"strings"
)

type implDeriveMode int

const (
	implDeriveNone implDeriveMode = iota
	implDeriveParseBuilder
	implDeriveNullBuilder
	implDeriveFields
)

type implDeriveSpec struct {
	Mode       implDeriveMode
	TreeName   string
	Annotation ast.Annotation
}
type derivedMethodSignature struct {
	Params         []ast.ParamDecl
	ResolvedParams []Type
	ReturnType     ast.TypeExpr
	ResolvedReturn Type
	GenericParams  []ast.GenericParam
	Permissions    []ast.PermissionRef
	Ensures        []ast.EnsuresClause
}
type parseBuilderField struct {
	Name string
	Type Type
}
type parseBuilderConstructorCandidate struct {
	QualifiedName string
	Fields        []parseBuilderField
}

func (a *Analyzer) synthesizeDerivedImplMembers(decls []scopedDecl) {
	for _, scoped := range decls {
		decl, ok := scoped.Decl.(*ast.ImplDecl)
		if !ok || decl == nil {
			continue
		}
		a.withResolutionContext(scoped.Namespace, scoped.Usings, func() {
			spec, hasSpec := a.implDeriveSpecFor(decl)
			if !hasSpec {
				a.validateUndeclaredOverrideMembers(decl)
				return
			}
			if decl.IsExtension() {
				a.errorf(spec.Annotation.Position, "@derive requires an interface impl, not an extension impl")
				return
			}
			iface, _, ok := a.lookupVisibleStaticInterface(decl.InterfaceName)
			if !ok || iface == nil {
				return
			}
			receiver := a.resolveType(decl.ForType)
			if receiver == nil || IsInvalidType(receiver) {
				return
			}
			assocExprs := implAssociatedTypeExprMap(decl)
			if spec.Mode == implDeriveFields {
				assocExprs[staticInterfaceSelfName] = decl.ForType
			}
			existing := implMethodNameSet(decl)
			if spec.Mode == implDeriveParseBuilder {
				a.errorf(spec.Annotation.Position, "@derive(parse_builder ...) has been removed with the tree construct (docs/81)")
				return
			}
			synthesized := make([]ast.ImplMember, 0, len(iface.Methods))
			for _, member := range iface.Decl.Members {
				methodDecl, ok := member.(*ast.ExternFuncDecl)
				if !ok || methodDecl == nil {
					continue
				}
				if existing[methodDecl.Name] {
					continue
				}
				sig := a.instantiateDerivedMethodSignature(methodDecl, assocExprs)
				if sig == nil {
					continue
				}
				body, ok := a.deriveImplMethodBody(decl, spec, methodDecl, sig)
				if !ok {
					continue
				}
				synthesized = append(synthesized, &ast.FuncDecl{
					Position:         methodDecl.Position,
					Name:             methodDecl.Name,
					TypeParams:       append([]string(nil), methodDecl.TypeParams...),
					RegionParams:     append([]string(nil), methodDecl.RegionParams...),
					PermissionParams: append([]string(nil), methodDecl.PermissionParams...),
					GenericParams:    append([]ast.GenericParam(nil), sig.GenericParams...),
					Permissions:      append([]ast.PermissionRef(nil), sig.Permissions...),
					Ensures:          append([]ast.EnsuresClause(nil), sig.Ensures...),
					Params:           append([]ast.ParamDecl(nil), sig.Params...),
					ReturnType:       sig.ReturnType,
					Body:             body,
				})
				existing[methodDecl.Name] = true
			}
			if len(synthesized) != 0 {
				decl.Members = append(decl.Members, synthesized...)
			}
		})
	}
}
func (a *Analyzer) validateUndeclaredOverrideMembers(decl *ast.ImplDecl) {
	if decl == nil {
		return
	}
	for _, member := range decl.Members {
		switch fn := member.(type) {
		case *ast.FuncDecl:
			if fn.Override {
				a.errorf(fn.Position, "override def %q requires a derived impl annotation on the surrounding impl", fn.Name)
			}
		case *ast.ExternFuncDecl:
			if fn.Override {
				a.errorf(fn.Position, "override def %q requires a derived impl annotation on the surrounding impl", fn.Name)
			}
		}
	}
}
func (a *Analyzer) implDeriveSpecFor(decl *ast.ImplDecl) (*implDeriveSpec, bool) {
	if decl == nil || len(decl.Annotations) == 0 {
		return nil, false
	}
	var spec *implDeriveSpec
	for _, annotation := range decl.Annotations {
		if annotation.Name != "derive" {
			a.errorf(annotation.Position, "unknown impl annotation @%s", annotation.Name)
			continue
		}
		if spec != nil {
			a.errorf(annotation.Position, "duplicate @derive annotation on impl of %q", decl.InterfaceName)
			continue
		}
		parsed, ok := a.parseImplDeriveAnnotation(decl, annotation)
		if !ok {
			continue
		}
		spec = parsed
	}
	if spec == nil {
		return nil, false
	}
	return spec, true
}
func (a *Analyzer) parseImplDeriveAnnotation(decl *ast.ImplDecl, annotation ast.Annotation) (*implDeriveSpec, bool) {
	if len(annotation.Args) == 0 {
		a.errorf(annotation.Position, "@derive on impl of %q expects a derive mode", decl.InterfaceName)
		return nil, false
	}
	switch annotation.Args[0] {
	case "fields":
		if len(annotation.Args) != 1 {
			a.errorf(annotation.Position, "@derive(fields) does not take extra arguments")
			return nil, false
		}
		return &implDeriveSpec{Mode: implDeriveFields, Annotation: annotation}, true
	case "null_builder":
		if len(annotation.Args) != 1 {
			a.errorf(annotation.Position, "@derive(null_builder) on impl of %q does not take extra arguments", decl.InterfaceName)
			return nil, false
		}
		return &implDeriveSpec{Mode: implDeriveNullBuilder, Annotation: annotation}, true
	case "parse_builder":
		if len(annotation.Args) == 2 {
			return &implDeriveSpec{Mode: implDeriveParseBuilder, TreeName: annotation.Args[1], Annotation: annotation}, true
		}
		if len(annotation.Args) == 3 && annotation.Args[1] == "tree" {
			return &implDeriveSpec{Mode: implDeriveParseBuilder, TreeName: annotation.Args[2], Annotation: annotation}, true
		}
		a.errorf(annotation.Position, "@derive(parse_builder ...) has been removed with the tree construct")
		return nil, false
	default:
		a.errorf(annotation.Position, "unknown @derive mode %q on impl of %q", annotation.Args[0], decl.InterfaceName)
		return nil, false
	}
}
func implAssociatedTypeExprMap(decl *ast.ImplDecl) map[string]ast.TypeExpr {
	if decl == nil {
		return nil
	}
	bindings := make(map[string]ast.TypeExpr, len(decl.Members))
	for _, member := range decl.Members {
		assoc, ok := member.(*ast.ImplAssociatedTypeDecl)
		if !ok || assoc == nil || assoc.Type == nil {
			continue
		}
		bindings[assoc.Name] = assoc.Type
	}
	return bindings
}
func implMethodNameSet(decl *ast.ImplDecl) map[string]bool {
	seen := map[string]bool{}
	if decl == nil {
		return seen
	}
	for _, member := range decl.Members {
		switch fn := member.(type) {
		case *ast.FuncDecl:
			seen[fn.Name] = true
		case *ast.ExternFuncDecl:
			seen[fn.Name] = true
		}
	}
	return seen
}
func (a *Analyzer) instantiateDerivedMethodSignature(method *ast.ExternFuncDecl, assocExprs map[string]ast.TypeExpr) *derivedMethodSignature {
	if method == nil {
		return nil
	}
	params := make([]ast.ParamDecl, 0, len(method.Params))
	resolvedParams := make([]Type, 0, len(method.Params))
	for _, param := range method.Params {
		cloned := ast.ParamDecl{Position: param.Position, Name: param.Name, Mutable: param.Mutable, Type: substituteAssocTypeExpr(param.Type, assocExprs), DefaultValue: param.DefaultValue}
		params = append(params, cloned)
	}
	returnType := substituteAssocTypeExpr(method.ReturnType, assocExprs)
	genericParams := append([]ast.GenericParam(nil), method.GenericParams...)
	var resolvedReturn Type
	a.withGenericParams(genericParams, nil, func() {
		for _, param := range params {
			resolvedParams = append(resolvedParams, a.resolveType(param.Type))
		}
		if returnType != nil {
			resolvedReturn = a.resolveType(returnType)
		}
	})
	return &derivedMethodSignature{
		Params:         params,
		ResolvedParams: resolvedParams,
		ReturnType:     returnType,
		ResolvedReturn: resolvedReturn,
		GenericParams:  genericParams,
		Permissions:    append([]ast.PermissionRef(nil), method.Permissions...),
		Ensures:        append([]ast.EnsuresClause(nil), method.Ensures...),
	}
}
func substituteAssocTypeExpr(expr ast.TypeExpr, assocExprs map[string]ast.TypeExpr) ast.TypeExpr {
	if expr == nil {
		return nil
	}
	switch n := expr.(type) {
	case *ast.NamedType:
		if replacement, ok := assocExprs[n.Name]; ok && replacement != nil {
			// An implementation may bind a slot to a concrete type of the
			// same name. Expand each slot at most once per substitution path.
			delete(assocExprs, n.Name)
			resolved := substituteAssocTypeExpr(replacement, assocExprs)
			assocExprs[n.Name] = replacement
			return resolved
		}
		return &ast.NamedType{Position: n.Position, Name: n.Name}
	case *ast.RefType:
		return &ast.RefType{Position: n.Position, Elem: substituteAssocTypeExpr(n.Elem, assocExprs), State: n.State, Storage: n.Storage, Region: n.Region, Explicit: n.Explicit}
	case *ast.RefStateLiteralTypeExpr:
		return &ast.RefStateLiteralTypeExpr{Position: n.Position, State: n.State}
	case *ast.RefStorageLiteralTypeExpr:
		return &ast.RefStorageLiteralTypeExpr{Position: n.Position, Storage: n.Storage}
	case *ast.GenericType:
		args := make([]ast.TypeExpr, 0, len(n.Args))
		for _, arg := range n.Args {
			args = append(args, substituteAssocTypeExpr(arg, assocExprs))
		}
		return &ast.GenericType{Position: n.Position, Name: n.Name, Args: args}
	case *ast.AggregateStateTypeExpr:
		return &ast.AggregateStateTypeExpr{Position: n.Position, Base: substituteAssocTypeExpr(n.Base, assocExprs), State: n.State, States: append([]ast.RefState(nil), n.States...)}
	case *ast.StateSetTypeExpr:
		return &ast.StateSetTypeExpr{Position: n.Position, Cases: append([]string(nil), n.Cases...)}
	case *ast.MutableType:
		return &ast.MutableType{Position: n.Position, Elem: substituteAssocTypeExpr(n.Elem, assocExprs)}
	case *ast.TailType:
		return &ast.TailType{Position: n.Position, Elem: substituteAssocTypeExpr(n.Elem, assocExprs)}
	case *ast.ArrayType:
		return &ast.ArrayType{Position: n.Position, Elem: substituteAssocTypeExpr(n.Elem, assocExprs), Size: n.Size}
	case *ast.BuiltinTypeExpr:
		typeArgs := make([]ast.TypeExpr, 0, len(n.TypeArgs))
		for _, arg := range n.TypeArgs {
			typeArgs = append(typeArgs, substituteAssocTypeExpr(arg, assocExprs))
		}
		return &ast.BuiltinTypeExpr{Position: n.Position, Name: n.Name, TypeArgs: typeArgs, ValueArgs: append([]ast.Expr(nil), n.ValueArgs...)}
	case *ast.FuncTypeExpr:
		params := make([]ast.TypeExpr, 0, len(n.Params))
		for _, param := range n.Params {
			params = append(params, substituteAssocTypeExpr(param, assocExprs))
		}
		return &ast.FuncTypeExpr{Position: n.Position, Params: params, Return: substituteAssocTypeExpr(n.Return, assocExprs), Permissions: append([]ast.PermissionRef(nil), n.Permissions...), Variadic: n.Variadic}
	case *ast.ErrorSetExpr:
		tags := make([]ast.ErrorTagExpr, 0, len(n.Tags))
		for _, tag := range n.Tags {
			tags = append(tags, ast.ErrorTagExpr{Position: tag.Position, SetName: tag.SetName, Tag: tag.Tag})
		}
		return &ast.ErrorSetExpr{Position: n.Position, Tags: tags, HasEllipsis: n.HasEllipsis}
	case *ast.ErrorUnionTypeExpr:
		return &ast.ErrorUnionTypeExpr{Position: n.Position, Value: substituteAssocTypeExpr(n.Value, assocExprs), Errors: substituteAssocTypeExpr(n.Errors, assocExprs)}
	case *ast.OptionalTypeExpr:
		return &ast.OptionalTypeExpr{Position: n.Position, Value: substituteAssocTypeExpr(n.Value, assocExprs)}
	case *ast.TupleTypeExpr:
		fields := make([]ast.TupleTypeField, 0, len(n.Fields))
		for _, field := range n.Fields {
			fields = append(fields, ast.TupleTypeField{Position: field.Position, Name: field.Name, Type: substituteAssocTypeExpr(field.Type, assocExprs)})
		}
		return &ast.TupleTypeExpr{Position: n.Position, Fields: fields, Region: n.Region}
	default:
		return expr
	}
}
func (a *Analyzer) deriveImplMethodBody(decl *ast.ImplDecl, spec *implDeriveSpec, method *ast.ExternFuncDecl, sig *derivedMethodSignature) ([]ast.Stmt, bool) {
	if method == nil || sig == nil || spec == nil {
		return nil, false
	}
	if method.Variadic {
		a.errorf(method.Position, "cannot synthesize variadic impl method %q in impl of %q", method.Name, decl.InterfaceName)
		return nil, false
	}
	switch spec.Mode {
	case implDeriveFields:
		return a.deriveFieldAccessor(decl, method, sig)
	case implDeriveNullBuilder:
		return deriveNullBuilderBody(method.Position, sig.ReturnType, sig.ResolvedReturn), true
	default:
		return nil, false
	}
}

// A derived getter is an ordinary field projection. Emit it before body analysis
// so the same visibility, ownership and contract checks apply as for a written getter.
func (a *Analyzer) deriveFieldAccessor(decl *ast.ImplDecl, method *ast.ExternFuncDecl, sig *derivedMethodSignature) ([]ast.Stmt, bool) {
	pos := decl.Position
	record, ok := a.resolveType(decl.ForType).(*StructType)
	if !ok || record.Decl == nil || len(sig.Params) != 1 || len(sig.GenericParams) != 0 || sig.Params[0].Mutable {
		a.errorf(pos, "@derive(fields) requires a record and a single Self& receiver for %q", method.Name)
		return nil, false
	}
	ref, _ := method.Params[0].Type.(*ast.RefType)
	if ref == nil || !isDerivedSelf(ref.Elem) {
		a.errorf(pos, "@derive(fields) requires a Self& receiver for %q", method.Name)
		return nil, false
	}
	for _, member := range record.Decl.Fields {
		if member.Name == method.Name && member.Private {
			a.errorf(pos, "@derive(fields) cannot expose private field %q", method.Name)
			return nil, false
		}
	}
	field, found := record.Fields[method.Name]
	if !found || field.Ghost || field.Phantom || field.IsTail || sig.ResolvedReturn == nil || !SameType(field.Type, sig.ResolvedReturn) || a.containsAffineHandleValues(field.Type, nil) {
		a.errorf(pos, "@derive(fields) requires a copyable field %q matching the protocol return type", method.Name)
		return nil, false
	}
	receiver := &ast.Ident{Position: pos, Name: sig.Params[0].Name}
	access := &ast.FieldExpr{Position: pos, Object: receiver, Field: method.Name}
	return []ast.Stmt{&ast.ReturnStmt{Position: pos, Value: access}}, true
}

func isDerivedSelf(expr ast.TypeExpr) bool {
	name, ok := expr.(*ast.NamedType)
	return ok && name.Name == staticInterfaceSelfName
}

func deriveNullBuilderBody(pos lexer.Pos, returnType ast.TypeExpr, resolvedReturn Type) []ast.Stmt {
	if resolvedReturn == nil || isVoidType(resolvedReturn) || returnType == nil {
		return []ast.Stmt{&ast.PassStmt{Position: pos}}
	}
	return typedZeroedReturnBody(pos, returnType)
}
func typedZeroedReturnBody(pos lexer.Pos, returnType ast.TypeExpr) []ast.Stmt {
	const tempName = "__derived_result"
	return []ast.Stmt{
		&ast.VarDeclStmt{Position: pos, Name: tempName, Type: returnType, Value: &ast.ZeroedLit{Position: pos}},
		&ast.ReturnStmt{Position: pos, Value: &ast.Ident{Position: pos, Name: tempName}},
	}
}
func parseBuilderConstructorMatches(params []ast.ParamDecl, paramTypes []Type, fields []parseBuilderField) bool {
	if len(params) != len(fields) || len(paramTypes) != len(fields) {
		return false
	}
	paramByName := make(map[string]Type, len(params))
	for i, param := range params {
		if param.Name == "" {
			return false
		}
		if _, exists := paramByName[param.Name]; exists {
			return false
		}
		paramByName[param.Name] = StripAggregateStateType(paramTypes[i])
	}
	for _, field := range fields {
		paramType, ok := paramByName[field.Name]
		if !ok || field.Type == nil || !SameType(StripAggregateStateType(field.Type), paramType) {
			return false
		}
	}
	return true
}
func filterParseBuilderCandidatesByMethodName(methodName string, candidates []parseBuilderConstructorCandidate) []parseBuilderConstructorCandidate {
	if len(candidates) <= 1 {
		return candidates
	}
	suffix := strings.TrimPrefix(methodName, "make_")
	if suffix == methodName || suffix == "" {
		return nil
	}
	keys := parseBuilderMethodNameKeys(suffix)
	if len(keys) == 0 {
		return nil
	}
	filtered := make([]parseBuilderConstructorCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		targetKey := normalizeParseBuilderName(lastQualifiedNamePart(candidate.QualifiedName))
		if keys[targetKey] {
			filtered = append(filtered, candidate)
		}
	}
	return filtered
}
func parseBuilderMethodNameKeys(suffix string) map[string]bool {
	keys := map[string]bool{}
	add := func(value string) {
		normalized := normalizeParseBuilderName(value)
		if normalized != "" {
			keys[normalized] = true
		}
	}
	add(suffix)
	if strings.HasSuffix(suffix, "_stmt") {
		trimmed := strings.TrimSuffix(suffix, "_stmt")
		add(trimmed)
		add(trimmed + "_lit")
	}
	if !strings.HasSuffix(suffix, "_lit") {
		add(suffix + "_lit")
	}
	return keys
}
