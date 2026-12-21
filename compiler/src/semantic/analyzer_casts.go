package semantic

import (
	"elisacore/src/ast"
	"elisacore/src/lexer"
	"fmt"
	"strings"
)

func (a *Analyzer) inferLiteralType(expr ast.Expr) Type {
	switch n := expr.(type) {
	case *ast.IntLit:
		if n.Suffix != "" {
			if t, ok := a.namedTypes[n.Suffix]; ok {
				return t
			}
			if n.Suffix == "u" {
				return a.namedTypes["usize"]
			}
		}
		return a.namedTypes["int"]
	case *ast.FloatLit:
		if n.Suffix != "" {
			if t, ok := a.namedTypes[n.Suffix]; ok {
				return t
			}
		}
		return a.namedTypes["f64"]
	case *ast.StringLit:
		return &RefType{Elem: a.namedTypes["u8"], State: RefStateNonNull, Storage: RefStorageStatic, ExplicitStorage: true}
	case *ast.CharLit:
		return a.namedTypes["char"]
	case *ast.BoolLit:
		return a.namedTypes["bool"]
	case *ast.NullLit:
		return nullType
	default:
		return invalidType
	}
}

// IsErrorOrdinalConversion reports whether a value cast extracts the zero-based
// declaration index. A subset or union can renumber tags, so require the complete
// named family. The error union's internal status code stays one-based.
func IsErrorOrdinalConversion(src, dst Type) bool {
	family, ok := src.(*ErrorSetType)
	if !ok || family == nil || len(family.Tags) == 0 || family.HasParams() || family.HasPayloads() ||
		!strings.HasPrefix(family.Tags[0], family.Name+".") {
		return false
	}
	target, ok := dst.(*BuiltinType)
	return ok && target != nil && target.Name != "char" && IsIntegralType(target)
}

func (a *Analyzer) validCast(src, dst Type) bool {
	if SameType(src, dst) || IsInvalidType(src) || IsInvalidType(dst) {
		return true
	}
	if AssignableTo(dst, src) {
		return true
	}
	if IsErrorOrdinalConversion(src, dst) {
		return true
	}
	if _, ok := src.(*ConstEnumType); ok {
		return SameType(src, dst) || IsNumericType(dst)
	}
	if _, ok := dst.(*ConstEnumType); ok {
		return IsNumericType(src)
	}
	// A plain (non-packed) enum value may be postfix-cast to an unsigned integer type to obtain its
	// sequential tag ordinal. Packed enums are excluded: their runtime tag is NOT the sequential
	// ordinal (it is embedded in a bitfield word). The cast is a value extraction, not a reinterpret.
	if src, ok := src.(*EnumType); ok && src != nil && !src.Packed {
		return isUnsignedIntegerType(dst)
	}
	if _, ok := src.(*TypeParamType); ok {
		return true
	}
	if _, ok := dst.(*TypeParamType); ok {
		return true
	}
	if srcID, ok := src.(*IDType); ok {
		if SameType(src, dst) {
			return true
		}
		return SameType(srcID.Storage, dst)
	}
	if dstID, ok := dst.(*IDType); ok {
		return SameType(dstID.Storage, src)
	}
	if srcAddr, ok := src.(*AddressSpaceType); ok {
		if SameType(src, dst) {
			return true
		}
		return SameType(srcAddr.Storage, dst) || isPointerLikeCastType(dst)
	}
	if dstAddr, ok := dst.(*AddressSpaceType); ok {
		return SameType(dstAddr.Storage, src)
	}
	if IsNumericType(src) && IsNumericType(dst) {
		return true
	}
	if IsNullType(src) {
		if ref, ok := dst.(*RefType); ok {
			return ref.State != RefStateNonNull
		}
		if _, ok := dst.(*OptionalType); ok {
			return true
		}
	}
	if srcRef, ok := src.(*RefType); ok {
		if dstRef, ok := dst.(*RefType); ok {
			if !refStateAssignable(dstRef.State, srcRef.State) {
				return false
			}
			if refRegionAssignable(dstRef.Region, srcRef.Region) {
				return true
			}
			// A pointer reinterpretation may explicitly rebind the target's region
			// qualifier (for example, an allocator turning raw arena storage into
			// `T& @r`). It is not an assignment: the cast still passes through the
			// Unsafe.PointerCast permission check, and region-flow analysis retains
			// the source provenance so the caller cannot use a forged longer-lived
			// view after its actual owner is destroyed.
			return isPointerLikeCastType(src) && isPointerLikeCastType(dst)
		}
	}
	if isPointerLikeCastType(src) && isPointerLikeCastType(dst) {
		return true
	}
	if isPointerLikeCastType(src) && IsNumericType(dst) {
		return true
	}
	if IsNumericType(src) && isPointerLikeCastType(dst) {
		return true
	}
	return isOpaqueHandleCast(src, dst)
}

