//go:build cgo

package llvm

/*
#include <stdlib.h>
#include <llvm-c/Analysis.h>
#include <llvm-c/BitWriter.h>
#include <llvm-c/Core.h>
#include <llvm-c/TargetMachine.h>
#include "parallel_emit.h"

extern void elisacorePruneObjectDeclarations(LLVMModuleRef m);
*/
import "C"

import (
	"fmt"
	"regexp"
	"unsafe"
)

func ValueName(v ValueRef) string {
	var n C.size_t
	p := C.LLVMGetValueName2(v, &n)
	return C.GoStringN(p, C.int(n))
}

func PartitionOwner(name string, parts int) int {
	hash := uint64(14695981039346656037)
	for i := 0; i < len(name); i++ {
		hash ^= uint64(name[i])
		hash *= 1099511628211
	}
	return int(hash % uint64(parts))
}

// FinishPartitionModule gives the partition's definitions their final
// linkage. It reports false when a symbol's identity cannot be matched across
// partitions; the caller then uses the module-split path.
func FinishPartitionModule(m ModuleRef, part, parts int, unit string, localHelpers ...map[string]bool) bool {
	for f := C.LLVMGetFirstFunction(m); f != nil; f = C.LLVMGetNextFunction(f) {
		if C.LLVMIsDeclaration(f) != 0 {
			continue
		}
		switch C.LLVMGetLinkage(f) {
		case C.LLVMExternalLinkage:
			if PartitionOwner(ValueName(f), parts) != part {
				C.LLVMSetLinkage(f, C.LLVMWeakODRLinkage)
			}
		case C.LLVMPrivateLinkage, C.LLVMInternalLinkage:
			// Only helpers explicitly generated in this module are local.
			if len(localHelpers) != 0 && localHelpers[0][ValueName(f)] {
				continue
			}
			if !ShareLocalDefinition(f, unit) {
				return false
			}
		}
	}
	for g := C.LLVMGetFirstGlobal(m); g != nil; g = C.LLVMGetNextGlobal(g) {
		if C.LLVMIsDeclaration(g) != 0 {
			continue
		}
		switch C.LLVMGetLinkage(g) {
		case C.LLVMExternalLinkage:
			if part != 0 {
				C.LLVMSetLinkage(g, C.LLVMWeakODRLinkage)
			}
		case C.LLVMPrivateLinkage, C.LLVMInternalLinkage:
			if C.LLVMGetUnnamedAddress(g) == C.LLVMGlobalUnnamedAddr {
				continue // address-insignificant: a private copy per partition is equivalent
			}
			if !ShareLocalDefinition(g, unit) {
				return false
			}
		}
	}
	// The cache key is the module's bitcode, so it must not depend on what
	// other partitions do: drop declarations this partition does not use and
	// name its private constants by their order here, not by the generator's
	// program-wide counter.
	C.elisacorePruneObjectDeclarations(m)
	ordinal := 0
	for g := C.LLVMGetFirstGlobal(m); g != nil; g = C.LLVMGetNextGlobal(g) {
		if C.LLVMGetLinkage(g) == C.LLVMPrivateLinkage && C.LLVMGetUnnamedAddress(g) == C.LLVMGlobalUnnamedAddr {
			name := fmt.Sprintf("elisa.p.%d", ordinal)
			cname := C.CString(name)
			C.LLVMSetValueName2(g, cname, C.size_t(len(name)))
			C.free(unsafe.Pointer(cname))
			ordinal++
		}
	}
	return true
}

// ShareLocalDefinition turns a module-local definition every partition may
// emit into one symbol the linker merges, so its address is the same from
// every partition. Its name must come from the source, not from LLVM's
// collision suffixes, or two partitions could disagree on it.
func ShareLocalDefinition(v ValueRef, unit string) bool {
	name := ValueName(v)
	if name == "" || numericNameSuffix.MatchString(name) {
		return false
	}
	shared := C.CString("elisa.unit." + unit + "." + name)
	C.LLVMSetValueName2(v, shared, C.size_t(len("elisa.unit."+unit+"."+name)))
	C.free(unsafe.Pointer(shared))
	C.LLVMSetLinkage(v, C.LLVMWeakODRLinkage)
	C.LLVMSetVisibility(v, C.LLVMHiddenVisibility)
	return true
}

var numericNameSuffix = regexp.MustCompile(`\.[0-9]+$`)
