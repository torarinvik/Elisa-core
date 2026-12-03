//go:build cgo

package backend

import (
	"path/filepath"
	"unsafe"

	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
)

// DWARF DW_ATE_* base-type encodings.
const (
	dwarfATEboolean  = 2
	dwarfATEfloat    = 4
	dwarfATEsigned   = 5
	dwarfATEunsigned = 7
)

// debugInfo carries the DWARF emission state for a module. Phase 1 emits a compile
// unit, one DISubprogram per defined function, and per-statement line locations --
// enough for a native (attach-model) debugger to symbolize backtraces, set
// source-line breakpoints, and show where execution is. Local-variable DWARF is a
// later phase.
type debugInfo struct {
	g         *llvmGenerator
	dib       llvm.DIBuilderRef
	file      llvm.MetadataRef
	cu        llvm.MetadataRef
	typeCache map[typeMemoKey]llvm.MetadataRef
	voidPtr   llvm.MetadataRef
}

func (g *llvmGenerator) initDebugInfo() {
	if g == nil || g.module == nil || g.di != nil {
		return
	}
	activeFile := g.result.ActiveFile()
	if activeFile == nil {
		return
	}
	// The DWARF "Debug Info Version" module flag must match LLVM's metadata version
	// or the verifier strips all debug info. Pin the Dwarf version too.
	keyDIV := llvm.CString("Debug Info Version")
	llvm.AddModuleFlagU32(g.module, keyDIV, llvm.Size(len("Debug Info Version")), 3)
	llvm.Free(unsafe.Pointer(keyDIV))
	keyDW := llvm.CString("Dwarf Version")
	llvm.AddModuleFlagU32(g.module, keyDW, llvm.Size(len("Dwarf Version")), 4)
	llvm.Free(unsafe.Pointer(keyDW))

	dib := llvm.CreateDIBuilder(g.module)

	fileName := filepath.Base(activeFile.Filename)
	dirName := filepath.Dir(activeFile.Filename)
	if dirName == "" {
		dirName = "."
	}
	nameC := llvm.CString(fileName)
	dirC := llvm.CString(dirName)
	file := llvm.DIFile(dib, nameC, llvm.Size(len(fileName)), dirC, llvm.Size(len(dirName)))
	llvm.Free(unsafe.Pointer(nameC))
	llvm.Free(unsafe.Pointer(dirC))

	producer := "elisacore"
	prodC := llvm.CString(producer)
	cu := llvm.DICompileUnit(dib, file, prodC, llvm.Size(len(producer)))
	llvm.Free(unsafe.Pointer(prodC))

	g.di = &debugInfo{g: g, dib: dib, file: file, cu: cu, typeCache: map[typeMemoKey]llvm.MetadataRef{}}
}

// diType returns (and caches) the DWARF type for an Elisa type. Phase 2 emits precise
// base types for numerics/bools and pointer types for references/optionals/pointer-like
// values; structs and other aggregates are rendered as an opaque blob of the right size
// for now (full DICompositeType is a later refinement). Feeds both lldb inspection and
// the upcoming state-trace recorder.
func (d *debugInfo) diType(t semantic.Type) llvm.MetadataRef {
	if d == nil || d.dib == nil {
		return nil
	}
	if t == nil {
		return d.voidPointer()
	}
	key := noteTypeKeyFor(t)
	if v, ok := d.typeCache[key]; ok {
		return v
	}
	result := d.buildDIType(t)
	d.typeCache[key] = result
	return result
}

func (d *debugInfo) voidPointer() llvm.MetadataRef {
	if d.voidPtr == nil {
		d.voidPtr = llvm.DIPointerType(d.dib, nil)
	}
	return d.voidPtr
}

func (d *debugInfo) basicType(name string, bits uint64, encoding llvm.Unsigned) llvm.MetadataRef {
	nameC := llvm.CString(name)
	defer llvm.Free(unsafe.Pointer(nameC))
	return llvm.DIBasicType(d.dib, nameC, llvm.Size(len(name)), llvm.Uint64(bits), encoding)
}

func (d *debugInfo) buildDIType(t semantic.Type) llvm.MetadataRef {
	g := d.g
	name := debugTypeName(t)

	if semantic.IsBoolType(t) {
		return d.basicType("bool", 8, dwarfATEboolean)
	}
	if isNumericType(t) {
		sizeBytes, err := g.abiSizeOfType(t)
		if err != nil || sizeBytes == 0 {
			sizeBytes = uint64(g.wordBits / 8)
		}
		enc := llvm.Unsigned(dwarfATEunsigned)
		switch {
		case isFloatType(t):
			enc = dwarfATEfloat
		case isSignedIntegerType(t):
			enc = dwarfATEsigned
		}
		return d.basicType(name, sizeBytes*8, enc)
	}
	if refT, ok := t.(*semantic.RefType); ok && refT != nil {
		return llvm.DIPointerType(d.dib, d.diType(refT.Elem))
	}
	if optT, ok := t.(*semantic.OptionalType); ok && optT != nil {
		// Optionals are pointer-or-null at the ABI level; point at the payload type.
		return llvm.DIPointerType(d.dib, d.diType(optT.Value))
	}
	if isPointerLikeType(t) {
		return d.voidPointer()
	}
	if st, ok := t.(*semantic.StructType); ok && st != nil && st.Decl != nil {
		return d.buildStructDIType(t, st)
	}
	if arr, ok := t.(*semantic.ArrayType); ok && arr != nil {
		return d.buildArrayDIType(t, arr)
	}
	if da, ok := t.(*semantic.DArrayType); ok && da != nil {
		return d.buildDArrayDIType(t, da)
	}
	// Remaining aggregates: an opaque blob sized to the type. Scalars (the values that
	// usually matter for "what produced this") are already precise.
	sizeBytes, err := g.abiSizeOfType(t)
	if err != nil || sizeBytes == 0 {
		return d.voidPointer()
	}
	return d.basicType(name, sizeBytes*8, dwarfATEunsigned)
}

