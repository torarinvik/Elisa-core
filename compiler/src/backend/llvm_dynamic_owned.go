//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
	"fmt"
)

// Only owned packages carry this adapter. The consuming frame need not
// know the layout or the by-value calling convention of the receiver.
func (g *llvmGenerator) dynamicDestructor(actual semantic.Type, signature *semantic.FuncType) (llvm.ValueRef, error) {
	hook := semantic.DropHookSymbol(actual)
	if (hook == "") != (signature == nil) {
		return nil, fmt.Errorf("missing destructor for %s", actual)
	}
	name := cStringFree("dyn.destroy." + hook)
	if fn := llvm.GetNamedFunction(g.module, name); fn != nil {
		return fn, nil
	}
	fn := llvm.AddFunction(g.module, name, g.hiddenSignature(1))
	llvm.SetLinkage(fn, llvm.PrivateLinkage)
	b := llvm.CreateBuilderInContext(g.context)
	defer llvm.DisposeBuilder(b)
	llvm.PositionBuilderAtEnd(b, llvm.AppendBasicBlockInContext(g.context, fn, cStringFree("entry")))
	// All plain records share one empty adapter. Keep a non-null slot so
	// consumers use the same branch-free ABI for either kind of receiver.
	if signature == nil {
		llvm.BuildRetVoid(b)
		return fn, nil
	}
	target, err := g.ensureFunctionDeclared(hook, signature)
	if err != nil {
		return nil, err
	}
	s := functionState{g: g, builder: b, fnValue: fn}
	value, err := s.loadValue(llvm.GetParam(fn, 0), actual, "dyn.payload")
	if err != nil {
		return nil, err
	}
	if _, _, err := s.emitResolvedCall(target, signature, true, []llvm.ValueRef{value}, nil); err != nil {
		return nil, err
	}
	llvm.BuildRetVoid(b)
	return fn, nil
}

func (s *functionState) emitDynamicDrop(binding scopedCleanupBinding) error {
	value, err := s.loadValue(binding.ptr, binding.typ, binding.name)
	if err != nil {
		return err
	}
	if err := s.clearDropLiveFlag(binding); err != nil {
		return err
	}
	receiver := llvm.BuildExtractValue(s.builder, value, 0, cStringFree("dyn.receiver"))
	destroy := llvm.BuildExtractValue(s.builder, value, 2, cStringFree("dyn.destroy"))
	var empty llvm.Char
	llvm.BuildCall2(s.builder, s.g.hiddenSignature(1), destroy, llvmValueSlicePtr([]llvm.ValueRef{receiver}), 1, &empty)
	return nil
}

// Tuple ownership uses a zero destructor pointer to represent a moved field.
func (s *functionState) protocolTupleMovePlace(base ast.Expr, index int64, fieldName string) (scopedCleanupBinding, bool, error) {
	binding, found, err := s.scopedMovePlace(base)
	if err != nil || !found || binding.kind != scopedCleanupDrop {
		return scopedCleanupBinding{}, false, err
	}
	tuple, ok := semantic.StripAggregateStateType(binding.typ).(*semantic.TupleType)
	if !ok {
		return scopedCleanupBinding{}, false, nil
	}
	if fieldName != "" {
		_, position, _, _, err := s.g.fieldInfo(binding.typ, fieldName)
		if err != nil {
			return scopedCleanupBinding{}, false, err
		}
		index = int64(position)
	}
	if index < 0 || index >= int64(len(tuple.Fields)) || !semantic.OwnsDynamicProtocolValue(tuple.Fields[index].Type) {
		return scopedCleanupBinding{}, false, nil
	}
	layout, err := s.g.lowerType(binding.typ)
	if err != nil {
		return scopedCleanupBinding{}, false, err
	}
	address := llvm.BuildStructGEP2(s.builder, layout, binding.ptr, llvm.Unsigned(index), cStringFree("protocol.tuple.field"))
	return scopedCleanupBinding{kind: scopedCleanupDrop, name: "protocol.tuple.field", ptr: address, typ: tuple.Fields[index].Type}, true, nil
}

