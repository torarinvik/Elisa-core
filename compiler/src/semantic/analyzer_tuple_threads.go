package semantic

import "elisacore/src/ast"

// Only a single call can supply threads. Recovery can take another path.
func tupleThreadCall(n *ast.TupleBindStmt) *ast.CallExpr {
	e := n.Value
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.Inner
		case *ast.CanExpr:
			e = x.Expr
		case *ast.GetExpr:
			if x.Fallback != nil || x.Recovery != nil {
				return nil
			}
			e = x.Value
		case *ast.TryExpr:
			if x.Fallback != nil || x.Recovery != nil {
				return nil
			}
			e = x.Value
		case *ast.CallExpr:
			roots := callMutableArgRoots(x)
			for _, name := range n.Names {
				if roots[name.Name] {
					return x
				}
			}
			return nil
		default:
			return nil
		}
	}
}

// Match ordered arguments after overload and UFCS resolution. Explicit
// rebind claims are checked separately and never inferred here.
func (a *Analyzer) claimTupleThreads(call *ast.CallExpr, decl *ast.FuncDecl, args []ast.Expr) {
	if len(call.LmutRebindClaims) != 0 {
		return
	}
	for i, param := range decl.Params {
		if i >= len(args) || !astParamIsLmut(param.Type) {
			continue
		}
		a.claimTupleRoot(call, args[i])
	}
}

func (a *Analyzer) claimTupleRoot(call *ast.CallExpr, argument ast.Expr) {
	root, path, ok := a.namedStateMutationTargetPath(argument)
	if !ok || root == nil || len(path) != 0 {
		return
	}
	for _, target := range a.tupleTargets {
		if target.Name == root.Name {
			call.LmutRebindClaims = append(call.LmutRebindClaims, ast.LmutRebindClaim{Position: target.Position, Name: target.Name})
			return
		}
	}
}

// Preserve ordinary assignment and discard checks without analyzing the call
// twice. Later passes see the same scalar statement as a handwritten binding.
func (a *Analyzer) lowerTupleThreads(n *ast.TupleBindStmt, call *ast.CallExpr, result Type) bool {
	kept := make([]ast.TupleBindName, 0, len(n.Names))
next:
	for _, name := range n.Names {
		for _, claim := range call.LmutRebindClaims {
			if name.Position == claim.Position {
				continue next
			}
		}
		kept = append(kept, name)
	}
	switch len(kept) {
	case 0:
		if !isVoidType(result) {
			a.errorf(n.Pos(), "threaded call returns %s; bind the result or discard it explicitly with _", result)
		}
		n.Threaded = &ast.ExprStmt{Position: n.Position, Expr: n.Value}
		a.recordTryPostconditions(n.Value)
		a.recordDArrayResizeLength(n.Value)
	case 1:
		name := kept[0]
		if name.Name == "_" {
			discard := &ast.DiscardStmt{Position: n.Position, Value: n.Value}
			n.Threaded = discard
			a.checkDiscard(discard, result)
		} else {
			assign := &ast.AssignStmt{Position: name.Position, Target: &ast.Ident{Position: name.Position, Name: name.Name}, Value: n.Value}
			n.Threaded = assign
			a.analyzeAssignmentStmt(assign, result)
		}
	default:
		n.Names = kept
		return false
	}
	return true
}

