//go:build cgo

package llvm

/*
#include <stdlib.h>
#include <llvm-c/Core.h>

// Declare (idempotently) void elisa_trace_record(i8* name, i32 line) and return it
// plus its function type for building calls. The runtime that defines it lives in
// debug_referee.elisa (linked standalone alongside any program).
static LLVMValueRef elisacoreDeclareTraceRecord(LLVMModuleRef m, LLVMContextRef ctx, LLVMTypeRef *outFnTy) {
	LLVMTypeRef params[2];
	params[0] = LLVMPointerType(LLVMInt8TypeInContext(ctx), 0);
	params[1] = LLVMInt32TypeInContext(ctx);
	LLVMTypeRef fnTy = LLVMFunctionType(LLVMVoidTypeInContext(ctx), params, 2, 0);
	*outFnTy = fnTy;
	LLVMValueRef fn = LLVMGetNamedFunction(m, "elisa_trace_record");
	if (fn == NULL) {
		fn = LLVMAddFunction(m, "elisa_trace_record", fnTy);
	}
	return fn;
}

// A private, constant, null-terminated string global; returns its (opaque) pointer.
static LLVMValueRef elisacoreTraceStringGlobal(LLVMModuleRef m, LLVMContextRef ctx, const char *s, size_t len) {
	LLVMValueRef str = LLVMConstStringInContext(ctx, s, (unsigned)len, 0);
	LLVMTypeRef arrTy = LLVMArrayType(LLVMInt8TypeInContext(ctx), (unsigned)(len + 1));
	LLVMValueRef g = LLVMAddGlobal(m, arrTy, ".elisa.trace.fname");
	LLVMSetInitializer(g, str);
	LLVMSetGlobalConstant(g, 1);
	LLVMSetLinkage(g, LLVMPrivateLinkage);
	return g;
}

static void elisacoreBuildTraceCall(LLVMBuilderRef b, LLVMContextRef ctx, LLVMTypeRef fnTy, LLVMValueRef fn,
		LLVMValueRef nameGlobal, unsigned line) {
	LLVMValueRef args[2];
	args[0] = nameGlobal;
	args[1] = LLVMConstInt(LLVMInt32TypeInContext(ctx), line, 0);
	LLVMBuildCall2(b, fnTy, fn, args, 2, "");
}

// Declare (idempotently) void elisa_trace_record_value(i8* name, i32 line, i8* var, i64 value, i32 signed).
static LLVMValueRef elisacoreDeclareTraceRecordValue(LLVMModuleRef m, LLVMContextRef ctx, LLVMTypeRef *outFnTy) {
	LLVMTypeRef i8ptr = LLVMPointerType(LLVMInt8TypeInContext(ctx), 0);
	LLVMTypeRef params[5];
	params[0] = i8ptr;
	params[1] = LLVMInt32TypeInContext(ctx);
	params[2] = i8ptr;
	params[3] = LLVMInt64TypeInContext(ctx);
	params[4] = LLVMInt32TypeInContext(ctx);
	LLVMTypeRef fnTy = LLVMFunctionType(LLVMVoidTypeInContext(ctx), params, 5, 0);
	*outFnTy = fnTy;
	LLVMValueRef fn = LLVMGetNamedFunction(m, "elisa_trace_record_value");
	if (fn == NULL) {
		fn = LLVMAddFunction(m, "elisa_trace_record_value", fnTy);
	}
	return fn;
}

// Widen a scalar/pointer value to i64 for recording. Returns NULL for values that do not
// fit a single integer register (floats, aggregates) -- those are recorded as plain steps.
static LLVMValueRef elisacoreTraceValueToI64(LLVMBuilderRef b, LLVMContextRef ctx, LLVMValueRef v) {
	if (v == NULL) {
		return NULL;
	}
	LLVMTypeRef ty = LLVMTypeOf(v);
	LLVMTypeKind kind = LLVMGetTypeKind(ty);
	LLVMTypeRef i64 = LLVMInt64TypeInContext(ctx);
	if (kind == LLVMPointerTypeKind) {
		return LLVMBuildPtrToInt(b, v, i64, "trace.ptr");
	}
	if (kind == LLVMIntegerTypeKind) {
		unsigned w = LLVMGetIntTypeWidth(ty);
		if (w == 64) {
			return v;
		}
		if (w < 64) {
			return LLVMBuildZExt(b, v, i64, "trace.zext");
		}
		return LLVMBuildTrunc(b, v, i64, "trace.trunc");
	}
	return NULL;
}

static void elisacoreBuildTraceValueCall(LLVMBuilderRef b, LLVMContextRef ctx, LLVMTypeRef fnTy, LLVMValueRef fn,
		LLVMValueRef nameGlobal, unsigned line, LLVMValueRef varGlobal, LLVMValueRef value64, unsigned signedValue) {
	LLVMValueRef args[5];
	args[0] = nameGlobal;
	args[1] = LLVMConstInt(LLVMInt32TypeInContext(ctx), line, 0);
	args[2] = varGlobal;
	args[3] = value64;
	args[4] = LLVMConstInt(LLVMInt32TypeInContext(ctx), signedValue, 0);
	LLVMBuildCall2(b, fnTy, fn, args, 5, "");
}
*/
import "C"

// DeclareTraceRecord calls elisacoreDeclareTraceRecord.
func DeclareTraceRecord(module ModuleRef, context ContextRef, outFunctionType *TypeRef) ValueRef {
	return C.elisacoreDeclareTraceRecord(module, context, outFunctionType)
}

// DeclareTraceRecordValue calls elisacoreDeclareTraceRecordValue.
func DeclareTraceRecordValue(module ModuleRef, context ContextRef, outFunctionType *TypeRef) ValueRef {
	return C.elisacoreDeclareTraceRecordValue(module, context, outFunctionType)
}

// TraceStringGlobal calls elisacoreTraceStringGlobal.
func TraceStringGlobal(module ModuleRef, context ContextRef, text *Char, length Size) ValueRef {
	return C.elisacoreTraceStringGlobal(module, context, text, length)
}

// TraceValueToI64 calls elisacoreTraceValueToI64.
func TraceValueToI64(builder BuilderRef, context ContextRef, value ValueRef) ValueRef {
	return C.elisacoreTraceValueToI64(builder, context, value)
}

// BuildTraceValueCall calls elisacoreBuildTraceValueCall.
func BuildTraceValueCall(builder BuilderRef, context ContextRef, functionType TypeRef, function ValueRef, nameGlobal ValueRef, line Unsigned, varGlobal ValueRef, value64 ValueRef, signedValue Unsigned) {
	C.elisacoreBuildTraceValueCall(builder, context, functionType, function, nameGlobal, line, varGlobal, value64, signedValue)
}

// BuildTraceCall calls elisacoreBuildTraceCall.
func BuildTraceCall(builder BuilderRef, context ContextRef, functionType TypeRef, function ValueRef, nameGlobal ValueRef, line Unsigned) {
	C.elisacoreBuildTraceCall(builder, context, functionType, function, nameGlobal, line)
}
