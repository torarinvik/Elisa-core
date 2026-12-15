package semantic

import (
	"encoding/hex"
	"maps"
	"slices"
	"strings"

	"elisacore/src/ast"
	"elisacore/src/unparse"
)

const dynamicEffectArgumentPrefix = "$effect$"
const resumableProtocolCallbackFact = "protocol-callback."

// The suspended helper's implicit callbacks are resolved in the caller's
// installation. They must not be inherited by an escaping closure.
func resumableProtocolCallbacks(fn *ast.FuncDecl) map[string]ast.Expr {
	role := EffectRole(fn)
	if len(role) == 0 || role[0] != effectRoleSuspended {
		return nil
	}
	var callbacks map[string]ast.Expr
	for _, fact := range role[1:] {
		key, symbol, ok := strings.Cut(fact, "=")
		if !ok || !strings.HasPrefix(key, resumableProtocolCallbackFact) {
			continue
		}
		if callbacks == nil {
			callbacks = make(map[string]ast.Expr)
		}
		callbacks[strings.TrimPrefix(key, resumableProtocolCallbackFact)] = &ast.Ident{
			Position: fn.Pos(),
			Name:     symbol,
		}
	}
	return callbacks
}

// Specialization precedes value typing. Detect dynamic parameter shapes
// here because the typed signature can require callbacks even when a receiver
// is extracted from a container or introduced by iteration.
func dynamicProtocolParameterType(typ ast.TypeExpr) bool {
	switch value := typ.(type) {
	case *ast.NamedType:
		_, dynamic := ast.DynamicProtocol(value.Name)
		return dynamic
	case *ast.GenericType:
		_, dynamic := ast.DynamicProtocol(value.Name)
		return dynamic || slices.ContainsFunc(value.Args, dynamicProtocolParameterType)
	case *ast.BuiltinTypeExpr:
		return slices.ContainsFunc(value.TypeArgs, dynamicProtocolParameterType)
	case *ast.ArrayType:
		return dynamicProtocolParameterType(value.Elem)
	case *ast.OwnedType:
		return dynamicProtocolParameterType(value.Elem)
	case *ast.MutableType:
		return dynamicProtocolParameterType(value.Elem)
	case *ast.RefType:
		return dynamicProtocolParameterType(value.Elem)
	default:
		return false
	}
}

// A compiler-created suspension placeholder uses synthetic parameter names.
// A dynamic protocol passes the operation arguments positionally. Preserve
// every other assignability check for the callback's signature.
func (a *Analyzer) resumableProtocolCallbackAssignable(expression ast.Expr, expected, actual Type) bool {
	ident, ok := expression.(*ast.Ident)
	if !ok {
		return false
	}
	symbol, found := a.globalScope.Lookup(ident.Name)
	if !found || symbol == nil {
		return false
	}
	declaration, _ := symbol.Node.(*ast.FuncDecl)
	role := EffectRole(declaration)
	if len(role) == 0 || role[0] != "suspend" {
		return false
	}
	expectedFunction, ok := expected.(*FuncType)
	actualFunction, valid := actual.(*FuncType)
	if !ok || !valid || len(expectedFunction.Params) != len(actualFunction.Params) {
		return false
	}
	positional := *actualFunction
	positional.ExplicitParamNames = expectedFunction.ExplicitParamNames
	return AssignableTo(expected, &positional)
}

func dynamicEffectArgument(effect abstractEffect, operation string) string {
	identity := effect.name
	if len(effect.args) != 0 {
		arguments := make([]string, len(effect.args))
		for index, argument := range effect.args {
			arguments[index] = unparse.FormatType(argument)
		}
		identity += "[" + strings.Join(arguments, ",") + "]"
	}
	return dynamicEffectArgumentPrefix + hex.EncodeToString([]byte(identity)) + "$" + operation
}

func (a *Analyzer) dynamicEffectOperations(effect abstractEffect) map[string]*FuncType {
	iface := a.staticInterfaces[effect.name]
	if iface == nil || !iface.Decl.IsEffect || len(iface.Decl.GenericParams) != len(effect.args) {
		return nil
	}
	var substitutions map[string]Type
	if len(effect.args) != 0 {
		substitutions = make(map[string]Type, len(effect.args))
		for index, parameter := range iface.Decl.GenericParams {
			substitutions[parameter.Name] = a.resolveType(effect.args[index])
		}
	}
	operations := make(map[string]*FuncType, len(iface.Methods))
	for name, method := range iface.Methods {
		signature := method.Signature
		if substitutions != nil {
			signature, _ = a.substituteType(signature, substitutions, nil, nil, nil).(*FuncType)
		}
		if dynamicEffectOperationSupported(signature) {
			operations[name] = signature
		}
	}
	return operations
}