// isOpaqueHandleCast reports a reinterpret between a reference and an opaque extern
// handle (`extern LLVMModuleRef`). The handle is a pointer the program never
// dereferences, so moving it to and from a raw `void&` is the boundary a C API that
// returns `void*` needs. It forges authority either way, so castRequiresUnsafePointerCast
// gates it on Unsafe.PointerCast. Inline C layouts (pthread types) are not handles.
func isOpaqueHandleCast(src, dst Type) bool {
	_, srcRef := src.(*RefType)
	_, dstRef := dst.(*RefType)
	return (srcRef && isOpaqueHandleType(dst)) || (dstRef && isOpaqueHandleType(src))
}

func isOpaqueHandleType(t Type) bool {
	opaque, ok := t.(*OpaqueType)
	if !ok || opaque == nil {
		return false
	}
	return opaque.CHeader != "pthread.h"
}

// isValueConversion reports whether a cast changes a value's numeric representation or domain — a
// conversion that is the CONSTRUCTOR's job (`T(x)` / `x.T()`), not a bit reinterpret. `.cast[T]` is
// the canonical reinterpret/bitcast and rejects these; the value forms accept them.
//
// It is deliberately width-agnostic: any plain-numeric -> different-plain-numeric counts (even a
// same-width sign reinterpret like usize -> i64, which `i64(x)` performs losslessly), as does
// const-enum <-> numeric. Pointer/ref reinterprets are NOT caught — a pointer/ref is not a numeric
// type, so `ptr.cast[i64]` / `int.cast[T&]` stay valid reinterprets.
func (a *Analyzer) isValueConversion(src, dst Type) bool {
	if SameType(src, dst) || IsInvalidType(src) || IsInvalidType(dst) {
		return false
	}
	// IDType / AddressSpaceType are tagged storage: a cast to/from them keeps the bits unchanged and
	// only adds/removes a phantom tag, so it is a reinterpret (`.cast`), not a value conversion —
	// even though IsNumericType reports them numeric via their storage.
	if isStorageTagType(src) || isStorageTagType(dst) {
		return false
	}
	if IsErrorOrdinalConversion(src, dst) {
		return true
	}
	if _, ok := src.(*ConstEnumType); ok {
		return IsNumericType(dst)
	}
	if _, ok := dst.(*ConstEnumType); ok {
		return IsNumericType(src)
	}
	// Plain enum → unsigned integer: a value extraction (tag ordinal), not a bit reinterpret.
	if src, ok := src.(*EnumType); ok && src != nil && !src.Packed {
		return isUnsignedIntegerType(dst)
	}
	return IsNumericType(src) && IsNumericType(dst)
}

func isStorageTagType(t Type) bool {
	switch t.(type) {
	case *IDType, *AddressSpaceType:
		return true
	default:
		return false
	}
}

