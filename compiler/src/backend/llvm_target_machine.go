//go:build cgo

package backend

import (
	"elisacore/src/backend/llvm"
	"elisacore/src/backend/llvmnative/memoryfills"
	"elisacore/src/semantic"
	"fmt"
	"strings"
	"unsafe"
)

func (g *llvmGenerator) ensureTargetMachine() error {
	if g.targetMachine != nil && g.targetData != nil && g.targetTriple != nil {
		return nil
	}
	if err := llvm.EnsureLLVMTargetRegistry(); err != nil {
		return err
	}

	tripleOwnedByLLVM := false
	var triple *llvm.Char
	if requested := strings.TrimSpace(g.requestedTargetTriple); requested != "" {
		triple = cString(requested)
	} else {
		triple = llvm.GetDefaultTargetTriple()
		tripleOwnedByLLVM = true
		if triple == nil {
			return fmt.Errorf("failed to determine default target triple")
		}
	}

	var target llvm.TargetRef
	var message *llvm.Char
	if llvm.GetTargetFromTriple(triple, &target, &message) != 0 {
		errText := llvm.DisposeLLVMMessage(message, "unknown LLVM target lookup error")
		tripleText := llvm.GoString(triple)
		if tripleOwnedByLLVM {
			llvm.DisposeMessage(triple)
		} else {
			llvm.Free(unsafe.Pointer(triple))
		}
		return fmt.Errorf("failed to resolve LLVM target %q: %s", tripleText, errText)
	}

	// For a NATIVE build (no explicit cross-target), tune for the host CPU and enable its features —
	// exactly what clang does by default (e.g. `-target-cpu apple-m1` on Apple Silicon). A generic
	// target leaves the scheduler model and post-baseline ISA features on the table. Cross builds keep
	// the generic target so the output stays portable.
	//
	// `-mcpu=<name>` (ELISACORE_TARGET_CPU, see RequestedTargetCPU) overrides both defaults:
	// `native` selects the host CPU and its features even for an explicit triple, `generic`
	// gives a portable baseline for a native build, and any other value names an LLVM CPU
	// (its default feature set is implied by the CPU name).
	identity, err := ResolveTargetIdentity(g.requestedTargetTriple)
	if err != nil {
		if tripleOwnedByLLVM {
			llvm.DisposeMessage(triple)
		} else {
			llvm.Free(unsafe.Pointer(triple))
		}
		return err
	}
	cpu, features := cString(identity.CPU), cString(identity.Features)
	// O0 must also disable machine-code optimization, not only IR passes.
	// The default machine pipeline spends substantial time on large debug builds.
	tm := llvm.CreateTargetMachineForOpt(target, triple, cpu, features, llvm.Int(g.optLevel))
	llvm.Free(unsafe.Pointer(cpu))
	llvm.Free(unsafe.Pointer(features))
	if tm == nil {
		tripleText := llvm.GoString(triple)
		if tripleOwnedByLLVM {
			llvm.DisposeMessage(triple)
		} else {
			llvm.Free(unsafe.Pointer(triple))
		}
		return fmt.Errorf("failed to create LLVM target machine for %s", tripleText)
	}

	dataLayout := llvm.CreateTargetDataLayout(tm)
	layoutText := llvm.CopyStringRepOfTargetData(dataLayout)
	llvm.SetDataLayout(g.module, layoutText)
	llvm.SetTarget(g.module, triple)
	llvm.DisposeMessage(layoutText)
	g.targetMachine = tm
	g.targetData = dataLayout
	g.targetTriple = triple
	g.targetTripleOwnedByLLVM = tripleOwnedByLLVM
	return nil
}

func (g *llvmGenerator) abiSizeOfType(t semantic.Type) (uint64, error) {
	if isVoidType(t) {
		return 0, nil
	}
	if err := g.ensureTargetMachine(); err != nil {
		return 0, err
	}
	llvmType, err := g.lowerType(t)
	if err != nil {
		return 0, err
	}
	size, err := g.abiSizeOfLLVMType(llvmType)
	if err != nil {
		return 0, err
	}
	return size, nil
}

func (g *llvmGenerator) abiSizeOfLLVMType(llvmType llvm.TypeRef) (uint64, error) {
	if err := g.ensureTargetMachine(); err != nil {
		return 0, err
	}
	return uint64(llvm.ABISizeOfType(g.targetData, llvmType)), nil
}

