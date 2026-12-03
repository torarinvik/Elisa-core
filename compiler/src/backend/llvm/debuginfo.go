//go:build cgo

package llvm

/*
#include <stdlib.h>
#include <llvm-c/Core.h>
#include <llvm-c/DebugInfo.h>

static LLVMDIBuilderRef elisacoreCreateDIBuilder(LLVMModuleRef m) {
	return LLVMCreateDIBuilder(m);
}

static LLVMMetadataRef elisacoreDIFile(LLVMDIBuilderRef dib, const char *name, size_t nameLen, const char *dir, size_t dirLen) {
	return LLVMDIBuilderCreateFile(dib, name, nameLen, dir, dirLen);
}

// Args: isOptimized=0, flags="", runtimeVer=0, splitName="", emissionFull,
// dwoId=0, splitDebugInlining=0, debugInfoForProfiling=0, sysRoot="", sdk="".
static LLVMMetadataRef elisacoreDICompileUnit(LLVMDIBuilderRef dib, LLVMMetadataRef file, const char *producer, size_t producerLen) {
	return LLVMDIBuilderCreateCompileUnit(
		dib, LLVMDWARFSourceLanguageC99, file, producer, producerLen,
		0, "", 0,
		0, "", 0,
		LLVMDWARFEmissionFull, 0, 0,
		0, "", 0, "", 0);
}

// CreateFunction args: isLocalToUnit=0, isDefinition=1, scopeLine=line, flags=0, isOptimized=0.
static LLVMMetadataRef elisacoreDIFunction(LLVMDIBuilderRef dib, LLVMMetadataRef scope, LLVMMetadataRef file,
		const char *name, size_t nameLen, const char *linkage, size_t linkageLen, unsigned line) {
	LLVMMetadataRef subType = LLVMDIBuilderCreateSubroutineType(dib, file, NULL, 0, 0);
	return LLVMDIBuilderCreateFunction(dib, scope, name, nameLen, linkage, linkageLen, file, line, subType,
		0, 1, line, 0, 0);
}

static void elisacoreSetSubprogram(LLVMValueRef fn, LLVMMetadataRef sp) {
	LLVMSetSubprogram(fn, sp);
}

static void elisacoreSetDebugLoc(LLVMContextRef ctx, LLVMBuilderRef b, unsigned line, unsigned col, LLVMMetadataRef scope) {
	if (scope == NULL) {
		return;
	}
	LLVMMetadataRef loc = LLVMDIBuilderCreateDebugLocation(ctx, line, col, scope, NULL);
	LLVMSetCurrentDebugLocation2(b, loc);
}

static void elisacoreClearDebugLoc(LLVMBuilderRef b) {
	LLVMSetCurrentDebugLocation2(b, NULL);
}

static void elisacoreFinalizeDIBuilder(LLVMDIBuilderRef dib) {
	LLVMDIBuilderFinalize(dib);
}

static void elisacoreDisposeDIBuilder(LLVMDIBuilderRef dib) {
	LLVMDisposeDIBuilder(dib);
}

static void elisacoreAddModuleFlagU32(LLVMModuleRef m, const char *key, size_t keyLen, unsigned val) {
	LLVMMetadataRef mv = LLVMValueAsMetadata(LLVMConstInt(LLVMInt32TypeInContext(LLVMGetModuleContext(m)), val, 0));
	LLVMAddModuleFlag(m, LLVMModuleFlagBehaviorWarning, key, keyLen, mv);
}

static LLVMMetadataRef elisacoreDIBasicType(LLVMDIBuilderRef dib, const char *name, size_t nameLen, uint64_t bits, unsigned encoding) {
	return LLVMDIBuilderCreateBasicType(dib, name, nameLen, bits, (LLVMDWARFTypeEncoding)encoding, 0);
}

// A pointer-sized (64-bit) DWARF pointer to the given pointee (NULL pointee => void*).
static LLVMMetadataRef elisacoreDIPointerType(LLVMDIBuilderRef dib, LLVMMetadataRef pointee) {
	return LLVMDIBuilderCreatePointerType(dib, pointee, 64, 64, 0, "", 0);
}

// AlwaysPreserve=1 so the variable survives even when unused.
static LLVMMetadataRef elisacoreDIParamVar(LLVMDIBuilderRef dib, LLVMMetadataRef scope, const char *name, size_t nameLen,
		unsigned argNo, LLVMMetadataRef file, unsigned line, LLVMMetadataRef ty) {
	return LLVMDIBuilderCreateParameterVariable(dib, scope, name, nameLen, argNo, file, line, ty, 1, 0);
}

static LLVMMetadataRef elisacoreDIAutoVar(LLVMDIBuilderRef dib, LLVMMetadataRef scope, const char *name, size_t nameLen,
		LLVMMetadataRef file, unsigned line, LLVMMetadataRef ty) {
	return LLVMDIBuilderCreateAutoVariable(dib, scope, name, nameLen, file, line, ty, 1, 0, 0);
}

// Associate a variable's storage (alloca / byval pointer) with its debug-info entry,
// inserting the dbg record at the end of the given block.
static void elisacoreDIInsertDeclare(LLVMDIBuilderRef dib, LLVMContextRef ctx, LLVMValueRef storage,
		LLVMMetadataRef varInfo, unsigned line, unsigned col, LLVMMetadataRef scope, LLVMBasicBlockRef block) {
	if (storage == NULL || varInfo == NULL || block == NULL) {
		return;
	}
	LLVMMetadataRef expr = LLVMDIBuilderCreateExpression(dib, NULL, 0);
	LLVMMetadataRef loc = LLVMDIBuilderCreateDebugLocation(ctx, line, col, scope, NULL);
	LLVMDIBuilderInsertDeclareRecordAtEnd(dib, storage, varInfo, expr, loc, block);
}

// A replaceable forward declaration (DW_TAG_structure_type = 0x13) used to break
// recursion: cache it, build members (self-references resolve to it), then replace.
static LLVMMetadataRef elisacoreDIForwardStruct(LLVMDIBuilderRef dib, LLVMMetadataRef scope,
		const char *name, size_t nameLen, LLVMMetadataRef file, uint64_t bits) {
	return LLVMDIBuilderCreateReplaceableCompositeType(dib, 0x13, name, nameLen, scope, file, 0, 0, bits, 0, 0, "", 0);
}

static LLVMMetadataRef elisacoreDIMember(LLVMDIBuilderRef dib, LLVMMetadataRef scope, const char *name, size_t nameLen,
		LLVMMetadataRef file, uint64_t bits, uint64_t offsetBits, LLVMMetadataRef ty) {
	return LLVMDIBuilderCreateMemberType(dib, scope, name, nameLen, file, 0, bits, 0, offsetBits, 0, ty);
}

static LLVMMetadataRef elisacoreDIStruct(LLVMDIBuilderRef dib, LLVMMetadataRef scope, const char *name, size_t nameLen,
		LLVMMetadataRef file, uint64_t bits, LLVMMetadataRef *members, unsigned numMembers) {
	return LLVMDIBuilderCreateStructType(dib, scope, name, nameLen, file, 0, bits, 0, 0, NULL, members, numMembers, 0, NULL, "", 0);
}

static void elisacoreReplaceMetadata(LLVMMetadataRef tmp, LLVMMetadataRef repl) {
	LLVMMetadataReplaceAllUsesWith(tmp, repl);
}

static LLVMMetadataRef elisacoreDIArray(LLVMDIBuilderRef dib, uint64_t sizeBits, LLVMMetadataRef elemTy, int64_t count) {
	LLVMMetadataRef sub = LLVMDIBuilderGetOrCreateSubrange(dib, 0, count);
	LLVMMetadataRef subs[1];
	subs[0] = sub;
	return LLVMDIBuilderCreateArrayType(dib, sizeBits, 0, elemTy, subs, 1);
}
*/
import "C"

