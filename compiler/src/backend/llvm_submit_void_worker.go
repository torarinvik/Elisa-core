//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
	"fmt"
)

// A worker that returns nothing: the runtime keeps each task's result, so
// `pool_submit1(pool, worker, arg)` with such a worker is lowered as
//
//	pool_submit1_void[A](pool, worker, arg)
//
// whose task keeps a zero u8. A store-capturing worker gets the same zero from its
// capture thunk (llvm_submit_store_capture.go).
func (s *functionState) emitVoidWorkerSubmitCall(expr *ast.CallExpr) (llvm.ValueRef, semantic.Type, bool, error) {
	if expr == nil || callIdentName(expr) != "pool_submit1" || len(expr.Args) != 3 {
		return nil, nil, false, nil
	}
	workerType, ok := s.exprType(expr.Args[1]).(*semantic.FuncType)
	if !ok || workerType == nil || !workerReturnsNothing(workerType) || len(semantic.SubmitStoreCaptureNames(workerType)) != 0 {
		return nil, nil, false, nil
	}
	if len(workerType.Params) != 1 {
		return nil, nil, true, fmt.Errorf("submit of %q expects a one-argument worker, got %d parameters", workerType.Name, len(workerType.Params))
	}
	submit, submitType, err := s.ensureRuntimeFunction("pool_submit1_void", map[string]semantic.Type{"A": workerType.Params[0]})
	if err != nil {
		return nil, nil, true, err
	}
	submitLLVMType, err := s.g.lowerFunctionType(submitType)
	if err != nil {
		return nil, nil, true, err
	}
	arguments := make([]llvm.ValueRef, len(expr.Args))
	for index, argument := range expr.Args {
		value, _, err := s.emitExpr(argument, submitType.Params[index])
		if err != nil {
			return nil, nil, true, err
		}
		arguments[index] = value
	}
	task := s.buildCall(submitLLVMType, submit, arguments, "submit.void")
	return s.taskHandleAs(task, submitType.Return, s.exprType(expr))
}

func workerReturnsNothing(worker *semantic.FuncType) bool {
	return worker.Return == nil || isVoidType(worker.Return)
}

// taskHandleAs gives a submitted task the Task type semantic analysis assigned to the
// submit call. A Task handle has the same layout whatever its result type, so the value
// is reinterpreted through memory when the two lower to different LLVM types.
func (s *functionState) taskHandleAs(task llvm.ValueRef, actual semantic.Type, wanted semantic.Type) (llvm.ValueRef, semantic.Type, bool, error) {
	if wanted == nil {
		return task, actual, true, nil
	}
	wantedLLVM, err := s.g.lowerType(wanted)
	if err != nil {
		return nil, nil, true, err
	}
	if llvm.TypeOf(task) == wantedLLVM {
		return task, wanted, true, nil
	}
	slot, err := s.createEntryAllocaRaw("submit.task.handle", actual)
	if err != nil {
		return nil, nil, true, err
	}
	llvm.BuildStore(s.builder, task, slot)
	return llvm.BuildLoad2(s.builder, wantedLLVM, slot, cStringFree("submit.task")), wanted, true, nil
}