// Dynamic methods receive the operation functions from their caller. A package
// and its method table carry no handler state, so one package can be used under
// any installation with the same effect signature.
func (a *Analyzer) dynamicEffectSignature(original *FuncType) *FuncType {
	if original == nil {
		return nil
	}
	var callbacks map[string]*FuncType
	for _, ref := range original.DeclaredPermissionRefs {
		resolved, ok := a.abstractEffectRef(ref, nil)
		if !ok || len(resolved.args) != 0 && len(original.GenericParams) != 0 {
			continue
		}
		for operation, signature := range a.dynamicEffectOperations(resolved) {
			name := dynamicEffectArgument(resolved, operation)
			if funcTypeHasImplicitParam(original, name) {
				continue
			}
			if callbacks == nil {
				callbacks = make(map[string]*FuncType)
			}
			callbacks[name] = signature
		}
	}
	if len(callbacks) == 0 {
		return original
	}
	result := *original
	result.ExplicitParamCount = funcTypeExplicitParamCount(original)
	result.ImplicitParamNames = slices.Clone(original.ImplicitParamNames)
	result.Params = slices.Clone(original.Params)
	// Source qualifiers and aliases must not change argument order between units.
	for _, name := range slices.Sorted(maps.Keys(callbacks)) {
		result.ImplicitParamNames = append(result.ImplicitParamNames, name)
		result.Params = append(result.Params, callbacks[name])
	}
	return &result
}

func dynamicEffectOperationSupported(signature *FuncType) bool {
	if signature == nil || signature.Variadic || len(signature.GenericParams)+len(signature.RegionParams)+len(signature.ImplicitParamNames)+len(signature.DeclaredPermissionRefs) != 0 {
		return false
	}
	seen := make(map[Type]bool)
	for _, param := range signature.Params {
		if !dynamicEffectBorrowedValueSupported(param, seen) {
			return false
		}
	}
	return dynamicValueType(signature.Return, seen)
}

func (a *Analyzer) collectDynamicEffectArguments(decls []scopedDecl) {
	implementationScopes := make(map[*ast.ImplDecl]scopedDecl)
	for _, scoped := range decls {
		if impl, ok := scoped.Decl.(*ast.ImplDecl); ok {
			implementationScopes[impl] = scoped
		}
	}
	for _, impl := range a.staticImpls {
		protocol := a.staticInterfaces[impl.InterfaceName]
		if protocol == nil || protocol.Decl.IsEffect || len(impl.TypeParams) != 0 {
			continue
		}
		scope, known := implementationScopes[impl.Decl]
		if !known {
			continue
		}
		for name, method := range impl.Methods {
			slot := protocol.Methods[name]
			if slot == nil || !dynamicMethodSupported(slot, true) {
				continue
			}
			declared, ok := method.Type.(*FuncType)
			if ok && method.Kind == SymbolFunc && len(declared.DeclaredPermissionRefs) != 0 {
				a.withResolutionContext(scope.Namespace, scope.Usings, func() {
					*declared = *a.dynamicEffectSignature(declared)
				})
			}
		}
	}
	for _, scoped := range decls {
		fn, ok := scoped.Decl.(*ast.FuncDecl)
		if !ok || fn.Static || fn.IsContract {
			continue
		}
		sym := a.funcDeclSymbols[fn]
		if sym == nil {
			continue
		}
		signature, ok := sym.Type.(*FuncType)
		if !ok || len(signature.DeclaredPermissionRefs) == 0 {
			continue
		}
		seen := make(map[Type]bool)
		for _, param := range signature.Params[:funcTypeExplicitParamCount(signature)] {
			if reference, ok := param.(*RefType); ok {
				param = reference.Elem
			}
			if a.typeContainsWithSeen(param, isDynamicEffectReceiver, "dynamic receiver traversal", seen, 0) {
				a.withResolutionContext(scoped.Namespace, scoped.Usings, func() {
					*signature = *a.dynamicEffectSignature(signature)
				})
				break
			}
		}
	}
}

func isDynamicEffectReceiver(value Type) bool {
	_, dynamic := DynamicProtocolOf(value)
	return dynamic
}

func (a *Analyzer) bindDynamicEffectArguments(fn *ast.FuncDecl, signature *FuncType) {
	explicit := funcTypeExplicitParamCount(signature)
	for index, name := range signature.ImplicitParamNames {
		if strings.HasPrefix(name, dynamicEffectArgumentPrefix) {
			parameter := explicit + index
			a.defineLocal(&Symbol{Name: name, Kind: SymbolParam, Type: signature.Params[parameter], Node: fn, ParamIndex: parameter}, fn.Pos())
		}
	}
}