// buildStructDIType emits a DICompositeType with one member per declared field (name,
// type, ABI byte offset). It pre-caches a replaceable forward declaration so a field
// that points back to the same struct resolves without infinite recursion.
func (d *debugInfo) buildStructDIType(t semantic.Type, st *semantic.StructType) llvm.MetadataRef {
	g := d.g
	sizeBytes, err := g.abiSizeOfType(t)
	if err != nil {
		return d.voidPointer()
	}
	nameC := llvm.CString(st.Name)
	fwd := llvm.DIForwardStruct(d.dib, d.cu, nameC, llvm.Size(len(st.Name)), d.file, llvm.Uint64(sizeBytes*8))
	llvm.Free(unsafe.Pointer(nameC))
	d.typeCache[noteTypeKeyFor(t)] = fwd

	llvmType, lerr := g.lowerType(t)
	members := make([]llvm.MetadataRef, 0, len(st.Decl.Fields))
	if lerr == nil {
		for i, fieldDecl := range st.Decl.Fields {
			field, ok := st.Fields[fieldDecl.Name]
			if !ok {
				continue
			}
			offsetBytes, oerr := g.abiOffsetOfLLVMElement(llvmType, i)
			if oerr != nil {
				continue
			}
			fieldSizeBytes, _ := g.abiSizeOfType(field.Type)
			fieldTy := d.diType(field.Type)
			mC := llvm.CString(field.Name)
			mem := llvm.DIMember(d.dib, fwd, mC, llvm.Size(len(field.Name)), d.file,
				llvm.Uint64(fieldSizeBytes*8), llvm.Uint64(offsetBytes*8), fieldTy)
			llvm.Free(unsafe.Pointer(mC))
			members = append(members, mem)
		}
	}

	var memPtr *llvm.MetadataRef
	if len(members) > 0 {
		memPtr = &members[0]
	}
	realC := llvm.CString(st.Name)
	real := llvm.DIStruct(d.dib, d.cu, realC, llvm.Size(len(st.Name)), d.file,
		llvm.Uint64(sizeBytes*8), memPtr, llvm.Unsigned(len(members)))
	llvm.Free(unsafe.Pointer(realC))
	llvm.ReplaceMetadata(fwd, real)
	d.typeCache[noteTypeKeyFor(t)] = real
	return real
}

// buildDArrayDIType describes a dynamic array (darray[T]) as a struct of its runtime
// header -- items (pointer to T), count, capacity -- so a debugger (and the lldb
// pretty-printer) can show length and elements instead of an opaque blob. Layout matches
// the runtime DynArray[T] struct: items@0, count@8, capacity@16.
func (d *debugInfo) buildDArrayDIType(t semantic.Type, da *semantic.DArrayType) llvm.MetadataRef {
	g := d.g
	sizeBytes, err := g.abiSizeOfType(t)
	if err != nil {
		return d.voidPointer()
	}
	name := "darray[" + debugTypeName(da.Elem) + "]"
	nameC := llvm.CString(name)
	fwd := llvm.DIForwardStruct(d.dib, d.cu, nameC, llvm.Size(len(name)), d.file, llvm.Uint64(sizeBytes*8))
	llvm.Free(unsafe.Pointer(nameC))
	d.typeCache[noteTypeKeyFor(t)] = fwd

	llvmType, lerr := g.lowerType(t)
	usizeT := g.namedType("usize")
	members := make([]llvm.MetadataRef, 0, 3)
	addMember := func(memberName string, index int, sizeBytes uint64, ty llvm.MetadataRef) {
		offsetBytes := uint64(0)
		if lerr == nil {
			if off, oerr := g.abiOffsetOfLLVMElement(llvmType, index); oerr == nil {
				offsetBytes = off
			}
		}
		mC := llvm.CString(memberName)
		members = append(members, llvm.DIMember(d.dib, fwd, mC, llvm.Size(len(memberName)), d.file,
			llvm.Uint64(sizeBytes*8), llvm.Uint64(offsetBytes*8), ty))
		llvm.Free(unsafe.Pointer(mC))
	}
	wordBytes := uint64(d.g.wordBits / 8)
	addMember("items", 0, wordBytes, llvm.DIPointerType(d.dib, d.diType(da.Elem)))
	addMember("count", 1, wordBytes, d.diType(usizeT))
	addMember("capacity", 2, wordBytes, d.diType(usizeT))

	var memPtr *llvm.MetadataRef
	if len(members) > 0 {
		memPtr = &members[0]
	}
	realC := llvm.CString(name)
	real := llvm.DIStruct(d.dib, d.cu, realC, llvm.Size(len(name)), d.file,
		llvm.Uint64(sizeBytes*8), memPtr, llvm.Unsigned(len(members)))
	llvm.Free(unsafe.Pointer(realC))
	llvm.ReplaceMetadata(fwd, real)
	d.typeCache[noteTypeKeyFor(t)] = real
	return real
}

