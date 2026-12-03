//go:build cgo

package llvm

/*
#include <stdlib.h>
#include <string.h>
#include <llvm-c/Core.h>

// elisa_coreDisjointMDString / Node mirror the helpers in
// llvm_exprs_llvmvalueiszeroconstant_*.go, duplicated here because cgo C
// definitions are per-file. They build the alias-scope metadata graph used to
// stamp disjoint-parameter element accesses (docs/84 §3.3 Increment 3b).
static LLVMMetadataRef elisa_coreDisjointMDString(LLVMContextRef ctx, const char* value) {
	if (value == NULL) {
		return LLVMMDStringInContext2(ctx, "", 0);
	}
	return LLVMMDStringInContext2(ctx, value, strlen(value));
}

static LLVMMetadataRef elisa_coreDisjointDomain(LLVMContextRef ctx, const char* domainName) {
	LLVMMetadataRef operands[1];
	operands[0] = elisa_coreDisjointMDString(ctx, domainName);
	return LLVMMDNodeInContext2(ctx, operands, 1);
}

static LLVMMetadataRef elisa_coreDisjointScope(LLVMContextRef ctx, LLVMMetadataRef domain, const char* scopeName) {
	LLVMMetadataRef operands[2];
	operands[0] = elisa_coreDisjointMDString(ctx, scopeName);
	operands[1] = domain;
	return LLVMMDNodeInContext2(ctx, operands, 2);
}

static void elisa_coreDisjointSetMD(LLVMValueRef inst, LLVMContextRef ctx, const char* kindName, LLVMMetadataRef* scopes, size_t count) {
	if (inst == NULL || ctx == NULL || kindName == NULL || count == 0) {
		return;
	}
	LLVMMetadataRef list = LLVMMDNodeInContext2(ctx, scopes, count);
	LLVMValueRef listValue = LLVMMetadataAsValue(ctx, list);
	LLVMSetMetadata(inst, LLVMGetMDKindIDInContext(ctx, kindName, strlen(kindName)), listValue);
}

// elisa_coreAttachDisjointParamScope stamps one element load/store with its own
// alias.scope (aliasScopeName) and a noalias list of N sibling scope names, all in
// a single domain (domainName). One domain per disjoint group is mandatory for
// LLVM's LoopAccessAnalysis memcheck elision (docs/84 §3.3 caveat b).
//
// Fail-closed: if either the own scope is empty/NULL or the sibling list is empty,
// NOTHING is stamped. A tagged access must always carry BOTH lists in the same
// domain; emitting alias.scope without the sibling noalias keeps all guards
// silently (caveat a), so we refuse to emit a half-tag.
static void elisa_coreAttachDisjointParamScope(LLVMValueRef inst, LLVMContextRef ctx,
	const char* domainName, const char* aliasScopeName,
	const char** noAliasScopeNames, size_t noAliasCount) {
	if (inst == NULL || ctx == NULL || domainName == NULL || aliasScopeName == NULL) {
		return;
	}
	if (aliasScopeName[0] == '\0' || noAliasCount == 0 || noAliasScopeNames == NULL) {
		return;
	}
	LLVMMetadataRef domain = elisa_coreDisjointDomain(ctx, domainName);

	LLVMMetadataRef ownScope[1];
	ownScope[0] = elisa_coreDisjointScope(ctx, domain, aliasScopeName);
	elisa_coreDisjointSetMD(inst, ctx, "alias.scope", ownScope, 1);

	LLVMMetadataRef* siblings = (LLVMMetadataRef*)malloc(sizeof(LLVMMetadataRef) * noAliasCount);
	if (siblings == NULL) {
		return;
	}
	size_t n = 0;
	for (size_t i = 0; i < noAliasCount; i++) {
		if (noAliasScopeNames[i] == NULL || noAliasScopeNames[i][0] == '\0') {
			continue;
		}
		siblings[n++] = elisa_coreDisjointScope(ctx, domain, noAliasScopeNames[i]);
	}
	if (n != 0) {
		elisa_coreDisjointSetMD(inst, ctx, "noalias", siblings, n);
	}
	free(siblings);
}

// elisa_coreAttachDarrayAndDisjointParamScope stamps one element load/store with
// BOTH alias-scope domains used for darray element accesses:
//   - the shared darray hdr-vs-elt domain (keeps header/data-ptr hoisting), and
//   - the per-function disjoint-param domain (lets LAA prove cross-param NoAlias).
//
// LLVM has one `!alias.scope` and one `!noalias` attachment slot per instruction, so
// preserving both domains means building combined lists in one call rather than
// setting metadata twice. Fail-closed for the disjoint half: if the param scope or
// sibling list is missing, emit nothing here and let the Go caller use the shared
// darray-only path instead.
static void elisa_coreAttachDarrayAndDisjointParamScope(LLVMValueRef inst, LLVMContextRef ctx,
	const char* darrayDomainName, const char* darrayAliasScopeName, const char* darrayNoAliasScopeName,
	const char* disjointDomainName, const char* disjointAliasScopeName,
	const char** disjointNoAliasScopeNames, size_t disjointNoAliasCount) {
	if (inst == NULL || ctx == NULL ||
		darrayDomainName == NULL || darrayAliasScopeName == NULL || darrayNoAliasScopeName == NULL ||
		disjointDomainName == NULL || disjointAliasScopeName == NULL ||
		disjointNoAliasScopeNames == NULL || disjointNoAliasCount == 0) {
		return;
	}
	if (darrayAliasScopeName[0] == '\0' || darrayNoAliasScopeName[0] == '\0' ||
		disjointAliasScopeName[0] == '\0') {
		return;
	}

	LLVMMetadataRef darrayDomain = elisa_coreDisjointDomain(ctx, darrayDomainName);
	LLVMMetadataRef disjointDomain = elisa_coreDisjointDomain(ctx, disjointDomainName);

	LLVMMetadataRef* noAliasScopes = (LLVMMetadataRef*)malloc(sizeof(LLVMMetadataRef) * (disjointNoAliasCount + 1));
	if (noAliasScopes == NULL) {
		return;
	}

	LLVMMetadataRef aliasScopes[2];
	aliasScopes[0] = elisa_coreDisjointScope(ctx, darrayDomain, darrayAliasScopeName);
	aliasScopes[1] = elisa_coreDisjointScope(ctx, disjointDomain, disjointAliasScopeName);
	size_t n = 0;
	noAliasScopes[n++] = elisa_coreDisjointScope(ctx, darrayDomain, darrayNoAliasScopeName);
	for (size_t i = 0; i < disjointNoAliasCount; i++) {
		if (disjointNoAliasScopeNames[i] == NULL || disjointNoAliasScopeNames[i][0] == '\0') {
			continue;
		}
		noAliasScopes[n++] = elisa_coreDisjointScope(ctx, disjointDomain, disjointNoAliasScopeNames[i]);
	}
	if (n > 1) {
		elisa_coreDisjointSetMD(inst, ctx, "alias.scope", aliasScopes, 2);
		elisa_coreDisjointSetMD(inst, ctx, "noalias", noAliasScopes, n);
	}
	free(noAliasScopes);
}
*/
import "C"

