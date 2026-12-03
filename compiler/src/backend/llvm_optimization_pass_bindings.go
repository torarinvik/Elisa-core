//go:build cgo

package backend

import "elisacore/src/backend/llvm"

func specializeShortTrips(g *llvmGenerator) int {
	return int(llvm.SpecializeShortTrips(g.module, g.targetMachine))
}

func unrollBoundedDivisionLoops(g *llvmGenerator) int {
	return int(llvm.OptimizeBoundedDivisionLoops(g.module, g.targetMachine))
}

func unrollLaggedRecurrences(g *llvmGenerator) int {
	return int(llvm.UnrollLaggedRecurrences(g.module))
}

func boundedLoopUnswitch(g *llvmGenerator) int {
	return int(llvm.BoundedLoopUnswitch(g.module))
}

func packPrivateBoolArrays(g *llvmGenerator) int {
	return int(llvm.PackPrivateBoolArrays(g.module, g.targetMachine))
}

func fastCheckedMul(g *llvmGenerator) int {
	return int(llvm.FastCheckedMul(g.module, g.targetMachine))
}

func proveSqrtNonNaN(g *llvmGenerator) int {
	return int(llvm.ProveSqrtNonNaN(g.module))
}

func optimizeSqrtNonNaN(g *llvmGenerator) int {
	return int(llvm.OptimizeSqrtNonNaN(g.module, g.targetMachine))
}

func biasValidationReturns(g *llvmGenerator) int {
	return int(llvm.BiasValidationReturns(g.module))
}