// DIBuilderRef is C's LLVMDIBuilderRef.
type DIBuilderRef = C.LLVMDIBuilderRef

// AddModuleFlagU32 calls elisacoreAddModuleFlagU32.
func AddModuleFlagU32(module ModuleRef, key *Char, keyLen Size, value Unsigned) {
	C.elisacoreAddModuleFlagU32(module, key, keyLen, value)
}

// CreateDIBuilder calls elisacoreCreateDIBuilder.
func CreateDIBuilder(module ModuleRef) DIBuilderRef {
	return C.elisacoreCreateDIBuilder(module)
}

// DIFile calls elisacoreDIFile.
func DIFile(debugBuilder DIBuilderRef, name *Char, nameLen Size, dir *Char, dirLen Size) MetadataRef {
	return C.elisacoreDIFile(debugBuilder, name, nameLen, dir, dirLen)
}

// DICompileUnit calls elisacoreDICompileUnit.
func DICompileUnit(debugBuilder DIBuilderRef, file MetadataRef, producer *Char, producerLen Size) MetadataRef {
	return C.elisacoreDICompileUnit(debugBuilder, file, producer, producerLen)
}

// DIPointerType calls elisacoreDIPointerType.
func DIPointerType(debugBuilder DIBuilderRef, pointee MetadataRef) MetadataRef {
	return C.elisacoreDIPointerType(debugBuilder, pointee)
}

