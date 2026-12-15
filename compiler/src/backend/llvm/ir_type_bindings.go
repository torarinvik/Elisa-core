//go:build cgo

package llvm

/*
#include <stdlib.h>
#include <string.h>
#include <llvm-c/Core.h>

static int elisacoreConstIntGetZExtValue(LLVMValueRef Value, unsigned long long* Out) {
	if (LLVMIsAConstantInt(Value) == NULL) {
		return 0;
	}
	*Out = LLVMConstIntGetZExtValue(Value);
	return 1;
}

// elisacoreConstIndexInBounds reports whether both the index and the count are
// compile-time constant integers and index < count. When true the index bounds
// guard is statically satisfied (the comparison would fold to `i1 true`), so emitting
// a runtime branch is pure overhead and — by splitting the basic block — defeats
// per-block read CSE at the indexed site. Returns 0 if either operand is non-constant.
static int elisacoreConstIndexInBounds(LLVMValueRef index, LLVMValueRef count) {
	if (index == NULL || count == NULL) {
		return 0;
	}
	if (LLVMIsAConstantInt(index) == NULL || LLVMIsAConstantInt(count) == NULL) {
		return 0;
	}
	return LLVMConstIntGetZExtValue(index) < LLVMConstIntGetZExtValue(count) ? 1 : 0;
}

static void elisacoreAddAlwaysInlineAttr(LLVMContextRef Ctx, LLVMValueRef Fn, const char* Name, size_t NameLen) {
	unsigned Kind = LLVMGetEnumAttributeKindForName(Name, NameLen);
	if (Kind == 0) {
		return;
	}
	LLVMAttributeRef Attr = LLVMCreateEnumAttribute(Ctx, Kind, 0);
	LLVMAddAttributeAtIndex(Fn, LLVMAttributeFunctionIndex, Attr);
}

static void elisacoreAddFunctionStringAttr(LLVMContextRef Ctx, LLVMValueRef Fn, const char* Name, size_t NameLen, const char* Value, size_t ValueLen) {
	LLVMAttributeRef Attr = LLVMCreateStringAttribute(Ctx, Name, NameLen, Value, ValueLen);
	LLVMAddAttributeAtIndex(Fn, LLVMAttributeFunctionIndex, Attr);
}

static LLVMValueRef elisacoreGetInlineAsmLocal(LLVMTypeRef Ty, const char* AsmString, size_t AsmStringSize, const char* Constraints, size_t ConstraintsSize, LLVMBool HasSideEffects, LLVMBool IsAlignStack) {
	return LLVMGetInlineAsm(Ty, (char*)AsmString, AsmStringSize, (char*)Constraints, ConstraintsSize, HasSideEffects, IsAlignStack, LLVMInlineAsmDialectATT, 0);
}

static int elisacorePackedAddress(LLVMValueRef p, LLVMValueRef *path, unsigned depth) {
 if (!p) return 0;
 for (unsigned i = 0; i < depth; ++i) if (path[i] == p) return 0;
 if (depth == 64) return 1; // conservative for unusually deep address expressions
 path[depth++] = p;
 int instruction = LLVMIsAInstruction(p) != 0;
 int expression = LLVMIsAConstantExpr(p) != 0;
 if (!instruction && !expression) return 0;
 LLVMOpcode op = instruction ? LLVMGetInstructionOpcode(p) : LLVMGetConstOpcode(p);
 if (op == LLVMGetElementPtr) {
  LLVMTypeRef type = LLVMGetGEPSourceElementType(p);
  unsigned count = LLVMGetNumOperands(p);
  for (unsigned i = 2; i < count; ++i) {
   LLVMTypeKind kind = LLVMGetTypeKind(type);
   if (kind == LLVMStructTypeKind) {
    if (LLVMIsPackedStruct(type)) return 1;
    LLVMValueRef index = LLVMGetOperand(p, i);
    if (!LLVMIsAConstantInt(index)) return 1;
    unsigned field = (unsigned)LLVMConstIntGetZExtValue(index);
    if (field >= LLVMCountStructElementTypes(type)) return 1;
    type = LLVMStructGetTypeAtIndex(type, field);
   } else if (kind == LLVMArrayTypeKind || kind == LLVMVectorTypeKind || kind == LLVMScalableVectorTypeKind) {
    type = LLVMGetElementType(type);
   } else { break; }
  }
  if (LLVMGetTypeKind(type) == LLVMStructTypeKind && LLVMIsPackedStruct(type)) return 1;
  return elisacorePackedAddress(LLVMGetOperand(p, 0), path, depth);
 }
 if (op == LLVMBitCast || op == LLVMAddrSpaceCast)
  return elisacorePackedAddress(LLVMGetOperand(p, 0), path, depth);
 if (op == LLVMSelect)
  return elisacorePackedAddress(LLVMGetOperand(p, 1), path, depth) || elisacorePackedAddress(LLVMGetOperand(p, 2), path, depth);
 if (op == LLVMPHI) {
  for (unsigned i = 0; i < LLVMCountIncoming(p); ++i)
   if (elisacorePackedAddress(LLVMGetIncomingValue(p, i), path, depth)) return 1;
 }
 return 0;
}

static void elisacoreAlignPackedRecordAccesses(LLVMModuleRef module) {
 LLVMValueRef path[64];
 for (LLVMValueRef f = LLVMGetFirstFunction(module); f; f = LLVMGetNextFunction(f)) {
  for (LLVMBasicBlockRef b = LLVMGetFirstBasicBlock(f); b; b = LLVMGetNextBasicBlock(b)) {
   for (LLVMValueRef i = LLVMGetFirstInstruction(b); i; i = LLVMGetNextInstruction(i)) {
    LLVMOpcode op = LLVMGetInstructionOpcode(i);
    LLVMValueRef p = 0;
    if (op == LLVMLoad) p = LLVMGetOperand(i, 0);
    if (op == LLVMStore) p = LLVMGetOperand(i, 1);
    if (p && elisacorePackedAddress(p, path, 0)) LLVMSetAlignment(i, 1);
   }
  }
 }
}

// 1 when fnType is `void(i32)` (want_int_param) or `void()`, non-variadic.
static int elisacoreLibcNoreturnSignature(LLVMTypeRef fnType, int want_int_param) {
	if (LLVMIsFunctionVarArg(fnType)) {
		return 0;
	}
	if (LLVMGetTypeKind(LLVMGetReturnType(fnType)) != LLVMVoidTypeKind) {
		return 0;
	}
	unsigned n = LLVMCountParamTypes(fnType);
	if (!want_int_param) {
		return n == 0;
	}
	if (n != 1) {
		return 0;
	}
	LLVMTypeRef param;
	LLVMGetParamTypes(fnType, &param);
	return LLVMGetTypeKind(param) == LLVMIntegerTypeKind && LLVMGetIntTypeWidth(param) == 32;
}

static void elisacoreAddNoreturnAttr(LLVMContextRef ctx, LLVMValueRef fn) {
	unsigned kind = LLVMGetEnumAttributeKindForName("noreturn", strlen("noreturn"));
	if (kind != 0) {
		LLVMAddAttributeAtIndex(fn, LLVMAttributeFunctionIndex, LLVMCreateEnumAttribute(ctx, kind, 0));
	}
}

static void elisacorePanicReportAddEnumAttr(LLVMContextRef ctx, LLVMValueRef fn, const char *name, uint64_t value) {
	unsigned kind = LLVMGetEnumAttributeKindForName(name, strlen(name));
	if (kind == 0) {
		return;
	}
	LLVMAddAttributeAtIndex(fn, LLVMAttributeFunctionIndex, LLVMCreateEnumAttribute(ctx, kind, value));
}

// Create a type attribute (e.g. "byval"/"sret") for the given type.
static LLVMAttributeRef elisacoreCreateTypeAttr(LLVMContextRef ctx, const char *name, size_t nameLen, LLVMTypeRef ty) {
	unsigned kind = LLVMGetEnumAttributeKindForName(name, nameLen);
	if (kind == 0) {
		return NULL;
	}
	return LLVMCreateTypeAttribute(ctx, kind, ty);
}

static void elisacoreAddFuncTypeAttr(LLVMValueRef fn, unsigned index, LLVMContextRef ctx, const char *name, size_t nameLen, LLVMTypeRef ty) {
	LLVMAttributeRef attr = elisacoreCreateTypeAttr(ctx, name, nameLen, ty);
	if (attr != NULL) {
		LLVMAddAttributeAtIndex(fn, index, attr);
	}
}

static void elisacoreAddCallTypeAttr(LLVMValueRef call, unsigned index, LLVMContextRef ctx, const char *name, size_t nameLen, LLVMTypeRef ty) {
	LLVMAttributeRef attr = elisacoreCreateTypeAttr(ctx, name, nameLen, ty);
	if (attr != NULL) {
		LLVMAddCallSiteAttribute(call, index, attr);
	}
}

// Add a value-less enum attribute (e.g. "noalias") to a function at the given
// attribute index.
static void elisacoreAddFuncEnumAttr(LLVMValueRef fn, unsigned index, LLVMContextRef ctx, const char *name, size_t nameLen) {
	unsigned kind = LLVMGetEnumAttributeKindForName(name, nameLen);
	if (kind == 0) {
		return;
	}
	LLVMAttributeRef attr = LLVMCreateEnumAttribute(ctx, kind, 0);
	LLVMAddAttributeAtIndex(fn, index, attr);
}
*/
import "C"

