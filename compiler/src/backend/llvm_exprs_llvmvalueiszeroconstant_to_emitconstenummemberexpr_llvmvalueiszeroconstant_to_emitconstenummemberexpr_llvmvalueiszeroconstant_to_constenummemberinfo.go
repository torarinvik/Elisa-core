//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
	"fmt"
	"unsafe"
)

const largeZeroStoreMemsetThresholdBytes = 128

func (s *functionState) storeValue(ptr llvm.ValueRef, value llvm.ValueRef, typ semantic.Type, name string) error {
	if ptr == nil || value == nil {
		return fmt.Errorf("cannot store nil LLVM value")
	}
	if typ != nil && llvm.ValueIsZeroConstant(value) {
		sizeBytes, err := s.g.abiSizeOfType(typ)
		if err != nil {
			return err
		}
		if sizeBytes >= largeZeroStoreMemsetThresholdBytes {
			return s.emitZeroMemset(ptr, sizeBytes, name)
		}
	}
	// Large aggregate copy: when `value` is a load of the aggregate from a source
	// pointer, lower the copy as a memcpy (and drop the now-dead element-wise
	// load) instead of materializing and storing a giant first-class aggregate
	// value. Without this, copying multi-KB structs (e.g. the shader IR's
	// inst/block/program types, which embed large fixed arrays) makes llc -O0
	// emit thousands of element-wise loads/stores and dominates build time. Elisa
	// aggregates are POD, so memcpy is semantically equivalent to load+store.
	if typ != nil && llvm.IsALoadInst(value) != nil {
		if sizeBytes, err := s.g.abiSizeOfType(typ); err == nil && sizeBytes >= largeAggregateCopyMemcpyThresholdBytes {
			if srcPtr := llvm.GetOperand(value, 0); srcPtr != nil {
				if memcpyErr := s.emitMemcpy(ptr, srcPtr, sizeBytes, name); memcpyErr == nil {
					// Drop the dead element-wise load if nothing else uses it.
					if llvm.GetFirstUse(value) == nil {
						llvm.EraseInstruction(value)
					}
					return nil
				}
			}
		}
	}
	valueType := llvm.TypeOf(value)
	if llvm.GetTypeKind(valueType) == llvm.VoidTypeKind {
		return fmt.Errorf("storeValue %q: cannot store an LLVM void value as semantic type %s", name, typ)
	}
	ptrType := llvm.TypeOf(ptr)
	if llvm.GetTypeKind(ptrType) != llvm.PointerTypeKind {
		ptrText := llvm.DisposeLLVMMessage(llvm.PrintTypeToString(ptrType), "<unknown>")
		return fmt.Errorf("storeValue %q: destination has non-pointer LLVM type %s (semantic type %s)", name, ptrText, typ)
	}
	store := llvm.BuildStore(s.builder, value, ptr)
	s.tagDarrayElementAccess(store, ptr)
	return nil
}

// largeAggregateCopyMemcpyThresholdBytes is the size at/above which an aggregate
// copy-from-pointer is lowered via memcpy rather than a first-class load+store.
const largeAggregateCopyMemcpyThresholdBytes = 256

func (s *functionState) emitMemcpy(dst llvm.ValueRef, src llvm.ValueRef, sizeBytes uint64, name string) error {
	if sizeBytes == 0 {
		return nil
	}
	voidType := s.g.namedType("void")
	voidRefType := &semantic.RefType{Elem: voidType, State: semantic.RefStateNonNull, Storage: semantic.RefStorageAny, ExplicitStorage: true}
	usizeType := s.g.namedType("usize")
	if voidType == nil || usizeType == nil {
		return fmt.Errorf("missing builtin types for memcpy lowering")
	}
	memcpyType := &semantic.FuncType{Name: "memcpy", Params: []semantic.Type{voidRefType, voidRefType, usizeType}, Return: voidRefType}
	memcpyCallee, err := s.g.ensureFunctionDeclared("memcpy", memcpyType)
	if err != nil {
		return err
	}
	memcpyLLVMType, err := s.g.lowerFunctionType(memcpyType)
	if err != nil {
		return err
	}
	usizeLLVMType, err := s.g.lowerBuiltin("usize")
	if err != nil {
		return err
	}
	sizeValue := llvm.ConstInt(usizeLLVMType, llvm.UnsignedLongLong(sizeBytes), 0)
	callName := "store.copy.memcpy"
	if name != "" {
		callName = name + ".memcpy"
	}
	_ = s.buildCall(memcpyLLVMType, memcpyCallee, []llvm.ValueRef{dst, src, sizeValue}, callName)
	return nil
}