// nullableScalarRefValueConversion reports a value conversion of a numeric/bool
// reference that is not proven non-null to a numeric/bool target. The backend lowers
// such a conversion as a load of the referent (except to uintptr, which keeps the
// address bits), so it needs the same non-null proof as indexing or field access.
func nullableScalarRefValueConversion(src, dst Type) bool {
	ref, ok := src.(*RefType)
	if !ok || ref == nil || ref.State == RefStateNonNull {
		return false
	}
	if !IsNumericType(ref.Elem) && !IsBoolType(ref.Elem) {
		return false
	}
	if builtin, ok := dst.(*BuiltinType); ok && builtin != nil && builtin.Name == "uintptr" {
		return false
	}
	return IsNumericType(dst) || IsBoolType(dst)
}

func isPointerLikeCastType(t Type) bool {
	switch t.(type) {
	case *RefType, *CStrType, *FuncType:
		return true
	default:
		return false
	}
}

func unsafePointerCastRefs(pos lexer.Pos) []ast.PermissionRef {
	return []ast.PermissionRef{{Position: pos, Name: "Unsafe", Member: "PointerCast"}}
}

func unsafeGuestHostPointerCastRefs(pos lexer.Pos) []ast.PermissionRef {
	return []ast.PermissionRef{{Position: pos, Name: "Unsafe", Member: "GuestHostPointerCast"}}
}

func unsafePointerArithmeticRefs(pos lexer.Pos) []ast.PermissionRef {
	return []ast.PermissionRef{{Position: pos, Name: "Unsafe", Member: "PointerArithmetic"}}
}

func unsafeIndirectCallRefs(pos lexer.Pos) []ast.PermissionRef {
	return []ast.PermissionRef{{Position: pos, Name: "Unsafe", Member: "IndirectCall"}}
}

func unsafeLeakRefs(pos lexer.Pos) []ast.PermissionRef {
	return []ast.PermissionRef{{Position: pos, Name: "Unsafe", Member: "Leak"}}
}

// isIndirectCallTarget reports whether a CallExpr.Func is the synthetic cast
// produced by the postfix `value.call_as[func(...)->T](args)` form, i.e. a raw
// function-pointer value being invoked through its asserted signature. Such a
// call is the operation gated by Unsafe.IndirectCall.
func isIndirectCallTarget(fn ast.Expr) bool {
	cast, ok := fn.(*ast.CastExpr)
	return ok && cast != nil && cast.Origin == ast.CastExprOriginIndirectCall
}

func unsafeRawExternRefs(pos lexer.Pos) []ast.PermissionRef {
	return []ast.PermissionRef{{Position: pos, Name: "Unsafe", Member: "RawExtern"}}
}

func unsafeMutableGlobalRefs(pos lexer.Pos) []ast.PermissionRef {
	return []ast.PermissionRef{{Position: pos, Name: "Unsafe", Member: "MutableGlobal"}}
}

func globalReadRefs(pos lexer.Pos) []ast.PermissionRef {
	return []ast.PermissionRef{{Position: pos, Name: "Global", Member: "Read"}}
}

func globalWriteRefs(pos lexer.Pos) []ast.PermissionRef {
	return []ast.PermissionRef{{Position: pos, Name: "Global", Member: "Write"}}
}

func unsafeUncheckedIndexRefs(pos lexer.Pos) []ast.PermissionRef {
	return []ast.PermissionRef{{Position: pos, Name: "Unsafe", Member: "UncheckedIndex"}}
}

func unsafeThreadShareRefs(pos lexer.Pos) []ast.PermissionRef {
	return []ast.PermissionRef{{Position: pos, Name: "Unsafe", Member: "ThreadShare"}}
}

func unsafeStaleRefRefs(pos lexer.Pos) []ast.PermissionRef {
	return []ast.PermissionRef{{Position: pos, Name: "Unsafe", Member: "StaleRef"}}
}