import (
	"unsafe"
)

type ModuleRef = C.LLVMModuleRef

type Linkage = C.LLVMLinkage

type TypeKind = C.LLVMTypeKind

const (
	InternalLinkage            = C.LLVMInternalLinkage
	AvailableExternallyLinkage = C.LLVMAvailableExternallyLinkage
	PrivateLinkage             = C.LLVMPrivateLinkage
	PointerTypeKind            = C.LLVMPointerTypeKind
	IntegerTypeKind            = C.LLVMIntegerTypeKind
)

func PointerTypeInContext(context ContextRef, addressSpace Unsigned) TypeRef {
	return C.LLVMPointerTypeInContext(context, addressSpace)
}

func SetGlobalConstant(global ValueRef, constant Bool) {
	C.LLVMSetGlobalConstant(global, constant)
}

func SetInitializer(global, value ValueRef) { C.LLVMSetInitializer(global, value) }

func SetLinkage(global ValueRef, linkage Linkage) { C.LLVMSetLinkage(global, linkage) }

func CountBasicBlocks(function ValueRef) Unsigned {
	return C.LLVMCountBasicBlocks(function)
}

func GetNamedFunction(module ModuleRef, name *Char) ValueRef {
	return C.LLVMGetNamedFunction(module, name)
}

func StructSetBody(typ TypeRef, elements *TypeRef, count Unsigned, packed Bool) {
	C.LLVMStructSetBody(typ, elements, count, packed)
}

