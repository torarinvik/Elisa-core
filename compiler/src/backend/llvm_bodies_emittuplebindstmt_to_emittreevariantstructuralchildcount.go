//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
	"fmt"
)

func (s *functionState) emitTupleBindStmt(stmt *ast.TupleBindStmt) error {
	if stmt == nil {
		return nil
	}
	value, valueType, err := s.emitExpr(stmt.Value, nil)
	if err != nil {
		return err
	}
	if _, ok := semantic.StripAggregateStateType(valueType).(*semantic.TupleType); !ok {
		return fmt.Errorf("tuple destructuring requires a tuple value, got %s", valueType.String())
	}
	fields, err := s.g.structLiteralFields(valueType)
	if err != nil {
		return err
	}
	if len(stmt.Names) != len(fields) {
		return fmt.Errorf("tuple destructuring expects %d bindings, got %d", len(fields), len(stmt.Names))
	}
	limit := len(stmt.Names)
	if len(fields) < limit {
		limit = len(fields)
	}
	for i := 0; i < limit; i++ {
		name := stmt.Names[i].Name
		fieldValue := llvm.BuildExtractValue(s.builder, value, llvm.Unsigned(i), cStringFree("tuple.field"))
		if name == "_" {
			continue
		}
		if stmt.Declare {
			alloca, err := s.createEntryAlloca(name, fields[i].Type)
			if err != nil {
				return err
			}
			s.defineBinding(name, valueBinding{ptr: alloca, typ: fields[i].Type, mutable: false})
			llvm.BuildStore(s.builder, fieldValue, alloca)
			if semantic.OwnsDynamicProtocolValue(fields[i].Type) {
				if _, err := s.registerDropCleanup(name, alloca, fields[i].Type); err != nil {
					return err
				}
			}
			continue
		}
		target := &ast.Ident{Position: stmt.Names[i].Position, Name: name}
		s.invalidatePackedEnumStorageExpr(target)
		s.invalidatePackedEnumStoreOriginExpr(target)
		s.invalidatePackedCommonFieldValuesExpr(target)
		s.invalidatePackedVariantViewExpr(target)
		binding, ok := s.lookupBinding(name)
		if !ok {
			return fmt.Errorf("unknown tuple destructuring target %q", name)
		}
		if !binding.mutable {
			return fmt.Errorf("cannot assign to immutable binding %q", name)
		}
		coerced, err := s.coerceValue(fieldValue, fields[i].Type, binding.typ)
		if err != nil {
			return err
		}
		llvm.BuildStore(s.builder, coerced, binding.ptr)
		s.bindPackedStoreValue(binding.typ, coerced)
		s.invalidatePackedReadCaches()
	}
	return nil
}
func moveBindFieldName(arg ast.MoveBindArg) string {
	if arg.Field != "" {
		return arg.Field
	}
	return arg.Name
}
func (s *functionState) bindOwnedProtocolValue(name string, value llvm.ValueRef, typ semantic.Type) error {
	if name == "_" {
		slot, err := s.createEntryAlloca("protocol.discard", typ)
		if err != nil {
			return err
		}
		if err := s.storeValue(slot, value, typ, "protocol.discard"); err != nil {
			return err
		}
		return s.emitProtocolAggregateDrop(slot, typ)
	}
	if err := s.emitMoveBindLocal(name, typ, value); err != nil {
		return err
	}
	binding, _ := s.lookupBinding(name)
	_, err := s.registerDropCleanup(name, binding.ptr, typ)
	return err
}