func (d *debugInfo) buildArrayDIType(t semantic.Type, arr *semantic.ArrayType) llvm.MetadataRef {
	g := d.g
	sizeBytes, err := g.abiSizeOfType(t)
	if err != nil {
		return d.voidPointer()
	}
	elemTy := d.diType(arr.Elem)
	count := int64(0)
	if arr.HasConstSize {
		count = arr.ConstSize
	}
	return llvm.DIArray(d.dib, llvm.Uint64(sizeBytes*8), elemTy, llvm.Int64(count))
}

func debugTypeName(t semantic.Type) string {
	if b, ok := t.(*semantic.BuiltinType); ok && b != nil {
		return b.Name
	}
	if t == nil {
		return "void"
	}
	s := t.String()
	if s == "" {
		return "anon"
	}
	return s
}

// declareVariable associates a source variable's storage with a DWARF local/parameter
// variable so the debugger can read it by name. argNo > 0 marks a parameter (1-based).
func (d *debugInfo) declareVariable(state *functionState, name string, storage llvm.ValueRef, typ semantic.Type, line, argNo int) {
	if d == nil || d.dib == nil || state == nil || state.diScope == nil || storage == nil {
		return
	}
	if name == "" || name == "_" {
		return
	}
	if line <= 0 {
		line = 1
	}
	dty := d.diType(typ)
	if dty == nil {
		return
	}
	nameC := llvm.CString(name)
	defer llvm.Free(unsafe.Pointer(nameC))
	var diVar llvm.MetadataRef
	if argNo > 0 {
		diVar = llvm.DIParamVar(d.dib, state.diScope, nameC, llvm.Size(len(name)), llvm.Unsigned(argNo), d.file, llvm.Unsigned(line), dty)
	} else {
		diVar = llvm.DIAutoVar(d.dib, state.diScope, nameC, llvm.Size(len(name)), d.file, llvm.Unsigned(line), dty)
	}
	block := llvm.GetInsertBlock(state.builder)
	llvm.DIInsertDeclare(d.dib, d.g.context, storage, diVar, llvm.Unsigned(line), 1, state.diScope, block)
}

// attachFunction creates a DISubprogram for a defined function, attaches it to the
// LLVM function, records it as the active scope on the functionState, and seeds the
// builder with an entry debug location (so every instruction has a !dbg, which the
// verifier requires once a function carries debug info).
func (d *debugInfo) attachFunction(state *functionState, decl *ast.FuncDecl, fnValue llvm.ValueRef) {
	if d == nil || state == nil || decl == nil || fnValue == nil {
		return
	}
	line := decl.Pos().Line
	if line <= 0 {
		line = 1
	}
	name := decl.Name
	nameC := llvm.CString(name)
	// Use the LLVM symbol name as the linkage name so the debugger ties source to symbol.
	linkage := llvm.GoString(llvm.GetValueName(fnValue))
	linkageC := llvm.CString(linkage)
	sp := llvm.DIFunction(d.dib, d.cu, d.file, nameC, llvm.Size(len(name)), linkageC, llvm.Size(len(linkage)), llvm.Unsigned(line))
	llvm.Free(unsafe.Pointer(nameC))
	llvm.Free(unsafe.Pointer(linkageC))

	llvm.SetSubprogram(fnValue, sp)
	state.diScope = sp
	llvm.SetDebugLoc(d.g.context, state.builder, llvm.Unsigned(line), 1, sp)
}

// setLoc points the builder's current debug location at the given AST node's line
// within the active function scope. Subsequent instructions inherit it.
func (d *debugInfo) setLoc(state *functionState, node ast.Node) {
	if d == nil || state == nil || state.diScope == nil || node == nil {
		return
	}
	pos := node.Pos()
	line := pos.Line
	if line <= 0 {
		line = 1
	}
	col := pos.Col
	if col <= 0 {
		col = 1
	}
	llvm.SetDebugLoc(d.g.context, state.builder, llvm.Unsigned(line), llvm.Unsigned(col), state.diScope)
}

func (d *debugInfo) finalize() {
	if d == nil || d.dib == nil {
		return
	}
	llvm.FinalizeDIBuilder(d.dib)
}

func (d *debugInfo) dispose() {
	if d == nil || d.dib == nil {
		return
	}
	llvm.DisposeDIBuilder(d.dib)
	d.dib = nil
}