func Int32TypeInContext(context ContextRef) TypeRef {
	return C.LLVMInt32TypeInContext(context)
}

func GetReturnType(function TypeRef) TypeRef { return C.LLVMGetReturnType(function) }

func GetTypeKind(typ TypeRef) TypeKind { return C.LLVMGetTypeKind(typ) }

func TypeOf(value ValueRef) TypeRef { return C.LLVMTypeOf(value) }

func StructGetTypeAtIndex(typ TypeRef, index Unsigned) TypeRef {
	return C.LLVMStructGetTypeAtIndex(typ, index)
}

func TypeString(typ TypeRef) string {
	message := C.LLVMPrintTypeToString(typ)
	if message == nil {
		return ""
	}
	defer C.LLVMDisposeMessage(message)
	return C.GoString(message)
}

func Int8TypeInContext(context ContextRef) TypeRef {
	return C.LLVMInt8TypeInContext(context)
}

func Int64TypeInContext(context ContextRef) TypeRef {
	return C.LLVMInt64TypeInContext(context)
}

func GetIntTypeWidth(typ TypeRef) Unsigned {
	return C.LLVMGetIntTypeWidth(typ)
}

func ConstPointerNull(typ TypeRef) ValueRef {
	return C.LLVMConstPointerNull(typ)
}