func (a *Analyzer) dynamicEffectBindings(stmt *ast.CanStmt, handler *EffectHandler) map[string]ast.Expr {
	if handler == nil {
		return nil
	}
	effect := a.installedEffect(stmt.Permissions, handler)
	bound, matches := handler.typeBindings(effect)
	if !matches {
		return nil
	}
	var bindings map[string]ast.Expr
	for operation, signature := range a.dynamicEffectOperations(effect) {
		symbol := handler.MethodSymbols[operation]
		if symbol == "" {
			continue
		}
		if bindings == nil {
			bindings = make(map[string]ast.Expr)
		}
		name := dynamicEffectArgument(effect, operation)
		// Even an unsupported clause shadows an enclosing installation.
		bindings[name] = a.dynamicEffectCallback(stmt, handler, bound, operation, signature)

	}
	return bindings
}

// The generated closure is an operand of a synchronous call only. Source
// code cannot name the callback or forward it except as another such operand.
func (a *Analyzer) dynamicEffectCallback(stmt *ast.CanStmt, handler *EffectHandler, bound map[string]ast.TypeExpr, operationName string, operation *FuncType) ast.Expr {
	if handler.Resumable {
		return nil
	}
	callee := handler.clauseCallee(operationName, bound, stmt.Pos())
	captureCount := len(stmt.HandlerArgs)
	if captureCount != len(handler.Decl.HandlerParams) {
		return nil
	}
	generic := len(handler.Decl.GenericParams) != 0
	if captureCount == 0 && !generic {
		return callee
	}
	if captureCount != 0 {
		clause, found := a.globalScope.Lookup(handler.MethodSymbols[operationName])
		if !found {
			return nil
		}
		signature, valid := clause.Type.(*FuncType)
		if !valid || funcTypeExplicitParamCount(signature) != captureCount+len(operation.Params) {
			return nil
		}
		var bindings map[string]Type
		if generic {
			bindings = make(map[string]Type, len(bound))
			for name, binding := range bound {
				bindings[name] = a.resolveType(binding)
			}
		}
		seen := make(map[Type]bool)
		for index, capture := range stmt.HandlerArgs {
			captureType := signature.Params[index]
			if generic {
				captureType = a.substituteType(captureType, bindings, nil, nil, nil)
			}
			if _, binding := capture.(*ast.Ident); !binding || !dynamicEffectBorrowedValueSupported(captureType, seen) {
				return nil
			}
		}
	}
	arguments := slices.Clone(stmt.HandlerArgs)
	if len(operation.ExplicitParamNames) != len(operation.Params) {
		return nil
	}
	params := make([]ast.ParamDecl, len(operation.Params))
	for index, name := range operation.ExplicitParamNames {
		if name == "" {
			return nil
		}
		params[index] = ast.ParamDecl{Position: stmt.Pos(), Name: name}
		arguments = append(arguments, &ast.Ident{Position: stmt.Pos(), Name: name})
	}
	return &ast.LambdaExpr{
		Position: stmt.Pos(),
		Keyword:  "lambda",
		Params:   params,
		BodyExpr: &ast.CallExpr{Position: stmt.Pos(), Func: callee, Args: arguments},
	}
}

// A synchronous callback can capture or accept a shared reference without
// transferring ownership or acquiring write access. References are excluded
// from callback results, where the caller could otherwise retain the borrow.
func dynamicEffectBorrowedValueSupported(value Type, seen map[Type]bool) bool {
	if reference, ok := value.(*RefType); ok {
		return !reference.Mutable && !reference.Linear && reference.State == RefStateNonNull && dynamicValueType(reference.Elem, seen)
	}
	return dynamicValueType(value, seen)
}

// A returned or asynchronously invoked closure cannot inherit a handler
// installed in the function that created it. Ordinary non-effect implicit
// bindings, such as packed stores, retain their existing scope behavior.
func withoutDynamicEffectBindings(scopes []map[string]ast.Expr) []map[string]ast.Expr {
	for _, scope := range scopes {
		for name := range scope {
			if !strings.HasPrefix(name, dynamicEffectArgumentPrefix) {
				continue
			}
			result := make([]map[string]ast.Expr, 0, len(scopes))
			for _, bindings := range scopes {
				filtered := make(map[string]ast.Expr)
				for key, binding := range bindings {
					if !strings.HasPrefix(key, dynamicEffectArgumentPrefix) {
						filtered[key] = binding
					}
				}
				result = append(result, filtered)
			}
			return result
		}
	}
	return scopes
}

func describeDynamicEffectArgument(name string) string {
	family, operation, _ := strings.Cut(strings.TrimPrefix(name, dynamicEffectArgumentPrefix), "$")
	decoded, _ := hex.DecodeString(family)
	return string(decoded) + "." + operation
}