func (s *functionState) emitZeroMemset(ptr llvm.ValueRef, sizeBytes uint64, name string) error {
	if sizeBytes == 0 {
		return nil
	}
	voidType := s.g.namedType("void")
	voidRefType := &semantic.RefType{Elem: voidType, State: semantic.RefStateNonNull, Storage: semantic.RefStorageAny, ExplicitStorage: true}
	memsetValueType := s.g.namedType("i32")
	usizeType := s.g.namedType("usize")
	if voidType == nil || memsetValueType == nil || usizeType == nil {
		return fmt.Errorf("missing builtin types for memset lowering")
	}
	memsetType := &semantic.FuncType{Name: "memset", Params: []semantic.Type{voidRefType, memsetValueType, usizeType}, Return: voidRefType}
	memsetCallee, err := s.g.ensureFunctionDeclared("memset", memsetType)
	if err != nil {
		return err
	}
	memsetLLVMType, err := s.g.lowerFunctionType(memsetType)
	if err != nil {
		return err
	}
	usizeLLVMType, err := s.g.lowerBuiltin("usize")
	if err != nil {
		return err
	}
	intLLVMType, err := s.g.lowerBuiltin("i32")
	if err != nil {
		return err
	}
	fillValue := llvm.ConstInt(intLLVMType, 0, 0)
	sizeValue := llvm.ConstInt(usizeLLVMType, llvm.UnsignedLongLong(sizeBytes), 0)
	callName := "store.zero.memset"
	if name != "" {
		callName = name + ".memset"
	}
	_ = s.buildCall(memsetLLVMType, memsetCallee, []llvm.ValueRef{ptr, fillValue, sizeValue}, callName)
	return nil
}

func (s *functionState) addCallSiteEnumAttribute(call llvm.ValueRef, index llvm.UnsignedInt, name string) {
	nameC := cString(name)
	defer llvm.Free(unsafe.Pointer(nameC))
	kind := llvm.GetEnumAttributeKindForName(nameC, llvm.Size(len(name)))
	if kind == 0 {
		return
	}
	attr := llvm.CreateEnumAttribute(s.g.context, kind, 0)
	llvm.AddCallSiteAttribute(call, index, attr)
}
func (s *functionState) attachAliasScopeMetadataWithNames(inst llvm.ValueRef, domainName string, aliasScopeName string, noAliasScopeNames []string) {
	if s == nil || s.g == nil || inst == nil || domainName == "" || aliasScopeName == "" {
		return
	}
	domainNameC := cString(domainName)
	defer llvm.Free(unsafe.Pointer(domainNameC))
	aliasScopeNameC := cString(aliasScopeName)
	defer llvm.Free(unsafe.Pointer(aliasScopeNameC))
	var noAliasScope1C *llvm.Char
	var noAliasScope2C *llvm.Char
	hasNoAliasScope1 := llvm.Int(0)
	hasNoAliasScope2 := llvm.Int(0)
	if len(noAliasScopeNames) != 0 && noAliasScopeNames[0] != "" {
		noAliasScope1C = cString(noAliasScopeNames[0])
		defer llvm.Free(unsafe.Pointer(noAliasScope1C))
		hasNoAliasScope1 = 1
	}
	if len(noAliasScopeNames) > 1 && noAliasScopeNames[1] != "" {
		noAliasScope2C = cString(noAliasScopeNames[1])
		defer llvm.Free(unsafe.Pointer(noAliasScope2C))
		hasNoAliasScope2 = 1
	}
	llvm.AttachAliasScopeMetadata(inst, s.g.context, domainNameC, aliasScopeNameC, noAliasScope1C, hasNoAliasScope1, noAliasScope2C, hasNoAliasScope2)
}
func callIdentName(expr *ast.CallExpr) string {
	if expr == nil {
		return ""
	}
	ident, ok := expr.Func.(*ast.Ident)
	if !ok {
		return ""
	}
	return ident.Name
}
func callSpecializedIdent(expr ast.Expr) (*ast.Ident, *ast.SpecializeExpr, bool) {
	if expr == nil {
		return nil, nil, false
	}
	specialize, ok := expr.(*ast.SpecializeExpr)
	if !ok || specialize == nil {
		return nil, nil, false
	}
	ident, ok := specialize.Operand.(*ast.Ident)
	if !ok || ident == nil {
		return nil, nil, false
	}
	return ident, specialize, true
}
func callSpecializedIdentName(expr *ast.CallExpr) string {
	if expr == nil {
		return ""
	}
	if ident, _, ok := callSpecializedIdent(expr.Func); ok {
		return ident.Name
	}
	return ""
}
func denseKeySourceEnumType(t semantic.Type) (*semantic.EnumType, bool) {
	if t == nil {
		return nil, false
	}
	t = semantic.StripAggregateStateType(t)
	if enumType, ok := t.(*semantic.EnumType); ok && enumType != nil && enumType.Packed {
		return enumType, true
	}
	if viewType, ok := t.(*semantic.PackedVariantViewType); ok && viewType != nil && viewType.Enum != nil {
		return viewType.Enum, true
	}
	return nil, false
}