func GetTypeByName2(context ContextRef, name *Char) TypeRef {
	return C.LLVMGetTypeByName2(context, name)
}

type Double = C.double

type Uint64 = C.uint64_t

func Int1TypeInContext(context ContextRef) TypeRef {
	return C.LLVMInt1TypeInContext(context)
}

func IntTypeInContext(context ContextRef, width Unsigned) TypeRef {
	return C.LLVMIntTypeInContext(context, width)
}

func VoidTypeInContext(context ContextRef) TypeRef {
	return C.LLVMVoidTypeInContext(context)
}

func ArrayType2(element TypeRef, count Uint64) TypeRef {
	return C.LLVMArrayType2(element, count)
}

func StructTypeInContext(context ContextRef, elements *TypeRef, count Unsigned, packed Bool) TypeRef {
	return C.LLVMStructTypeInContext(context, elements, count, packed)
}

func GlobalGetValueType(value ValueRef) TypeRef {
	return C.LLVMGlobalGetValueType(value)
}

func ConstReal(typ TypeRef, value Double) ValueRef {
	return C.LLVMConstReal(typ, value)
}

type Size = C.size_t

type UnnamedAddr = C.LLVMUnnamedAddr

const (
	ExternalLinkage    = C.LLVMExternalLinkage
	LinkOnceAnyLinkage = C.LLVMLinkOnceAnyLinkage
	GlobalUnnamedAddr  = C.LLVMGlobalUnnamedAddr
)

func AddGlobal(module ModuleRef, typ TypeRef, name *Char) ValueRef {
	return C.LLVMAddGlobal(module, typ, name)
}

func AddFunction(module ModuleRef, name *Char, typ TypeRef) ValueRef {
	return C.LLVMAddFunction(module, name, typ)
}

func AddAlias2(module ModuleRef, typ TypeRef, addressSpace Unsigned, aliasee ValueRef, name *Char) ValueRef {
	return C.LLVMAddAlias2(module, typ, addressSpace, aliasee, name)
}

func GetParam(function ValueRef, index Unsigned) ValueRef {
	return C.LLVMGetParam(function, index)
}

func FunctionType(result TypeRef, params *TypeRef, count Unsigned, variadic Bool) TypeRef {
	return C.LLVMFunctionType(result, params, count, variadic)
}

func ConstAllOnes(typ TypeRef) ValueRef {
	return C.LLVMConstAllOnes(typ)
}

func ConstSub(left, right ValueRef) ValueRef {
	return C.LLVMConstSub(left, right)
}

func ConstArray2(element TypeRef, values *ValueRef, count Uint64) ValueRef {
	return C.LLVMConstArray2(element, values, count)
}

func ConstNamedStruct(typ TypeRef, values *ValueRef, count Unsigned) ValueRef {
	return C.LLVMConstNamedStruct(typ, values, count)
}

func ConstInBoundsGEP2(typ TypeRef, base ValueRef, indices *ValueRef, count Unsigned) ValueRef {
	return C.LLVMConstInBoundsGEP2(typ, base, indices, count)
}

func SetUnnamedAddress(global ValueRef, kind UnnamedAddr) {
	C.LLVMSetUnnamedAddress(global, kind)
}

