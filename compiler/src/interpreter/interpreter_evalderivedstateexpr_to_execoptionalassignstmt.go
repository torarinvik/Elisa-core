package interpreter

import (
	"elisacore/src/ast"
	"elisacore/src/semantic"
	"fmt"
	"strconv"
	"unicode/utf8"
)

func (i *Interpreter) evalDerivedStateExpr(frame *frame, expr ast.Expr, self Value) (Value, error) {
	if path, ok := interpreterDerivedStateSelfPath(expr); ok {
		return i.evalDerivedStateSelfPath(self, path)
	}
	switch n := expr.(type) {
	case *ast.ParenExpr:
		return i.evalDerivedStateExpr(frame, n.Inner, self)
	case *ast.IntLit:
		return parseIntLiteral(n)
	case *ast.FloatLit:
		value, err := strconv.ParseFloat(n.Value, 64)
		if err != nil {
			return VoidValue(), err
		}
		return FloatValue(value), nil
	case *ast.StringLit:
		return StringValue(n.Value), nil
	case *ast.CharLit:
		if n.Value == "" {
			return IntValue(0), nil
		}
		r, _ := utf8.DecodeRuneInString(n.Value)
		return IntValue(int64(r)), nil
	case *ast.BoolLit:
		return BoolValue(n.Value), nil
	case *ast.NullLit:
		return NullValue(), nil
	case *ast.UnaryExpr:
		operand, err := i.evalDerivedStateExpr(frame, n.Operand, self)
		if err != nil {
			return VoidValue(), err
		}
		return evalUnaryOp(n.Op, operand)
	case *ast.BinaryExpr:
		if n.LoweredCall != nil {
			return i.evalExpr(frame, n.LoweredCall)
		}
		left, err := i.evalDerivedStateExpr(frame, n.Left, self)
		if err != nil {
			return VoidValue(), err
		}
		right, err := i.evalDerivedStateExpr(frame, n.Right, self)
		if err != nil {
			return VoidValue(), err
		}
		return evalBinaryOp(n.Op, left, right)
	default:
		return VoidValue(), fmt.Errorf("unsupported derived-state expression %T", expr)
	}
}
func (i *Interpreter) evalDerivedStateSelfPath(self Value, path []string) (Value, error) {
	value := self
	if len(path) == 0 {
		return value.Clone(), nil
	}
	for _, field := range path {
		if value.kind != valueStruct || value.structVal == nil {
			return VoidValue(), fmt.Errorf("derived-state field access requires a struct value")
		}
		next, ok := value.structVal.Fields[field]
		if !ok {
			return VoidValue(), fmt.Errorf("struct %s has no field %q", value.structVal.Name, field)
		}
		value = next
	}
	return value.Clone(), nil
}
func interpreterDerivedStateSelfPath(expr ast.Expr) ([]string, bool) {
	switch n := expr.(type) {
	case *ast.Ident:
		if n.Name == "self" {
			return nil, true
		}
		return nil, false
	case *ast.FieldExpr:
		path, ok := interpreterDerivedStateSelfPath(n.Object)
		if !ok {
			return nil, false
		}
		return append(path, n.Field), true
	case *ast.ParenExpr:
		return interpreterDerivedStateSelfPath(n.Inner)
	default:
		return nil, false
	}
}

// evalPositionalArgs evaluates a call's arguments left to right as positional values, for
// passing to a host mock (which receives them positionally, e.g. self, addr).
func (i *Interpreter) evalPositionalArgs(frame *frame, argExprs []ast.Expr) ([]Value, error) {
	args := make([]Value, 0, len(argExprs))
	for _, argExpr := range argExprs {
		value, err := i.evalExpr(frame, argExpr)
		if err != nil {
			return nil, err
		}
		args = append(args, value)
	}
	return args, nil
}

func mockCallName(funcExpr ast.Expr) (string, bool) {
	switch f := funcExpr.(type) {
	case *ast.Ident:
		if f == nil {
			return "", false
		}
		name, _ := semantic.CutRootSpelling(f.Name)
		return name, true
	case *ast.FieldExpr:
		return interpreterQualifiedFieldName(f)
	}
	return "", false
}