func unsafeAliasRefs(pos lexer.Pos) []ast.PermissionRef {
	return []ast.PermissionRef{{Position: pos, Name: "Unsafe", Member: "Alias"}}
}

func unsafeBufferReinterpretRefs(pos lexer.Pos) []ast.PermissionRef {
	return []ast.PermissionRef{{Position: pos, Name: "Unsafe", Member: "BufferReinterpret"}}
}

func binaryExprRequiresUnsafePointerArithmetic(op lexer.TokenKind, left, right Type) bool {
	if op != lexer.TOKEN_PLUS && op != lexer.TOKEN_MINUS {
		return false
	}
	if _, ok := left.(*RefType); ok && IsIntegralStorageType(right) {
		return true
	}
	if op == lexer.TOKEN_PLUS {
		if _, ok := right.(*RefType); ok && IsIntegralStorageType(left) {
			return true
		}
	}
	return false
}

func indexExprRequiresUnsafeUncheckedIndex(obj Type) bool {
	if IsInvalidType(obj) {
		return false
	}
	ref, ok := obj.(*RefType)
	if !ok || ref == nil {
		return false
	}
	return IsNumericType(ref.Elem) || IsBoolType(ref.Elem)
}

// castValueSource returns the type a cast converts. A value conversion (`r.i64()`) on a
// reference to a number or bool reads the referenced value, so the conversion starts from
// the pointee and casts no pointer. An explicit `.cast[T]`
// reinterprets the reference's address, and a `uintptr` target keeps the address bits,
// so both convert the reference itself.
func castValueSource(cast *ast.CastExpr, src, dst Type) Type {
	ref, ok := src.(*RefType)
	if !ok || ref == nil || cast.Origin == ast.CastExprOriginExplicitCast {
		return src
	}
	if builtin, ok := dst.(*BuiltinType); ok && builtin != nil && builtin.Name == "uintptr" {
		return src
	}
	readsValue := func(t Type) bool { return IsNumericType(t) || IsBoolType(t) }
	if readsValue(ref.Elem) && readsValue(dst) {
		return ref.Elem
	}
	return src
}

func castRequiresUnsafePointerCast(src, dst Type) bool {
	if IsInvalidType(src) || IsInvalidType(dst) || SameType(src, dst) {
		return false
	}
	// AssignableTo lets a type parameter match anything (a `T&` accepts every ref), so between
	// pointer types that mention one it cannot tell a coercion from a reinterpret: `p.cast[T&]`
	// with `p: Node&` forges a `Box&` when T = Box. Only a cast that keeps the pointee is a
	// coercion there; every other one reinterprets in some instantiation.
	if isPointerLikeCastType(src) && isPointerLikeCastType(dst) && (containsTypeParam(src) || containsTypeParam(dst)) {
		return !genericPointerCastKeepsPointee(src, dst)
	}
	// A bare type parameter can be instantiated with any type, pointers included, so a cast into
	// one reinterprets in some instantiation: with T = Node&, `addr.cast[T]` forges a Node& from
	// an integer and `null.cast[T]` a null one. A cast out of one forges a pointer the same way
	// unless the target is a number, which at most discloses an address.
	if _, ok := dst.(*TypeParamType); ok {
		return true
	}
	if _, ok := src.(*TypeParamType); ok {
		return !IsNumericType(dst)
	}
	if isOpaqueHandleCast(src, dst) {
		return true
	}
	if AssignableTo(dst, src) {
		return false
	}
	if IsNullType(src) {
		return false
	}
	if srcAddr, ok := src.(*AddressSpaceType); ok && srcAddr.Space == "guest" && isPointerLikeCastType(dst) {
		return false
	}
	if isPointerLikeCastType(src) && isPointerLikeCastType(dst) {
		return true
	}
	if isPointerLikeCastType(src) && IsNumericType(dst) {
		return true
	}
	if IsNumericType(src) && isPointerLikeCastType(dst) {
		return true
	}
	return false
}