func LookupIntrinsicID(name *Char, length Size) Unsigned {
	return C.LLVMLookupIntrinsicID(name, length)
}

func GetIntrinsicDeclaration(module ModuleRef, id Unsigned, types *TypeRef, count Size) ValueRef {
	return C.LLVMGetIntrinsicDeclaration(module, id, types, count)
}

func PrintTypeToString(typ TypeRef) *Char {
	return C.LLVMPrintTypeToString(typ)
}

const WeakAnyLinkage = C.LLVMWeakAnyLinkage

func GetLinkage(global ValueRef) Linkage {
	return C.LLVMGetLinkage(global)
}

func GetValueName(value ValueRef) *Char {
	return C.LLVMGetValueName(value)
}

func ConstIntGetZExtValue(value ValueRef) UnsignedLongLong {
	return C.LLVMConstIntGetZExtValue(value)
}

func ConstStringInContext(context ContextRef, data *Char, length Unsigned, noNull Bool) ValueRef {
	return C.LLVMConstStringInContext(context, data, length, noNull)
}

func ConstIntToPtr(value ValueRef, typ TypeRef) ValueRef {
	return C.LLVMConstIntToPtr(value, typ)
}

func ConstPtrToInt(value ValueRef, typ TypeRef) ValueRef {
	return C.LLVMConstPtrToInt(value, typ)
}

const StructTypeKind = C.LLVMStructTypeKind

func CountStructElementTypes(typ TypeRef) Unsigned {
	return C.LLVMCountStructElementTypes(typ)
}

func IsPackedStruct(typ TypeRef) Bool {
	return C.LLVMIsPackedStruct(typ)
}

func TryConstIntGetZExtValue(value ValueRef, result *UnsignedLongLong) Int {
	return C.elisacoreConstIntGetZExtValue(value, result)
}

func ConstIndexInBounds(index, count ValueRef) Int {
	return C.elisacoreConstIndexInBounds(index, count)
}

const (
	CCallConv          = C.LLVMCCallConv
	ColdCallConv       = C.LLVMColdCallConv
	FastCallConv       = C.LLVMFastCallConv
	X86StdcallCallConv = C.LLVMX86StdcallCallConv
)

func ContextCreate() ContextRef { return C.LLVMContextCreate() }

func ContextDispose(context ContextRef) { C.LLVMContextDispose(context) }

func ModuleCreateWithNameInContext(name *Char, context ContextRef) ModuleRef {
	return C.LLVMModuleCreateWithNameInContext(name, context)
}

func DisposeModule(module ModuleRef) { C.LLVMDisposeModule(module) }

func DisposeMessage(message *Char) { C.LLVMDisposeMessage(message) }

func SetFunctionCallConv(function ValueRef, convention Unsigned) {
	C.LLVMSetFunctionCallConv(function, convention)
}

func Int16TypeInContext(context ContextRef) TypeRef {
	return C.LLVMInt16TypeInContext(context)
}

func DoubleTypeInContext(context ContextRef) TypeRef {
	return C.LLVMDoubleTypeInContext(context)
}

// HalfTypeInContext is LLVM's IEEE 754 binary16 type, the type of an Elisa `f16`.
func HalfTypeInContext(context ContextRef) TypeRef {
	return C.LLVMHalfTypeInContext(context)
}

func FloatTypeInContext(context ContextRef) TypeRef {
	return C.LLVMFloatTypeInContext(context)
}

func StructCreateNamed(context ContextRef, name *Char) TypeRef {
	return C.LLVMStructCreateNamed(context, name)
}

func AlignPackedRecordAccesses(module ModuleRef) {
	C.elisacoreAlignPackedRecordAccesses(module)
}

func AppendModuleInlineAsm(module ModuleRef, text *Char, length Size) {
	C.LLVMAppendModuleInlineAsm(module, text, length)
}