func (i *Interpreter) evalCallExpr(frame *frame, expr *ast.CallExpr) (Value, error) {
	if expr != nil && expr.Safe {
		return i.evalSafeCallExpr(frame, expr)
	}
	// Intercept mocked calls by their syntactic name before resolving the callee, so an
	// extern (which has no value in the interpreter) can still be served by a mock.
	if len(i.mocks) > 0 {
		if name, ok := mockCallName(expr.Func); ok {
			if mockFn, ok := i.mocks[name]; ok {
				args, err := i.evalPositionalArgs(frame, expr.LoweredArgs())
				if err != nil {
					return VoidValue(), err
				}
				return mockFn(args)
			}
		}
	}
	calleeValue, err := i.evalExpr(frame, expr.Func)
	if err != nil {
		return VoidValue(), err
	}
	return i.invokeCallValue(frame, expr, calleeValue, expr.LoweredArgs(), false)
}
func (i *Interpreter) evalSafeCallExpr(frame *frame, expr *ast.CallExpr) (Value, error) {
	fieldExpr, ok := expr.Func.(*ast.FieldExpr)
	if !ok || fieldExpr == nil || fieldExpr.Object == nil {
		return VoidValue(), fmt.Errorf("optional call requires member-call syntax")
	}
	receiverValue, err := i.evalExpr(frame, fieldExpr.Object)
	if err != nil {
		return VoidValue(), err
	}
	if receiverValue.IsNull() {
		if i.safeCallReturnsVoid(expr) {
			return VoidValue(), nil
		}
		return NullValue(), nil
	}
	if i != nil && i.result != nil && i.result.SafeCalls != nil {
		if info, ok := i.result.SafeCalls[expr]; ok && info != nil && info.ResolvedFuncName != "" {
			args := make([]Value, 0, 1+len(info.TailArgs)+len(info.ImplicitArgs))
			args = append(args, receiverValue.Clone())
			for _, argExpr := range info.TailArgs {
				value, err := i.evalExpr(frame, argExpr)
				if err != nil {
					return VoidValue(), err
				}
				args = append(args, value)
			}
			for _, argExpr := range info.ImplicitArgs {
				value, err := i.evalExpr(frame, argExpr)
				if err != nil {
					return VoidValue(), err
				}
				args = append(args, value)
			}
			return i.callFunctionByName(info.ResolvedFuncName, args)
		}
	}
	calleeValue, err := interpreterFieldValue(receiverValue, fieldExpr.Field)
	if err != nil {
		return VoidValue(), err
	}
	return i.invokeCallValue(frame, expr, calleeValue, expr.LoweredArgs(), false)
}
func (i *Interpreter) invokeCallValue(frame *frame, expr *ast.CallExpr, calleeValue Value, argExprs []ast.Expr, prependNamed bool) (Value, error) {
	if calleeValue.kind != valueFunction {
		return VoidValue(), fmt.Errorf("cannot call non-function value %s", calleeValue.String())
	}
	if calleeValue.lambdaVal != nil {
		return i.callLambda(calleeValue.lambdaVal, expr, frame, argExprs, prependNamed)
	}
	name := calleeValue.funcName
	if mockFn, ok := i.mocks[name]; ok {
		args, err := i.evalPositionalArgs(frame, argExprs)
		if err != nil {
			return VoidValue(), err
		}
		return mockFn(args)
	}
	if runtimeFn, ok := i.runtimeFuncs[name]; ok {
		positional, named, err := i.evalCallArgsForParams(frame, expr, argExprs, prependNamed, runtimeFn.params)
		if err != nil {
			return VoidValue(), err
		}
		if len(named) == 0 {
			return runtimeFn.fn(positional)
		}
		bound := map[string]Value{}
		if err := bindCallArgs(bound, runtimeFn.params, positional, named, func(e ast.Expr) (Value, error) {
			return i.evalExpr(frame, e)
		}); err != nil {
			return VoidValue(), fmt.Errorf("%s: %w", expr.Pos(), err)
		}
		ordered := make([]Value, 0, len(runtimeFn.params))
		for _, param := range runtimeFn.params {
			ordered = append(ordered, bound[param.Name].Clone())
		}
		return runtimeFn.fn(ordered)
	}
	if decl, ok := i.functions[name]; ok && decl != nil {
		positional, named, err := i.evalCallArgsForParams(frame, expr, argExprs, prependNamed, i.loweredFuncParams(name, decl))
		if err != nil {
			return VoidValue(), err
		}
		return i.callFunction(name, decl, positional, named)
	}
	if decl, ok := i.lookupStructDecl(name); ok && decl != nil {
		positional, named, err := i.evalCallArgsForStruct(frame, expr, argExprs, prependNamed, decl)
		if err != nil {
			return VoidValue(), err
		}
		if len(named) != 0 {
			return i.constructStruct(decl, positional, named)
		}
		return i.constructStruct(decl, positional, nil)
	}
	positional := make([]Value, 0, len(argExprs))
	named := map[string]Value{}
	for index, argExpr := range argExprs {
		value, err := i.evalExpr(frame, argExpr)
		if err != nil {
			return VoidValue(), err
		}
		if !prependNamed {
			if name := loweredCallArgName(expr, index); name != "" {
				named[name] = value
			} else {
				positional = append(positional, value)
			}
			continue
		}
		if name := loweredCallArgName(expr, index+1); name != "" {
			named[name] = value
		} else {
			positional = append(positional, value)
		}
	}
	return VoidValue(), fmt.Errorf("unknown callable %q", name)
}

