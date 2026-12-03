//go:build cgo

package llvm

/*
#include <stdlib.h>
#include <string.h>
#include <llvm-c/Core.h>

static LLVMMetadataRef elisa_coreAliasMDString(LLVMContextRef ctx, const char* value) {
	if (value == NULL) {
		return LLVMMDStringInContext2(ctx, "", 0);
	}
	return LLVMMDStringInContext2(ctx, value, strlen(value));
}

static LLVMMetadataRef elisa_coreAliasMDNode(LLVMContextRef ctx, LLVMMetadataRef* operands, size_t count) {
	return LLVMMDNodeInContext2(ctx, operands, count);
}

static unsigned elisa_coreMetadataKindID(LLVMContextRef ctx, const char* kindName) {
	return LLVMGetMDKindIDInContext(ctx, kindName, strlen(kindName));
}

static void elisa_coreSetMetadataList(LLVMValueRef inst, LLVMContextRef ctx, const char* kindName, LLVMMetadataRef* scopes, size_t count) {
	if (inst == NULL || ctx == NULL || kindName == NULL || count == 0) {
		return;
	}
	LLVMMetadataRef list = elisa_coreAliasMDNode(ctx, scopes, count);
	LLVMValueRef listValue = LLVMMetadataAsValue(ctx, list);
	LLVMSetMetadata(inst, elisa_coreMetadataKindID(ctx, kindName), listValue);
}

static LLVMMetadataRef elisa_coreCreateAliasScopeDomain(LLVMContextRef ctx, const char* domainName) {
	LLVMMetadataRef operands[1];
	operands[0] = elisa_coreAliasMDString(ctx, domainName);
	return elisa_coreAliasMDNode(ctx, operands, 1);
}

static LLVMMetadataRef elisa_coreCreateAliasScope(LLVMContextRef ctx, LLVMMetadataRef domain, const char* scopeName) {
	LLVMMetadataRef operands[2];
	operands[0] = elisa_coreAliasMDString(ctx, scopeName);
	operands[1] = domain;
	return elisa_coreAliasMDNode(ctx, operands, 2);
}

static void elisa_coreAttachAliasScopeMetadata(LLVMValueRef inst, LLVMContextRef ctx, const char* domainName, const char* aliasScopeName,
	const char* noAliasScope1Name, int hasNoAliasScope1, const char* noAliasScope2Name, int hasNoAliasScope2) {
	if (inst == NULL || ctx == NULL || domainName == NULL || aliasScopeName == NULL) {
		return;
	}
	LLVMMetadataRef domain = elisa_coreCreateAliasScopeDomain(ctx, domainName);
	LLVMMetadataRef aliasScope = elisa_coreCreateAliasScope(ctx, domain, aliasScopeName);
	LLVMMetadataRef aliasScopes[1];
	aliasScopes[0] = aliasScope;
	elisa_coreSetMetadataList(inst, ctx, "alias.scope", aliasScopes, 1);

	LLVMMetadataRef noAliasScopes[2];
	size_t noAliasCount = 0;
	if (hasNoAliasScope1 && noAliasScope1Name != NULL) {
		noAliasScopes[noAliasCount++] = elisa_coreCreateAliasScope(ctx, domain, noAliasScope1Name);
	}
	if (hasNoAliasScope2 && noAliasScope2Name != NULL) {
		noAliasScopes[noAliasCount++] = elisa_coreCreateAliasScope(ctx, domain, noAliasScope2Name);
	}
	if (noAliasCount != 0) {
		elisa_coreSetMetadataList(inst, ctx, "noalias", noAliasScopes, noAliasCount);
	}
}

// elisa_coreAttachDarrayAndComprehensionScope combines the shared darray header/element
// separation with a comprehension's fresh-source/destination separation. LLVM has one metadata
// slot for each list, so setting the two domains separately would overwrite one of them.
static void elisa_coreAttachDarrayAndComprehensionScope(LLVMValueRef inst, LLVMContextRef ctx,
	const char* comprehensionDomainName, const char* comprehensionAliasScopeName,
	const char* comprehensionNoAliasScopeName) {
	if (inst == NULL || ctx == NULL || comprehensionDomainName == NULL ||
		comprehensionAliasScopeName == NULL || comprehensionNoAliasScopeName == NULL ||
		comprehensionDomainName[0] == '\0' || comprehensionAliasScopeName[0] == '\0' ||
		comprehensionNoAliasScopeName[0] == '\0') {
		return;
	}
	LLVMMetadataRef darrayDomain = elisa_coreCreateAliasScopeDomain(ctx, "elisa.darray.aa");
	LLVMMetadataRef comprehensionDomain = elisa_coreCreateAliasScopeDomain(ctx, comprehensionDomainName);
	LLVMMetadataRef aliasScopes[2];
	aliasScopes[0] = elisa_coreCreateAliasScope(ctx, darrayDomain, "elt");
	aliasScopes[1] = elisa_coreCreateAliasScope(ctx, comprehensionDomain, comprehensionAliasScopeName);
	LLVMMetadataRef noAliasScopes[2];
	noAliasScopes[0] = elisa_coreCreateAliasScope(ctx, darrayDomain, "hdr");
	noAliasScopes[1] = elisa_coreCreateAliasScope(ctx, comprehensionDomain, comprehensionNoAliasScopeName);
	elisa_coreSetMetadataList(inst, ctx, "alias.scope", aliasScopes, 2);
	elisa_coreSetMetadataList(inst, ctx, "noalias", noAliasScopes, 2);
}
*/
import "C"

// AttachDarrayAndComprehensionScope calls elisa_coreAttachDarrayAndComprehensionScope.
func AttachDarrayAndComprehensionScope(instruction ValueRef, context ContextRef, comprehensionDomainName *Char, comprehensionAliasScopeName *Char, comprehensionNoAliasScopeName *Char) {
	C.elisa_coreAttachDarrayAndComprehensionScope(instruction, context, comprehensionDomainName, comprehensionAliasScopeName, comprehensionNoAliasScopeName)
}