// IsAStoreInst calls LLVMIsAStoreInst.
func IsAStoreInst(value ValueRef) ValueRef {
	return C.LLVMIsAStoreInst(value)
}

// AttachDisjointParamScope calls elisa_coreAttachDisjointParamScope.
func AttachDisjointParamScope(instruction ValueRef, context ContextRef, domainName *Char, aliasScopeName *Char, noAliasScopeNames **Char, noAliasCount Size) {
	C.elisa_coreAttachDisjointParamScope(instruction, context, domainName, aliasScopeName, noAliasScopeNames, noAliasCount)
}

// AttachDarrayAndDisjointParamScope calls elisa_coreAttachDarrayAndDisjointParamScope.
func AttachDarrayAndDisjointParamScope(instruction ValueRef, context ContextRef, darrayDomainName *Char, darrayAliasScopeName *Char, darrayNoAliasScopeName *Char, disjointDomainName *Char, disjointAliasScopeName *Char, disjointNoAliasScopeNames **Char, disjointNoAliasCount Size) {
	C.elisa_coreAttachDarrayAndDisjointParamScope(instruction, context, darrayDomainName, darrayAliasScopeName, darrayNoAliasScopeName, disjointDomainName, disjointAliasScopeName, disjointNoAliasScopeNames, disjointNoAliasCount)
}