// LoweredArgs uses formal parameter order after semantic resolution. Source
// argument labels apply only when the call is still in source order.
func loweredCallArgName(expr *ast.CallExpr, index int) string {
	if expr.ResolvedArgsValid && expr.ResolvedCommonArgs == nil {
		return ""
	}
	return expr.ArgName(index)
}

func (i *Interpreter) evalCallArgsForParams(frame *frame, expr *ast.CallExpr, argExprs []ast.Expr, prependNamed bool, params []ast.ParamDecl) ([]Value, map[string]Value, error) {
	positional := make([]Value, 0, len(argExprs))
	named := map[string]Value{}
	paramByName := map[string]ast.ParamDecl{}
	for _, param := range params {
		paramByName[param.Name] = param
	}
	for index, argExpr := range argExprs {
		nameIndex := index
		if prependNamed {
			nameIndex = index + 1
		}
		argName := loweredCallArgName(expr, nameIndex)
		var typ ast.TypeExpr
		if argName != "" {
			if param, ok := paramByName[argName]; ok {
				typ = param.Type
			}
		} else if index < len(params) {
			typ = params[index].Type
		}
		value, err := i.evaluateInitializer(frame, typ, argExpr)
		if err != nil {
			return nil, nil, err
		}
		if argName != "" {
			named[argName] = value
		} else {
			positional = append(positional, value)
		}
	}
	return positional, named, nil
}
func (i *Interpreter) evalCallArgsForStruct(frame *frame, expr *ast.CallExpr, argExprs []ast.Expr, prependNamed bool, decl *ast.StructDecl) ([]Value, map[string]Value, error) {
	positional := make([]Value, 0, len(argExprs))
	named := map[string]Value{}
	fieldByName := map[string]ast.FieldDecl{}
	for _, field := range decl.Fields {
		fieldByName[field.Name] = field
	}
	for index, argExpr := range argExprs {
		nameIndex := index
		if prependNamed {
			nameIndex = index + 1
		}
		argName := loweredCallArgName(expr, nameIndex)
		var typ ast.TypeExpr
		if argName != "" {
			if field, ok := fieldByName[argName]; ok {
				typ = field.Type
			}
		} else if index < len(decl.Fields) {
			typ = decl.Fields[index].Type
		}
		value, err := i.evaluateInitializer(frame, typ, argExpr)
		if err != nil {
			return nil, nil, err
		}
		if argName != "" {
			named[argName] = value
		} else {
			positional = append(positional, value)
		}
	}
	return positional, named, nil
}
func (i *Interpreter) callLambda(lambda *lambdaValue, expr *ast.CallExpr, callerFrame *frame, argExprs []ast.Expr, prependNamed bool) (Value, error) {
	if lambda == nil || lambda.expr == nil {
		return VoidValue(), fmt.Errorf("missing lambda value")
	}
	positional := make([]Value, 0, len(argExprs))
	named := map[string]Value{}
	for index, argExpr := range argExprs {
		value, err := i.evalExpr(callerFrame, argExpr)
		if err != nil {
			return VoidValue(), err
		}
		if !prependNamed {
			if name := loweredCallArgName(expr, index); name != "" {
				named[name] = value
			} else {
				positional = append(positional, value)
			}
			continue
		}
		if name := loweredCallArgName(expr, index+1); name != "" {
			named[name] = value
		} else {
			positional = append(positional, value)
		}
	}
	callFrame := &frame{locals: map[string]Value{}}
	if callerFrame != nil {
		callFrame.namespace = callerFrame.namespace
		callFrame.function = callerFrame.function + ".lambda"
	}
	for name, value := range lambda.captures {
		callFrame.locals[name] = value.Clone()
	}
	if err := bindCallArgs(callFrame.locals, lambda.expr.Params, positional, named, func(e ast.Expr) (Value, error) {
		return i.evalExpr(callFrame, e)
	}); err != nil {
		return VoidValue(), fmt.Errorf("%s: %w", lambda.expr.Pos(), err)
	}
	if lambda.expr.BodyExpr != nil {
		return i.evalExpr(callFrame, lambda.expr.BodyExpr)
	}
	signal, err := i.execBlock(callFrame, lambda.expr.Body)
	if err != nil {
		return VoidValue(), err
	}
	if signal.kind == signalReturn {
		return signal.value, nil
	}
	if i.lambdaReturnsVoid(lambda.expr) {
		return VoidValue(), nil
	}
	return VoidValue(), fmt.Errorf("%s: reached end of lambda without return", lambda.expr.Pos())
}
func (i *Interpreter) lambdaReturnsVoid(expr *ast.LambdaExpr) bool {
	if expr == nil || i == nil || i.result == nil || i.result.ExprTypes == nil {
		return false
	}
	fnType, ok := i.result.ExprTypes[expr].(*semantic.FuncType)
	if !ok || fnType == nil {
		return false
	}
	return semantic.SameType(fnType.Return, i.result.NamedTypes["void"])
}
func interpreterFieldValue(obj Value, field string) (Value, error) {
	obj = derefValue(obj)
	if field == "len" && (obj.kind == valueList || obj.kind == valueString) {
		length, err := valueSequenceLength(obj)
		return IntValue(length), err
	}
	if obj.kind != valueStruct || obj.structVal == nil {
		return VoidValue(), fmt.Errorf("field access requires a struct, got %s", obj.String())
	}
	value, ok := obj.structVal.Fields[field]
	if !ok {
		return VoidValue(), fmt.Errorf("struct %s has no field %q", obj.structVal.Name, field)
	}
	return value, nil
}
func (i *Interpreter) safeCallReturnsVoid(expr *ast.CallExpr) bool {
	if i == nil || i.result == nil || i.result.ExprTypes == nil || expr == nil {
		return false
	}
	return semantic.SameType(i.result.ExprTypes[expr], i.result.NamedTypes["void"])
}
func callableName(expr ast.Expr) (string, error) {
	switch n := expr.(type) {
	case *ast.Ident:
		return n.Name, nil
	case *ast.SpecializeExpr:
		return callableName(n.Operand)
	default:
		return "", fmt.Errorf("unsupported callable %T", expr)
	}
}