func (g *llvmGenerator) abiAlignmentOfType(t semantic.Type) (uint64, error) {
	if isVoidType(t) {
		return 1, nil
	}
	if err := g.ensureTargetMachine(); err != nil {
		return 0, err
	}
	llvmType, err := g.lowerType(t)
	if err != nil {
		return 0, err
	}
	return g.abiAlignmentOfLLVMType(llvmType)
}

func (g *llvmGenerator) abiAlignmentOfLLVMType(llvmType llvm.TypeRef) (uint64, error) {
	if err := g.ensureTargetMachine(); err != nil {
		return 0, err
	}
	return uint64(llvm.ABIAlignmentOfType(g.targetData, llvmType)), nil
}

func (g *llvmGenerator) abiOffsetOfLLVMElement(llvmType llvm.TypeRef, elementIndex int) (uint64, error) {
	if llvmType == nil {
		return 0, fmt.Errorf("cannot compute ABI offset for nil LLVM type")
	}
	if elementIndex < 0 {
		return 0, fmt.Errorf("cannot compute ABI offset for negative element index %d", elementIndex)
	}
	if err := g.ensureTargetMachine(); err != nil {
		return 0, err
	}
	return uint64(llvm.OffsetOfElement(g.targetData, llvmType, llvm.Unsigned(elementIndex))), nil
}

// syncWordBitsWithTarget makes `usize`/`isize`/`int`/`uintptr` follow the
// TARGET's pointer width instead of the host's.
//
// wordBits is seeded from unsafe.Sizeof(uintptr(0)) at construction, which is
// the compiler's OWN pointer size. That is right for a native build and wrong
// for every cross build: emitting for wasm32 on an arm64 host produced 4-byte
// pointers alongside an 8-byte `usize`, so a darray header laid out as
// {items, count, capacity} disagreed with the code indexing through it — the
// first bytes of a freshly built darray came back holding the LAST bytes
// written, and a module imported mmap(i64,…)->i64 next to memcpy(i32,i32,i64),
// which no host implementation can satisfy with one convention.
//
// The size comes from LLVM's data layout for the resolved triple rather than
// from matching triple strings, so a target this code has never heard of is
// still correct.
func (g *llvmGenerator) syncWordBitsWithTarget() error {
	if g == nil {
		return nil
	}
	if err := g.ensureTargetMachine(); err != nil {
		return err
	}
	if g.targetData == nil {
		return nil
	}
	// Address space 0: Elisa has no multi-address-space targets, and a
	// target whose AS0 pointer differs from its generic pointer would need a
	// deliberate decision here rather than a silent guess.
	pointerBytes := uint64(llvm.PointerSizeForAS(g.targetData, llvm.Unsigned(0)))
	if pointerBytes == 0 {
		return nil
	}
	g.wordBits = int(pointerBytes * 8)
	return nil
}

// ResolveTargetIdentity returns the same concrete target settings used by emission.
// Cache keys must include host features: an empty or native CPU request is not
// a portable target identity when caches are shared across machines.
func ResolveTargetIdentity(requestedTriple string) (TargetIdentity, error) {
	triple := strings.TrimSpace(requestedTriple)
	if triple == "" {
		value := llvm.GetDefaultTargetTriple()
		if value == nil {
			return TargetIdentity{}, fmt.Errorf("failed to determine default target triple")
		}
		triple = llvm.GoString(value)
		llvm.DisposeMessage(value)
	}
	cpu := RequestedTargetCPU()
	if cpu == "native" || (cpu == "" && strings.TrimSpace(requestedTriple) == "") {
		name, features := llvm.GetHostCPUName(), llvm.GetHostCPUFeatures()
		if name == nil || features == nil {
			if name != nil {
				llvm.DisposeMessage(name)
			}
			if features != nil {
				llvm.DisposeMessage(features)
			}
			return TargetIdentity{}, fmt.Errorf("failed to determine host CPU identity")
		}
		defer llvm.DisposeMessage(name)
		defer llvm.DisposeMessage(features)
		return TargetIdentity{Triple: triple, CPU: llvm.GoString(name), Features: llvm.GoString(features)}, nil
	}
	return TargetIdentity{Triple: triple, CPU: cpu}, nil
}

// Partition ABI mode: 0 preserves default codegen, 1 is O0, 2 is aggressive O3.
func machineCodegenMode(level OptimizationLevel) int {
	if level == OptimizationLevel0 {
		return 1
	}
	if level == OptimizationLevel3 {
		return 2
	}
	return 0
}

func expandSmallZeroFills(module llvm.ModuleRef) int {
	return memoryfills.ExpandConstantByteFills(unsafe.Pointer(module))
}