// genericPointerCastKeepsPointee reports whether a pointer cast between types that mention a
// type parameter only changes the reference's qualifiers (mutability, state, storage, region)
// in a way an assignment would, keeping the pointee type itself.
func genericPointerCastKeepsPointee(src, dst Type) bool {
	srcRef, srcOK := src.(*RefType)
	dstRef, dstOK := dst.(*RefType)
	if !srcOK || !dstOK || srcRef == nil || dstRef == nil {
		return false
	}
	return SameType(srcRef.Elem, dstRef.Elem) && AssignableTo(dst, src)
}

func (a *Analyzer) castRequiresUnsafeGuestHostPointerCast(cast *ast.CastExpr, dst Type) bool {
	if a == nil || cast == nil {
		return false
	}
	if IsInvalidType(dst) || !isPointerLikeCastType(dst) {
		return false
	}
	// Producer/origin enforcement: converting ANY guest address carrier
	// (GuestVAddr[T]) into a host pointer requires Unsafe.GuestHostPointerCast,
	// even outside @boundary_pointer_args functions. This gates the *origin*
	// sites where guest addresses are produced (TLS/GOT resolution that returns
	// a GuestVAddr), not only HLE parameters, so a produced guest address cannot
	// be silently dereferenced as a host pointer.
	if src := a.exprType(cast.Operand); src != nil {
		if addr, ok := src.(*AddressSpaceType); ok && addr.Space == "guest" {
			return true
		}
	}
	// Consumer-boundary enforcement: a cast of an @boundary_pointer_args param.
	if a.currentFuncDecl == nil || a.currentFuncType == nil || len(a.currentFuncType.BoundaryPointerParamIndices) == 0 {
		return false
	}
	operand := cast.Operand
	for {
		if paren, ok := operand.(*ast.ParenExpr); ok {
			operand = paren.Inner
			continue
		}
		break
	}
	ident, ok := operand.(*ast.Ident)
	if !ok || ident == nil || ident.Name == "" {
		return false
	}
	paramIndex, ok := a.functionAnnotationParamIndex(a.currentFuncDecl, ident.Name)
	if !ok {
		return false
	}
	return intSliceContains(a.currentFuncType.BoundaryPointerParamIndices, paramIndex)
}

func (a *Analyzer) regionQualifierDefined(name string) bool {
	if name == "" {
		return false
	}
	if a.isProgramRegion(name) {
		return true
	}
	if a.currentScope != nil {
		if sym, ok := a.currentScope.Lookup(name); ok {
			if sym.Kind == SymbolRegion {
				return true
			}
			if (sym.Kind == SymbolLocal || sym.Kind == SymbolParam) && IsArenaValueOrRefType(sym.Type) {
				return true
			}
		}
	}
	return a.lookupRegionParam(name)
}

func (a *Analyzer) exprSummary(expr ast.Expr) string {
	switch n := expr.(type) {
	case *ast.IntLit:
		return n.Value
	case *ast.Ident:
		return n.Name
	case *ast.FieldExpr:
		object := a.exprSummary(n.Object)
		if object == "?" {
			return "?"
		}
		return fmt.Sprintf("%s.%s", object, n.Field)
	case *ast.IndexExpr:
		object := a.exprSummary(n.Object)
		index := a.exprSummary(n.Index)
		if object == "?" || index == "?" {
			return "?"
		}
		if n.Fallback == nil {
			return fmt.Sprintf("%s[%s]", object, index)
		}
		fallback := a.exprSummary(n.Fallback)
		if fallback == "?" {
			return "?"
		}
		return fmt.Sprintf("%s[%s] else %s", object, index, fallback)
	case *ast.BinaryExpr:
		return fmt.Sprintf("%s%s%s", a.exprSummary(n.Left), lexer.TokenName(n.Op), a.exprSummary(n.Right))
	case *ast.ParenExpr:
		return a.exprSummary(n.Inner)
	case *ast.CastExpr:
		return a.exprSummary(n.Operand)
	case *ast.MoveExpr:
		return a.exprSummary(n.Operand)
	case *ast.CanExpr:
		return a.exprSummary(n.Expr)
	default:
		return "?"
	}
}