func (s *functionState) emitProtocolTupleDrop(address llvm.ValueRef, typ semantic.Type) error {
	if tuple, ok := semantic.StripAggregateStateType(typ).(*semantic.TupleType); ok {
		layout, err := s.g.lowerType(typ)
		if err != nil {
			return err
		}
		for index := len(tuple.Fields) - 1; index >= 0; index-- {
			field := tuple.Fields[index]
			if semantic.OwnsDynamicProtocolValue(field.Type) {
				fieldAddress := llvm.BuildStructGEP2(s.builder, layout, address, llvm.Unsigned(index), cStringFree("protocol.tuple.field"))
				if err := s.emitProtocolTupleDrop(fieldAddress, field.Type); err != nil {
					return err
				}
			}
		}
		return nil
	}
	value, err := s.loadValue(address, typ, "protocol.tuple.owner")
	if err != nil {
		return err
	}
	destroy := llvm.BuildExtractValue(s.builder, value, 2, cStringFree("protocol.tuple.destroy"))
	live := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntNE), destroy, llvm.ConstNull(llvm.TypeOf(destroy)), cStringFree("protocol.tuple.live"))
	run := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("protocol.tuple.drop"))
	next := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("protocol.tuple.after"))
	llvm.BuildCondBr(s.builder, live, run, next)
	llvm.PositionBuilderAtEnd(s.builder, run)
	if err := s.emitDynamicDrop(scopedCleanupBinding{ptr: address, typ: typ, name: "protocol.tuple.owner"}); err != nil {
		return err
	}
	llvm.BuildBr(s.builder, next)
	llvm.PositionBuilderAtEnd(s.builder, next)
	return nil
}

// The cursor names the current element, which is owned by the iteration
// binder. An early exit drops only the tail still owned by the drain.
type protocolDrainCleanup struct {
	name       string
	source     llvm.ValueRef
	sourceType semantic.Type
	index      llvm.ValueRef
	count      llvm.ValueRef
	reversed   bool
}

func (s *functionState) emitProtocolDrainTail(drain *protocolDrainCleanup) error {
	if s.currentBlockTerminated() {
		return nil
	}
	word := llvm.TypeOf(drain.count)
	one := llvm.ConstInt(word, 1, 0)
	index := llvm.BuildLoad2(s.builder, word, drain.index, cStringFree("drain.index"))
	start := llvm.BuildAdd(s.builder, index, one, cStringFree("drain.start"))
	from := llvm.GetInsertBlock(s.builder)
	head := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("drain.tail"))
	body := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("drain.drop"))
	done := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("drain.done"))
	llvm.BuildBr(s.builder, head)
	llvm.PositionBuilderAtEnd(s.builder, head)
	cursor := llvm.BuildPhi(s.builder, word, cStringFree("drain.cursor"))
	llvm.AddIncoming(cursor, &start, &from, 1)
	pending := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntULT), cursor, drain.count, cStringFree("drain.pending"))
	llvm.BuildCondBr(s.builder, pending, body, done)
	llvm.PositionBuilderAtEnd(s.builder, body)
	position := cursor
	if drain.reversed {
		last := llvm.BuildSub(s.builder, drain.count, one, cStringFree("drain.last"))
		position = llvm.BuildSub(s.builder, last, cursor, cStringFree("drain.reverse"))
	}
	address, item, err := s.emitIterLoopElementAddress(drain.source, drain.sourceType, position, drain.name)
	if err != nil {
		return err
	}
	if err := s.emitDynamicDrop(scopedCleanupBinding{ptr: address, typ: item, name: drain.name}); err != nil {
		return err
	}
	next := llvm.BuildAdd(s.builder, cursor, one, cStringFree("drain.next"))
	latch := llvm.GetInsertBlock(s.builder)
	llvm.BuildBr(s.builder, head)
	llvm.AddIncoming(cursor, &next, &latch, 1)
	llvm.PositionBuilderAtEnd(s.builder, done)
	return nil
}
