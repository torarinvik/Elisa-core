//go:build cgo

package backend

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unsafe"

	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/backend/llvmnative/resumableeffects"
	"elisacore/src/semantic"
)

// Resumable effect handlers (docs/130). The semantic pass generates the functions around an
// installation and gives each a role. Here the roles become LLVM attributes, every call
// that can suspend a function gets its cancellation exit, and the finished module goes to
// the native lowering in llvmnative/resumableeffects.

// loweredEffectRoles are the roles the native lowering acts on.
var loweredEffectRoles = []string{
	"resumable", "suspend", "begin", "run", "capture", "argument", "reads", "answers", "reply", "result", "region", "cancel", "undriven", "unused", dispatchingRole,
}

// dispatchingRole marks the driver of an installation, which stays an ordinary function:
// the lowering only changes which store of packed values it hands on.
const dispatchingRole = "dispatches"

// suspendedFunctionRole marks a function that operations suspend.
const suspendedFunctionRole = "resumable"

// resumableRegionUnitBytes is the unit in which the lowering reserves storage.
const resumableRegionUnitBytes = 16

// loweredEffectRole returns the role and facts of a function the native lowering replaces.
func loweredEffectRole(fn *ast.FuncDecl) (role string, facts []string) {
	annotation := semantic.EffectRole(fn)
	if len(annotation) == 0 || !slices.Contains(loweredEffectRoles, annotation[0]) {
		return "", nil
	}
	return annotation[0], annotation[1:]
}

// applyEffectRole tells the native lowering what a declared function is for and how it
// passes its values.
func (g *llvmGenerator) applyEffectRole(name string, value llvm.ValueRef, fn *semantic.FuncType) error {
	if g.result == nil || !g.hasGlobalScope() {
		return nil
	}
	sym, ok := g.lookupGlobal(name)
	if !ok || sym == nil {
		return nil
	}
	decl, _ := sym.Node.(*ast.FuncDecl)
	role, facts := loweredEffectRole(decl)
	if role == "" {
		return nil
	}
	if g.suspendedFunctions == nil {
		g.suspendedFunctions = map[llvm.ValueRef]bool{}
	}
	if role != dispatchingRole {
		g.suspendedFunctions[value] = role == suspendedFunctionRole
	}
	g.addFunctionStringAttribute(value, "elisa.effect", role)
	for _, fact := range facts {
		key, stated, ok := strings.Cut(fact, "=")
		if !ok {
			continue
		}
		g.addFunctionStringAttribute(value, "elisa.effect."+key, stated)
		if err := g.declareEffectFunction(stated); err != nil {
			return err
		}
	}
	layout, err := g.computeFuncAbiLayout(fn)
	if err != nil {
		return err
	}
	if layout.errorUnionOut {
		if err := g.applyEffectValue(value, fn.Return.(*semantic.ErrorUnionType).Value); err != nil {
			return err
		}
	}
	explicit := len(fn.Params) - len(fn.ImplicitParamNames)
	if err := g.applyEffectStore(value, name, role, fn, layout.paramBase()+explicit); err != nil {
		return err
	}
	if index := slices.Index(fn.ImplicitParamNames, semantic.RegionPolymorphicImplicitParamName); index >= 0 {
		g.addFunctionStringAttribute(value, "elisa.effect.region", strconv.Itoa(layout.paramBase()+explicit+index))
		return g.applyEffectStorage(value, "region.units", g.namedType("Arena"))
	}
	return nil
}

// applyEffectStore states which parameter of an operation, or of the driver that hands the
// operation's values to a clause, is the store of packed values. FIRST is the index of its
// first implicit parameter. A driver that takes packed values itself got them from the
// installing function, together with their store.
func (g *llvmGenerator) applyEffectStore(value llvm.ValueRef, name, role string, fn *semantic.FuncType, first int) error {
	if role != "suspend" && role != dispatchingRole {
		return nil
	}
	store := -1
	for index, implicit := range fn.ImplicitParamNames {
		enum, isStore := strings.CutPrefix(implicit, "__packed_store_")
		if !isStore || role == dispatchingRole && semantic.FuncTypeConsumesPackedEnumRoot(fn, enum) {
			continue
		}
		if store >= 0 {
			return fmt.Errorf("resumable effects: %s carries packed values of two enums, and an operation keeps the store of one", name)
		}
		store = first + index
	}
	if store >= 0 {
		g.addFunctionStringAttribute(value, "elisa.effect.store", strconv.Itoa(store))
	}
	return nil
}

// declareEffectFunction declares the function that a fact names, which the lowering reads
// layouts from. Another partition may define it. A fact that is a number names none.
func (g *llvmGenerator) declareEffectFunction(name string) error {
	sym, ok := g.lookupGlobal(name)
	if !ok || sym == nil {
		return nil
	}
	fn, ok := sym.Type.(*semantic.FuncType)
	if !ok {
		return nil
	}
	_, err := g.ensureFunctionDeclared(name, fn)
	return err
}

