//go:build cgo

package backend

import (
	"fmt"
	"unsafe"

	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
)

// Legacy external spellings remain ABI names, not specialization authority.
// Distinct structural arguments may share one spelling only when the current
// lowered signature, calling convention and ABI parameter attributes agree.
func (g *llvmGenerator) checkGenericExternABI(name string, fn *semantic.FuncType) error {
	cname := llvm.CString(g.llvmSymbolName(name))
	defer llvm.Free(unsafe.Pointer(cname))
	existing := llvm.GetNamedFunction(g.module, cname)
	if existing == nil {
		return nil
	}
	if err := g.ensureDeclaredFunctionType(name, existing, fn); err != nil {
		return err
	}
	cc, _ := g.llvmCallConvForFunc(fn)
	if llvm.GetFunctionCallConv(existing) != cc {
		return fmt.Errorf("generic extern ABI calling convention conflict for %s", name)
	}
	typ, err := g.lowerFunctionTypeForSymbol(name, fn)
	if err != nil {
		return err
	}
	probeName := llvm.CString(".elisa.generic.abi.probe")
	defer llvm.Free(unsafe.Pointer(probeName))
	probe := llvm.AddFunction(g.module, probeName, typ)
	defer llvm.DeleteFunction(probe)
	g.applyAggregateAbiAttrs(probe, fn)
	for index := llvm.AttributeIndex(0); index <= llvm.AttributeIndex(llvm.CountParams(probe)); index++ {
		count := llvm.GetAttributeCountAtIndex(existing, index)
		if count != llvm.GetAttributeCountAtIndex(probe, index) {
			return fmt.Errorf("generic extern ABI attribute conflict for %s", name)
		}
		if count == 0 {
			continue
		}
		left := make([]llvm.AttributeRef, int(count))
		right := make([]llvm.AttributeRef, int(count))
		llvm.GetAttributesAtIndex(existing, index, &left[0])
		llvm.GetAttributesAtIndex(probe, index, &right[0])
		have := make(map[llvm.AttributeRef]bool, len(left))
		for _, attr := range left {
			have[attr] = true
		}
		for _, attr := range right {
			if !have[attr] {
				return fmt.Errorf("generic extern ABI attribute conflict for %s", name)
			}
		}
	}
	return nil
}
