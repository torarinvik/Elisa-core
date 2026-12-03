//go:build cgo

package backend

import (
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
	"fmt"
)

func (s *functionState) buildDynArrayViewValue(arrayValue llvm.ValueRef, arrayType *semantic.DArrayType, viewType *semantic.ViewType, name string) (llvm.ValueRef, error) {
	if s == nil || arrayType == nil || viewType == nil {
		return nil, fmt.Errorf("missing dynamic array view conversion metadata")
	}
	viewLLVMType, err := s.g.lowerType(viewType)
	if err != nil {
		return nil, err
	}
	dataValue := llvm.BuildExtractValue(s.builder, arrayValue, 0, cStringFree(name+".data"))
	lenValue := llvm.BuildExtractValue(s.builder, arrayValue, 1, cStringFree(name+".len"))
	viewValue := llvm.GetUndef(viewLLVMType)
	viewValue = llvm.BuildInsertValue(s.builder, viewValue, dataValue, 0, cStringFree(name+".view.data"))
	viewValue = llvm.BuildInsertValue(s.builder, viewValue, lenValue, 1, cStringFree(name+".view.len"))
	return viewValue, nil
}