// castForgesOrUpgradesReference reports the three pointer casts that manufacture authority the
// source never had, and that therefore ALWAYS require Unsafe.PointerCast (a hard error in every
// mode, not the default-mode warning other pointer reinterprets get):
//
//   - "forge": a plain number reinterpreted as a reference (`addr.cast[i64&]`) — there is no
//     provenance at all behind the result.
//   - "upgrade": a read-only reference reinterpreted as a mutable one (`r.cast[mutable T&]` or
//     the reborrow `(&r).cast[mutable T&]` with `r: T&`) — write capability over storage
//     this function does not own is invented.
//   - "cstr": the address of program storage or a number reinterpreted as a `cstr` — the
//     NUL-terminated, live byte-string invariant is invented.
//
// The reborrow idiom `(&r).cast[U]` (r already a reference; the cast yields the REFERENT) is
// judged by the referent, so `(&self).cast[mutable T&]` with `self: mutable T&` stays a sound
// reborrow, and `(&v).cast[...]` of a by-value binding (frame-owned storage) is not judged here.
func (a *Analyzer) castForgesOrUpgradesReference(cast *ast.CastExpr, src, dst Type) string {
	if a == nil || cast == nil || IsInvalidType(src) || IsInvalidType(dst) || SameType(src, dst) {
		return ""
	}
	if containsTypeParam(src) || containsTypeParam(dst) {
		return ""
	}
	if _, toCString := dst.(*CStrType); toCString {
		// A `cstr` promises a live, NUL-terminated byte string. The address of program storage
		// (`(&byte).cast[cstr]`, `(&buffer[0]).cast[cstr]`) or a number carries no such bound,
		// so the cast invents that invariant just as a forged reference invents provenance. A
		// reference received from foreign code (`getenv(...)`) keeps the ordinary rule.
		if _, fromAddress := stripOptimizationParens(cast.Operand).(*ast.AddrOfExpr); fromAddress || (IsNumericType(src) && !isStorageTagType(src)) {
			return "cstr"
		}
		return ""
	}
	dstRef, ok := dst.(*RefType)
	if !ok || dstRef == nil {
		return ""
	}
	if IsNumericType(src) && !isStorageTagType(src) {
		return "forge"
	}
	srcRef, ok := src.(*RefType)
	if !ok || srcRef == nil || !dstRef.Mutable || srcRef.Mutable {
		return ""
	}
	operand := cast.Operand
	for {
		if paren, ok := operand.(*ast.ParenExpr); ok {
			operand = paren.Inner
			continue
		}
		break
	}
	if _, isAddr := operand.(*ast.AddrOfExpr); isAddr {
		// `&v` of a by-value binding borrows storage this frame OWNS (a local or a by-value
		// param): casting that borrow to mutable writes no one else's memory, and the legacy
		// `(&owner).cast[mutable Arena&]` idiom depends on it. Only a reborrow through a
		// READ-ONLY reference (`(&x).cast[mutable T&]`, x: T&) reaches foreign storage.
		inner, ok := srcRef.Elem.(*RefType)
		if !ok || inner == nil || inner.Mutable {
			return ""
		}
	}
	return "upgrade"
}

func referenceAuthorityCastLabel(kind string) string {
	if kind == "cstr" {
		return "forging a C string from a pointer (`.cast[cstr]` of an address or number)"
	}
	if kind == "forge" {
		return "forging a reference from an integer (`.cast` of a number to a reference type)"
	}
	return "upgrading a read-only reference to a mutable one (`.cast[mutable T&]` of a non-mutable reference)"
}