// DIBasicType calls elisacoreDIBasicType.
func DIBasicType(debugBuilder DIBuilderRef, name *Char, nameLen Size, bits Uint64, encoding Unsigned) MetadataRef {
	return C.elisacoreDIBasicType(debugBuilder, name, nameLen, bits, encoding)
}

// DIForwardStruct calls elisacoreDIForwardStruct.
func DIForwardStruct(debugBuilder DIBuilderRef, scope MetadataRef, name *Char, nameLen Size, file MetadataRef, bits Uint64) MetadataRef {
	return C.elisacoreDIForwardStruct(debugBuilder, scope, name, nameLen, file, bits)
}

// DIMember calls elisacoreDIMember.
func DIMember(debugBuilder DIBuilderRef, scope MetadataRef, name *Char, nameLen Size, file MetadataRef, bits Uint64, offsetBits Uint64, typ MetadataRef) MetadataRef {
	return C.elisacoreDIMember(debugBuilder, scope, name, nameLen, file, bits, offsetBits, typ)
}

// DIStruct calls elisacoreDIStruct.
func DIStruct(debugBuilder DIBuilderRef, scope MetadataRef, name *Char, nameLen Size, file MetadataRef, bits Uint64, members *MetadataRef, numMembers Unsigned) MetadataRef {
	return C.elisacoreDIStruct(debugBuilder, scope, name, nameLen, file, bits, members, numMembers)
}

// ReplaceMetadata calls elisacoreReplaceMetadata.
func ReplaceMetadata(tmp MetadataRef, repl MetadataRef) {
	C.elisacoreReplaceMetadata(tmp, repl)
}

// DIArray calls elisacoreDIArray.
func DIArray(debugBuilder DIBuilderRef, sizeBits Uint64, elementType MetadataRef, count Int64) MetadataRef {
	return C.elisacoreDIArray(debugBuilder, sizeBits, elementType, count)
}

// DIParamVar calls elisacoreDIParamVar.
func DIParamVar(debugBuilder DIBuilderRef, scope MetadataRef, name *Char, nameLen Size, argNo Unsigned, file MetadataRef, line Unsigned, typ MetadataRef) MetadataRef {
	return C.elisacoreDIParamVar(debugBuilder, scope, name, nameLen, argNo, file, line, typ)
}

// DIAutoVar calls elisacoreDIAutoVar.
func DIAutoVar(debugBuilder DIBuilderRef, scope MetadataRef, name *Char, nameLen Size, file MetadataRef, line Unsigned, typ MetadataRef) MetadataRef {
	return C.elisacoreDIAutoVar(debugBuilder, scope, name, nameLen, file, line, typ)
}

// DIInsertDeclare calls elisacoreDIInsertDeclare.
func DIInsertDeclare(debugBuilder DIBuilderRef, context ContextRef, storage ValueRef, varInfo MetadataRef, line Unsigned, col Unsigned, scope MetadataRef, block BlockRef) {
	C.elisacoreDIInsertDeclare(debugBuilder, context, storage, varInfo, line, col, scope, block)
}

// DIFunction calls elisacoreDIFunction.
func DIFunction(debugBuilder DIBuilderRef, scope MetadataRef, file MetadataRef, name *Char, nameLen Size, linkage *Char, linkageLen Size, line Unsigned) MetadataRef {
	return C.elisacoreDIFunction(debugBuilder, scope, file, name, nameLen, linkage, linkageLen, line)
}

// SetSubprogram calls elisacoreSetSubprogram.
func SetSubprogram(function ValueRef, sp MetadataRef) {
	C.elisacoreSetSubprogram(function, sp)
}

// SetDebugLoc calls elisacoreSetDebugLoc.
func SetDebugLoc(context ContextRef, builder BuilderRef, line Unsigned, col Unsigned, scope MetadataRef) {
	C.elisacoreSetDebugLoc(context, builder, line, col, scope)
}

// FinalizeDIBuilder calls elisacoreFinalizeDIBuilder.
func FinalizeDIBuilder(debugBuilder DIBuilderRef) {
	C.elisacoreFinalizeDIBuilder(debugBuilder)
}

// DisposeDIBuilder calls elisacoreDisposeDIBuilder.
func DisposeDIBuilder(debugBuilder DIBuilderRef) {
	C.elisacoreDisposeDIBuilder(debugBuilder)
}