func GetInlineAsmLocal(typ TypeRef, text *Char, textLen Size, constraints *Char, constraintsLen Size, sideEffects, alignStack Bool) ValueRef {
	return C.elisacoreGetInlineAsmLocal(typ, text, textLen, constraints, constraintsLen, sideEffects, alignStack)
}

func AddAlwaysInlineAttr(context ContextRef, function ValueRef, name *Char, nameLen Size) {
	C.elisacoreAddAlwaysInlineAttr(context, function, name, nameLen)
}

func AddFunctionStringAttr(context ContextRef, function ValueRef, name *Char, nameLen Size, value *Char, valueLen Size) {
	C.elisacoreAddFunctionStringAttr(context, function, name, nameLen, value, valueLen)
}

func IntrinsicIsOverloaded(id Unsigned) Bool {
	return C.LLVMIntrinsicIsOverloaded(id)
}

func Int128TypeInContext(context ContextRef) TypeRef {
	return C.LLVMInt128TypeInContext(context)
}

func IntrinsicGetType(context ContextRef, id Unsigned, types *TypeRef, count Size) TypeRef {
	return C.LLVMIntrinsicGetType(context, id, types, count)
}

func AddNoreturnAttr(context ContextRef, function ValueRef) {
	C.elisacoreAddNoreturnAttr(context, function)
}

func LibcNoreturnSignature(typ TypeRef, wantIntParam Int) Int {
	return C.elisacoreLibcNoreturnSignature(typ, wantIntParam)
}

func PanicReportAddEnumAttr(context ContextRef, function ValueRef, name *Char, value Uint64) {
	C.elisacorePanicReportAddEnumAttr(context, function, name, value)
}

func AddFuncTypeAttr(value ValueRef, index Unsigned, context ContextRef, name *Char, nameLen Size, typ TypeRef) {
	C.elisacoreAddFuncTypeAttr(value, index, context, name, nameLen, typ)
}

func AddCallTypeAttr(value ValueRef, index Unsigned, context ContextRef, name *Char, nameLen Size, typ TypeRef) {
	C.elisacoreAddCallTypeAttr(value, index, context, name, nameLen, typ)
}

func AddFuncEnumAttr(value ValueRef, index Unsigned, context ContextRef, name *Char, nameLen Size) {
	C.elisacoreAddFuncEnumAttr(value, index, context, name, nameLen)
}

type Int = C.int

const VoidTypeKind = C.LLVMVoidTypeKind

func GetNamedGlobal(module ModuleRef, name *Char) ValueRef {
	return C.LLVMGetNamedGlobal(module, name)
}

// These bindings preserve the existing allocation and release sites; they only
// keep Cgo out of files that manage names and constant-evaluation strings.
func CString(text string) *Char { return C.CString(text) }

func GoString(text *Char) string { return C.GoString(text) }

func Free(pointer unsafe.Pointer) { C.free(pointer) }

func CBytes(bytes []byte) unsafe.Pointer { return C.CBytes(bytes) }

// GetFunctionCallConv calls LLVMGetFunctionCallConv.
func GetFunctionCallConv(function ValueRef) Unsigned {
	return C.LLVMGetFunctionCallConv(function)
}

// DeleteFunction calls LLVMDeleteFunction.
func DeleteFunction(function ValueRef) {
	C.LLVMDeleteFunction(function)
}

// CountParams calls LLVMCountParams.
func CountParams(function ValueRef) Unsigned {
	return C.LLVMCountParams(function)
}

// GetAttributeCountAtIndex calls LLVMGetAttributeCountAtIndex.
func GetAttributeCountAtIndex(value ValueRef, attributeIndex AttributeIndex) Unsigned {
	return C.LLVMGetAttributeCountAtIndex(value, attributeIndex)
}

// GetAttributesAtIndex calls LLVMGetAttributesAtIndex.
func GetAttributesAtIndex(function ValueRef, index AttributeIndex, attrs *AttributeRef) {
	C.LLVMGetAttributesAtIndex(function, index, attrs)
}