func (a *Analyzer) analyzeTupleBind(n *ast.TupleBindStmt) {
	// A direct call can return a tuple, mutate arguments, or do both.
	// Resolve it once before choosing the number of value destinations.
	var candidate *ast.CallExpr
	if !n.Declare {
		candidate = tupleThreadCall(n)
	}

	var expectedTuple Type
	targetTypes := make([]Type, len(n.Names))
	if !n.Declare && candidate == nil {
		expectedFields := make([]TupleField, 0, len(n.Names))
		for i, binding := range n.Names {
			if binding.Name == "_" {
				expectedFields = append(expectedFields, TupleField{Name: binding.Name})
				continue
			}
			target := &ast.Ident{Position: binding.Position, Name: binding.Name}
			targetTypes[i] = a.assignmentTargetType(target)
			expectedFields = append(expectedFields, TupleField{Name: binding.Name, Type: targetTypes[i]})
		}
		expectedTuple = &TupleType{Fields: expectedFields}
	}
	savedReassign := a.reassignTargets
	a.reassignTargets = tupleBindTargetSet(n.Names)
	savedCall, savedTargets := a.tupleCall, a.tupleTargets
	a.tupleCall, a.tupleTargets = candidate, n.Names
	valueType := a.analyzeValueExpr(n.Value, expectedTuple)
	// Built-in mutators such as darray.pop have no function declaration.
	// Check the resolved receiver type before treating it as a thread.
	if candidate != nil && len(candidate.LmutRebindClaims) == 0 {
		if receiver, ok := a.threadedBuiltinReceiver(candidate); ok {
			a.claimTupleRoot(candidate, receiver)
		}
	}
	a.tupleCall, a.tupleTargets = savedCall, savedTargets
	a.reassignTargets = savedReassign
	if candidate != nil && len(candidate.LmutRebindClaims) != 0 {
		if a.lowerTupleThreads(n, candidate, valueType) {
			return
		}
	}
	if candidate != nil {
		// A non-void candidate is a real destructure; recover the target types the
		// normal path expects (they were skipped above to keep the RHS uncoerced).
		for i, binding := range n.Names {
			if binding.Name != "_" {
				targetTypes[i] = a.assignmentTargetType(&ast.Ident{Position: binding.Position, Name: binding.Name})
			}
		}
	}
	fields, ok := a.resolvedStructFields(valueType)
	if !ok {
		a.errorf(n.Pos(), "tuple destructuring requires a tuple value, got %s", valueType)
		return
	}
	if _, isTuple := StripAggregateStateType(valueType).(*TupleType); !isTuple {
		a.errorf(n.Pos(), "tuple destructuring requires a tuple value, got %s", valueType)
		return
	}
	ownedProtocolTuple := a.ownsDynamicProtocolValue(valueType, nil, 0)
	if ownedProtocolTuple {
		a.consumeAffineValueExpr(n.Value, valueType, "tuple destructuring")
	}
	if len(n.Names) != len(fields) {
		a.errorf(n.Pos(), "tuple destructuring expects %d bindings, got %d", len(fields), len(n.Names))
	}
	limit := len(n.Names)
	if len(fields) < limit {
		limit = len(fields)
	}
	for i := 0; i < limit; i++ {
		binding := n.Names[i]
		fieldExpr := &ast.FieldExpr{Position: binding.Position, Object: n.Value, Field: fields[i].Name}
		a.recordAnalyzedExprType(fieldExpr, fields[i].Type)
		if binding.Name == "_" {
			if n.Declare || ownedProtocolTuple {
				a.consumeAffineValueExpr(fieldExpr, fields[i].Type, "discard tuple element")
			}
			continue
		}
		if n.Declare {
			a.checkVoidTupleBinding(binding.Position, binding.Name, fields[i].Type)
			sym := &Symbol{Name: binding.Name, Kind: SymbolLocal, Type: fields[i].Type, Node: n, Mutable: false}
			a.defineLocal(sym, binding.Position)
			a.recordValueBinding(sym, fieldExpr)
			a.recordFunctionValueBinding(sym, fieldExpr)
			a.recordImmutableSymbolOptimizationFacts(sym, fieldExpr)
			a.recordBorrowedOwnerRefBinding(sym, fieldExpr)
			a.recordRegionRefBinding(sym, fieldExpr)
			a.recordStorageViewBinding(sym, fieldExpr)
			continue
		}
		target := &ast.Ident{Position: binding.Position, Name: binding.Name}
		targetType := targetTypes[i]
		if targetType == nil {
			targetType = a.assignmentTargetType(target)
		}
		a.clearPackedVariantViewExpr(target)
		if !AssignableTo(targetType, fields[i].Type) {
			a.errorf(binding.Position, "cannot assign %s to %s", fields[i].Type, targetType)
			a.reportShapeMismatchNotes(binding.Position, targetType, fields[i].Type)
		}
		a.recordAssignmentRefinement(target, targetType, fields[i].Type)
		a.recordRegionRefAssignment(target, fieldExpr)
		a.recordStorageViewAssignment(target, targetType, fieldExpr)
		a.recordSpecializedValueTypeTarget(target, fields[i].Type)
		a.recordNamedStateAssignmentTarget(target, fieldExpr, fields[i].Type)
		a.reportOverwrittenOwner(target)
		a.clearAffineValueTarget(target)
		a.trackAffineValueTarget(target, targetType)
		a.markCreatedProtocolTarget(target, fieldExpr, targetType)
		a.recordBorrowedOwnerRefTarget(target, targetType, fieldExpr)
		a.recordFunctionValueTarget(target, fieldExpr)
		if AssignableTo(targetType, fields[i].Type) {
			a.bindActivePackedStoreType(targetType)
		}
		a.consumeAffineValueExpr(fieldExpr, targetType, "assignment")
	}
}