func (s *functionState) emitOwnedProtocolRecordBindings(pattern *ast.MoveBindStructPattern, value llvm.ValueRef, typ semantic.Type) error {
	fields, err := s.g.structLiteralFields(semantic.StripAggregateStateType(typ))
	if err != nil {
		return err
	}
	bound := make([]bool, len(fields))
	for index, arg := range pattern.Args {
		field := structLiteralField{}
		if pattern.Brace {
			var found bool
			field, found = lookupStructLiteralField(fields, moveBindFieldName(arg))
			if !found {
				return fmt.Errorf("unknown field %q in owned record destructuring", moveBindFieldName(arg))
			}
		} else {
			if index >= len(fields) {
				return fmt.Errorf("invalid field %d in owned record destructuring", index)
			}
			field = fields[index]
		}
		if arg.Name == "_" {
			continue
		}
		bound[field.Index] = true
		element := llvm.BuildExtractValue(s.builder, value, llvm.Unsigned(field.Index), cStringFree("protocol.binding"))
		if err := s.bindOwnedProtocolValue(arg.Name, element, field.Type); err != nil {
			return err
		}
	}
	for index := len(fields) - 1; index >= 0; index-- {
		field := fields[index]
		if !bound[field.Index] && semantic.OwnsDynamicProtocolValue(field.Type) {
			element := llvm.BuildExtractValue(s.builder, value, llvm.Unsigned(field.Index), cStringFree("protocol.unbound"))
			if err := s.bindOwnedProtocolValue("_", element, field.Type); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *functionState) emitLetDestructureStmt(stmt *ast.LetDestructureStmt) error {
	if stmt == nil || stmt.Pattern == nil || stmt.Value == nil {
		return nil
	}
	value, valueType, err := s.emitExpr(stmt.Value, nil)
	if err != nil {
		return err
	}
	if semantic.OwnsDynamicProtocolValue(valueType) {
		return s.emitOwnedProtocolRecordBindings(stmt.Pattern, value, valueType)
	}
	if _, ok := semantic.StripAggregateStateType(valueType).(*semantic.StoreRowViewType); ok {
		tempName := s.g.nextSyntheticName("let.destructure.")
		tempAlloca, err := s.createEntryAlloca(tempName, valueType)
		if err != nil {
			return err
		}
		s.defineBinding(tempName, valueBinding{ptr: tempAlloca, typ: valueType, mutable: false})
		llvm.BuildStore(s.builder, value, tempAlloca)
		tempIdent := &ast.Ident{Position: stmt.Position, Name: tempName}
		for _, arg := range stmt.Pattern.Args {
			fieldExpr := &ast.FieldExpr{Position: arg.Position, Object: tempIdent, Field: moveBindFieldName(arg)}
			fieldValue, fieldType, err := s.emitExpr(fieldExpr, nil)
			if err != nil {
				return err
			}
			if err := s.emitMoveBindLocal(arg.Name, fieldType, fieldValue); err != nil {
				return err
			}
		}
		return nil
	}
	fields, err := s.g.structLiteralFields(valueType)
	if err != nil {
		return err
	}
	for _, arg := range stmt.Pattern.Args {
		fieldName := moveBindFieldName(arg)
		field, ok := lookupStructLiteralField(fields, fieldName)
		if !ok {
			return fmt.Errorf("unknown field %q in let destructuring", fieldName)
		}
		fieldValue := llvm.BuildExtractValue(s.builder, value, llvm.Unsigned(field.Index), cStringFree("let.field"))
		if err := s.emitMoveBindLocal(arg.Name, field.Type, fieldValue); err != nil {
			return err
		}
		if _, tuple := semantic.StripAggregateStateType(valueType).(*semantic.TupleType); tuple && semantic.OwnsDynamicProtocolValue(field.Type) && arg.Name != "_" {
			binding, _ := s.lookupBinding(arg.Name)
			if _, err := s.registerDropCleanup(arg.Name, binding.ptr, field.Type); err != nil {
				return err
			}
		}
	}
	return nil
}
func (s *functionState) emitMoveBindStmt(stmt *ast.MoveBindStmt) error {
	if stmt == nil {
		return nil
	}
	if semantic.OwnsDynamicProtocolValue(s.exprType(stmt.Value)) {
		value, valueType, err := s.emitMovedValue(stmt.Value, nil)
		if err != nil {
			return err
		}
		switch pattern := stmt.Pattern.(type) {
		case *ast.MoveBindStructPattern:
			return s.emitOwnedProtocolRecordBindings(pattern, value, valueType)
		case *ast.MoveBindNamePattern:
			return s.bindOwnedProtocolValue(pattern.Name, value, valueType)
		}
	}
	value, valueType, err := s.emitExpr(stmt.Value, nil)
	if err != nil {
		return err
	}
	switch p := stmt.Pattern.(type) {
	case *ast.MoveBindNamePattern:
		if err := s.emitMoveBindLocal(p.Name, valueType, value); err != nil {
			return err
		}
		if enumType, ok := valueType.(*semantic.EnumType); ok && enumType.Packed {
			origin, ok, err := s.resolvePackedNodeStoreBinding(stmt.Value, enumType)
			if err != nil {
				return err
			}
			if ok {
				s.bindPackedEnumStoreOrigin(p.Name, enumType, origin)
			}
		}
		return nil
	case *ast.MoveBindStructPattern:
		fields, err := s.g.structLiteralFields(valueType)
		if err != nil {
			return err
		}
		if p.Brace {
			for _, arg := range p.Args {
				fieldName := moveBindFieldName(arg)
				field, ok := lookupStructLiteralField(fields, fieldName)
				if !ok {
					return fmt.Errorf("unknown field %q in move-as destructuring", fieldName)
				}
				fieldValue := llvm.BuildExtractValue(s.builder, value, llvm.Unsigned(field.Index), cStringFree("move.as.field"))
				if err := s.emitMoveBindLocal(arg.Name, field.Type, fieldValue); err != nil {
					return err
				}
			}
			return nil
		}
		limit := len(p.Args)
		if len(fields) < limit {
			limit = len(fields)
		}
		for i := 0; i < limit; i++ {
			fieldValue := llvm.BuildExtractValue(s.builder, value, llvm.Unsigned(i), cStringFree("move.as.field"))
			if err := s.emitMoveBindLocal(p.Args[i].Name, fields[i].Type, fieldValue); err != nil {
				return err
			}
		}
		return nil
	case *ast.MoveBindVariantPattern:
		enumType, ok := resolveMatchableEnumType(valueType)
		if !ok {
			return fmt.Errorf("move-as variant pattern requires an enum value, got %s", valueType.String())
		}
		storeBinding, err := s.resolvePackedMatchStoreBinding(enumType, stmt.Value, stmt.Store)
		if err != nil {
			return err
		}
		successBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("move.as.variant.ok"))
		failBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("move.as.variant.fail"))
		contBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("move.as.variant.cont"))
		matchPattern := &ast.MatchVariantPattern{Position: p.Position, EnumName: p.EnumName, Variant: p.Variant, Args: append([]ast.MatchPatternArg(nil), p.Args...)}
		if _, _, err := s.emitMatchPatternTest(matchPattern, value, nil, enumType, storeBinding, stmt.Value, nil, successBB, failBB); err != nil {
			return err
		}
		llvm.PositionBuilderAtEnd(s.builder, successBB)
		if !s.currentBlockTerminated() {
			llvm.BuildBr(s.builder, contBB)
		}
		llvm.PositionBuilderAtEnd(s.builder, failBB)
		if err := s.emitTrapUnreachable("move.as.variant.fail"); err != nil {
			return err
		}
		llvm.PositionBuilderAtEnd(s.builder, contBB)
		return nil
	default:
		return fmt.Errorf("unsupported move-as pattern %T", stmt.Pattern)
	}
}
func (s *functionState) emitDeferStmt(stmt *ast.DeferStmt) error {
	if stmt == nil {
		return nil
	}
	binding := scopedCleanupBinding{
		kind:      scopedCleanupDeferBody,
		deferBody: &deferredBodyBinding{stmt: stmt},
	}
	if stmt.Mode == ast.DeferModeFunction {
		captured, err := s.captureDeferFunctionScope(stmt)
		if err != nil {
			return err
		}
		binding.deferBody.captureScope = captured
		s.registerFunctionCleanup(binding)
		return nil
	}
	s.registerScopedCleanup(binding)
	return nil
}
func (s *functionState) emitScopeStmt(stmt *ast.ScopeStmt) error {
	if stmt == nil {
		return nil
	}
	guardType := s.exprType(stmt.Guard)
	if guardType == nil {
		return fmt.Errorf("missing semantic type for scope guard")
	}
	guardValue, _, err := s.emitExpr(stmt.Guard, guardType)
	if err != nil {
		return err
	}
	tempName := s.g.nextSyntheticName("scope.guard.")
	guardAlloca, err := s.createEntryAlloca(tempName, guardType)
	if err != nil {
		return err
	}
	llvm.BuildStore(s.builder, guardValue, guardAlloca)
	s.pushScope()
	scope := s.scope
	defer s.popScope()
	s.registerScopedCleanup(scopedCleanupBinding{kind: scopedCleanupValue, name: tempName, ptr: guardAlloca, typ: guardType})
	if err := s.emitBlock(stmt.Body, false); err != nil {
		s.discardScopeCleanups(scope)
		return err
	}
	if s.currentBlockTerminated() {
		s.discardScopeCleanups(scope)
		return nil
	}
	return s.emitScopeCleanups(scope)
}
func (s *functionState) emitBuiltinCheckpointDArray(target ast.Expr, targetType semantic.Type, name string) (checkpointBinding, error) {
	darrayType, receiverRefType, ok := builtinDArrayPushReceiverType(targetType)
	if !ok || darrayType == nil {
		return checkpointBinding{}, fmt.Errorf("checkpoint %q requires region or darray target", name)
	}
	darrayPtr, _, err := s.emitBuiltinDArrayReceiverPtr(target, receiverRefType)
	if err != nil {
		return checkpointBinding{}, err
	}
	countPtr, usizeType, err := s.emitBuiltinDArrayCountPtr(darrayPtr, darrayType)
	if err != nil {
		return checkpointBinding{}, err
	}
	usizeLLVMType, err := s.g.lowerType(usizeType)
	if err != nil {
		return checkpointBinding{}, err
	}
	countValue := llvm.BuildLoad2(s.builder, usizeLLVMType, countPtr, cStringFree(name+".checkpoint.count"))
	markAlloca, err := s.createEntryAlloca(name+".checkpoint.mark", usizeType)
	if err != nil {
		return checkpointBinding{}, err
	}
	llvm.BuildStore(s.builder, countValue, markAlloca)
	return checkpointBinding{kind: checkpointBindingDArray, name: name, targetPtr: darrayPtr, targetType: darrayType, markPtr: markAlloca, markType: usizeType}, nil
}
func (s *functionState) emitRestoreCheckpointBinding(binding checkpointBinding) error {
	switch binding.kind {
	case checkpointBindingRegion:
		markValue, err := s.loadValue(binding.markPtr, binding.markType, binding.name)
		if err != nil {
			return err
		}
		return s.emitArenaRewind(binding.targetPtr, binding.targetType, markValue, binding.markType)
	case checkpointBindingDArray:
		darrayType, ok := binding.targetType.(*semantic.DArrayType)
		if !ok || darrayType == nil {
			return fmt.Errorf("checkpoint %q is not bound to a darray", binding.name)
		}
		countPtr, _, err := s.emitBuiltinDArrayCountPtr(binding.targetPtr, darrayType)
		if err != nil {
			return err
		}
		markValue, err := s.loadValue(binding.markPtr, binding.markType, binding.name)
		if err != nil {
			return err
		}
		llvm.BuildStore(s.builder, markValue, countPtr)
		return nil
	default:
		return fmt.Errorf("unsupported checkpoint kind %d", binding.kind)
	}
}
func (s *functionState) emitCheckpointBindingFromTarget(name string, target ast.Expr, targetType semantic.Type) (checkpointBinding, error) {
	var binding checkpointBinding
	if ident, ok := target.(*ast.Ident); ok {
		if regionBinding, ok := s.lookupBinding(ident.Name); ok && semantic.IsArenaValueOrRefType(regionBinding.typ) {
			markType := s.g.namedType("ArenaMark")
			if markType == nil {
				return checkpointBinding{}, fmt.Errorf("missing builtin ArenaMark type for region checkpoints")
			}
			markAlloca, err := s.createEntryAlloca(name+".checkpoint.mark", markType)
			if err != nil {
				return checkpointBinding{}, err
			}
			markValue, err := s.emitArenaSnapshot(regionBinding.ptr, regionBinding.typ)
			if err != nil {
				return checkpointBinding{}, err
			}
			llvm.BuildStore(s.builder, markValue, markAlloca)
			binding = checkpointBinding{kind: checkpointBindingRegion, name: name, targetPtr: regionBinding.ptr, targetType: regionBinding.typ, markPtr: markAlloca, markType: markType}
		}
	}
	if binding.markPtr == nil {
		var err error
		binding, err = s.emitBuiltinCheckpointDArray(target, targetType, name)
		if err != nil {
			return checkpointBinding{}, err
		}
	}
	return binding, nil
}
func (s *functionState) emitCheckpointStmt(stmt *ast.CheckpointStmt) error {
	if stmt == nil {
		return nil
	}
	if s.checkpoints == nil {
		s.checkpoints = map[string]checkpointBinding{}
	}
	name := stmt.Name
	targetType := s.exprType(stmt.Target)
	binding, err := s.emitCheckpointBindingFromTarget(name, stmt.Target, targetType)
	if err != nil {
		return err
	}
	saved, hadSaved := s.checkpoints[name]
	s.checkpoints[name] = binding
	defer func() {
		if hadSaved {
			s.checkpoints[name] = saved
		} else {
			delete(s.checkpoints, name)
		}
	}()
	if len(stmt.Body) == 0 {
		return nil
	}
	if err := s.emitBlock(stmt.Body, true); err != nil {
		return err
	}
	if s.currentBlockTerminated() {
		return nil
	}
	return s.emitRestoreCheckpointBinding(binding)
}
func (s *functionState) emitGroupedCheckpointStmt(stmt *ast.GroupedCheckpointStmt) error {
	if stmt == nil {
		return nil
	}
	bindings := make([]checkpointBinding, 0, len(stmt.Targets))
	for i, target := range stmt.Targets {
		name := fmt.Sprintf("__grouped_checkpoint_%d_%d_%d", stmt.Position.Line, stmt.Position.Col, i)
		binding, err := s.emitCheckpointBindingFromTarget(name, target, s.exprType(target))
		if err != nil {
			return err
		}
		bindings = append(bindings, binding)
	}
	if err := s.emitBlock(stmt.Body, true); err != nil {
		return err
	}
	if s.currentBlockTerminated() {
		return nil
	}
	for i := len(bindings) - 1; i >= 0; i-- {
		if err := s.emitRestoreCheckpointBinding(bindings[i]); err != nil {
			return err
		}
	}
	return nil
}
func (s *functionState) emitRestoreCheckpointStmt(stmt *ast.RestoreCheckpointStmt) error {
	if stmt == nil {
		return nil
	}
	binding, ok := s.checkpoints[stmt.Name]
	if !ok {
		return fmt.Errorf("unknown checkpoint %q during LLVM lowering", stmt.Name)
	}
	return s.emitRestoreCheckpointBinding(binding)
}
func (s *functionState) emitMoveBindLocal(name string, typ semantic.Type, value llvm.ValueRef) error {
	if name == "_" {
		return nil
	}
	alloca, err := s.createEntryAlloca(name, typ)
	if err != nil {
		return err
	}
	s.defineBinding(name, valueBinding{ptr: alloca, typ: typ})
	llvm.BuildStore(s.builder, value, alloca)
	s.bindPackedStoreValue(typ, value)
	return nil
}