// applyEffectValue states the exact size of a value returned through a pointer, in units as
// large as its alignment: the lowering copies it into storage that holds nothing more.
func (g *llvmGenerator) applyEffectValue(value llvm.ValueRef, stored semantic.Type) error {
	size, err := g.abiSizeOfType(stored)
	if err != nil {
		return err
	}
	alignment, err := g.abiAlignmentOfType(stored)
	if err != nil {
		return err
	}
	unit := min(max(alignment, 1), resumableRegionUnitBytes)
	g.addFunctionStringAttribute(value, "elisa.effect.value.unit", strconv.FormatUint(unit, 10))
	g.addFunctionStringAttribute(value, "elisa.effect.value.units", strconv.FormatUint(size/unit, 10))
	return nil
}

func (g *llvmGenerator) applyEffectStorage(value llvm.ValueRef, key string, stored semantic.Type) error {
	size, err := g.abiSizeOfType(stored)
	if err != nil {
		return err
	}
	units := (size + resumableRegionUnitBytes - 1) / resumableRegionUnitBytes
	g.addFunctionStringAttribute(value, "elisa.effect."+key, strconv.FormatUint(units, 10))
	return nil
}

// isLoweredEffectFunction reports a function whose body only the module that owns it has.
func (g *llvmGenerator) isLoweredEffectFunction(value llvm.ValueRef) bool {
	_, lowered := g.suspendedFunctions[value]
	return lowered
}

func (g *llvmGenerator) lowerResumableEffects() error {
	if len(g.suspendedFunctions) == 0 {
		return nil
	}
	if err := resumableeffects.Lower(unsafe.Pointer(g.module)); err != nil {
		return fmt.Errorf("resumable effects: %w", err)
	}
	return nil
}

// suspensionCleanup is what a suspended function leaves behind when it is cancelled inside
// a statement: what was live when the statement began. A value the statement itself
// declares does not exist yet while the statement is evaluated.
type suspensionCleanup struct {
	earlier   []unsafe.Pointer
	cleanups  []scopedCleanupBinding
	regions   []regionBinding
	heapTemps []llvm.ValueRef
}

func (s *functionState) currentFunctionSuspends() bool {
	if len(s.g.suspendedFunctions) == 0 {
		return false
	}
	return s.g.suspendedFunctions[llvm.GetBasicBlockParent(llvm.GetInsertBlock(s.builder))]
}

func (s *functionState) currentFunctionPointer() unsafe.Pointer {
	return unsafe.Pointer(llvm.GetBasicBlockParent(llvm.GetInsertBlock(s.builder)))
}

// emitSuspendingStmt emits a statement of a function that can be suspended. A call inside
// it that suspends the function is followed by an exit that a cancelled computation leaves
// through, running the cleanup an early return would have run. The innermost statement that
// holds a call guards it.
func (s *functionState) emitSuspendingStmt(stmt ast.Stmt) error {
	cleanup := suspensionCleanup{
		earlier:   resumableeffects.SuspendingCalls(s.currentFunctionPointer()),
		cleanups:  slices.Clone(s.scopedCleanups),
		regions:   slices.Clone(s.regions),
		heapTemps: slices.Clone(s.heapTemps),
	}
	if err := s.emitStmtInner(stmt); err != nil {
		return err
	}
	for _, call := range resumableeffects.SuspendingCalls(s.currentFunctionPointer()) {
		if slices.Contains(cleanup.earlier, call) {
			continue
		}
		if err := s.guardSuspension(call, cleanup); err != nil {
			return err
		}
	}
	return nil
}

func (s *functionState) guardSuspension(call unsafe.Pointer, cleanup suspensionCleanup) error {
	current := llvm.GetInsertBlock(s.builder)
	held := current == llvm.GetInstructionParent(llvm.ValueRef(call))
	left, following := resumableeffects.GuardSuspension(call)
	if held {
		current = llvm.BlockRef(following)
	}
	cleanups, regions, heapTemps := s.scopedCleanups, s.regions, s.heapTemps
	s.scopedCleanups, s.regions, s.heapTemps = cleanup.cleanups, cleanup.regions, cleanup.heapTemps
	defer func() {
		s.scopedCleanups, s.regions, s.heapTemps = cleanups, regions, heapTemps
		llvm.PositionBuilderAtEnd(s.builder, current)
	}()
	llvm.PositionBuilderAtEnd(s.builder, llvm.BlockRef(left))
	if err := s.emitActiveScopedCleanup(); err != nil {
		return err
	}
	if s.currentBlockTerminated() {
		return nil
	}
	if err := s.emitRegionCleanup(); err != nil {
		return err
	}
	if err := s.emitHeapTempCleanup(); err != nil {
		return err
	}
	// The lowering sends this return to the release of the frame and never reads its value.
	returned := llvm.GetReturnType(llvm.GlobalGetValueType(llvm.GetBasicBlockParent(llvm.BlockRef(left))))
	if llvm.GetTypeKind(returned) == llvm.VoidTypeKind {
		llvm.BuildRetVoid(s.builder)
	} else {
		llvm.BuildRet(s.builder, llvm.GetUndef(returned))
	}
	return nil
}
