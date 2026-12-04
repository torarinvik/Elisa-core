package semantic

import "strings"

func IsInvalidType(t Type) bool {
	_, ok := t.(*InvalidType)
	return ok
}

func IsNeverType(t Type) bool {
	_, ok := t.(*NeverType)
	return ok
}

func IsNullType(t Type) bool {
	_, ok := t.(*NullType)
	return ok
}

func IsOptionalType(t Type) (*OptionalType, bool) {
	opt, ok := t.(*OptionalType)
	return opt, ok
}

func UnwrapOptionalType(t Type) (Type, bool) {
	opt, ok := t.(*OptionalType)
	if !ok || opt == nil || opt.Value == nil {
		return t, false
	}
	return opt.Value, true
}

// IsEmpty reports whether the set carries no concrete tags and no unresolved
// params — the `error[∅]` set raised by an infallible callback bound into an
// `[errorset R]` combinator. A `T error[∅]` union is semantically just `T` and
// is normalized away during substitution.
func (t *ErrorSetType) IsEmpty() bool {
	return t == nil || (len(t.Tags) == 0 && len(t.Params) == 0)
}

func (t *ErrorSetType) HasTag(name string) bool {
	if t == nil {
		return false
	}
	for _, tag := range t.Tags {
		if tag == name {
			return true
		}
	}
	return false
}

func (t *ErrorSetType) HasQualifiedTag(setName string, tagName string) bool {
	return t.HasTag(QualifyErrorTag(setName, tagName))
}

func (t *ErrorSetType) TagCode(name string) (uint32, bool) {
	if t == nil {
		return 0, false
	}
	for i, tag := range t.Tags {
		if tag == name {
			return uint32(i + 1), true
		}
	}
	return 0, false
}

func (t *ErrorSetType) TagCodeFor(setName string, tagName string) (uint32, bool) {
	return t.TagCode(QualifyErrorTag(setName, tagName))
}

func (t *ErrorSetType) PayloadForTag(name string) []Type {
	if t == nil || t.Payloads == nil {
		return nil
	}
	return t.Payloads[name]
}

func (t *ErrorSetType) HasPayloads() bool {
	if t == nil {
		return false
	}
	for _, tag := range t.Tags {
		if len(t.PayloadForTag(tag)) != 0 {
			return true
		}
	}
	return false
}

func MatchErrorTag(dst *ErrorSetType, srcTag string) (string, bool) {
	if dst == nil {
		return "", false
	}
	if dst.HasTag(srcTag) {
		return srcTag, true
	}
	// A qualified tag names a particular error family. Falling back to its
	// leaf would allow an unrelated family with the same variant spelling.
	// Unqualified catch arms still use the unique-leaf lookup below.
	if strings.Contains(srcTag, ".") {
		return "", false
	}
	shortName := ErrorTagShortName(srcTag)
	match := ""
	for _, candidate := range dst.Tags {
		if ErrorTagShortName(candidate) != shortName {
			continue
		}
		if match != "" {
			return "", false
		}
		match = candidate
	}
	if match == "" {
		return "", false
	}
	return match, true
}

// MatchCatchArmTag is MatchErrorTag for a catch arm written inside NAMESPACE. An arm
// that spells a family without its module prefix (`SvcError.Stopped` inside
// `module Svc`) names the family of the nearest enclosing module that declares it, as
// a `raise` written there does.
func MatchCatchArmTag(dst *ErrorSetType, armTag string, namespace string) (string, bool) {
	if tag, ok := MatchErrorTag(dst, armTag); ok {
		return tag, true
	}
	if dst == nil || !strings.Contains(armTag, ".") {
		return "", false
	}
	for namespace != "" {
		if candidate := joinQualifiedName(namespace, armTag); dst.HasTag(candidate) {
			return candidate, true
		}
		dot := strings.LastIndexByte(namespace, '.')
		if dot < 0 {
			break
		}
		namespace = namespace[:dot]
	}
	return "", false
}

func ErrorSetAssignable(dst, src *ErrorSetType) bool {
	if dst == nil || src == nil {
		return dst == src
	}
	// Polymorphic error-set parameters are opaque: a source param is only
	// covered by the same-named param on the destination side. Concrete binding
	// happens via collectTypeBindings + substituteType before assignability is
	// ever checked, so params reaching here are genuinely unresolved. Concrete
	// source tags must match the destination's concrete component — an opaque
	// destination param never absorbs a concrete tag.
	for _, param := range src.Params {
		if !errorSetHasParam(dst, param) {
			return false
		}
	}
	for _, tag := range src.Tags {
		if _, ok := MatchErrorTag(dst, tag); !ok {
			return false
		}
	}
	return true
}

func errorSetHasParam(t *ErrorSetType, name string) bool {
	if t == nil {
		return false
	}
	for _, param := range t.Params {
		if param == name {
			return true
		}
	}
	return false
}

func IsBoolType(t Type) bool {
	b, ok := t.(*BuiltinType)
	return ok && b.Name == "bool"
}

func IsConstEnumType(t Type) (*ConstEnumType, bool) {
	ce, ok := t.(*ConstEnumType)
	return ce, ok
}

func ConstEnumStorageType(t Type) (Type, bool) {
	ce, ok := t.(*ConstEnumType)
	if !ok || ce == nil || ce.Storage == nil {
		return nil, false
	}
	return ce.Storage, true
}

func IsNumericType(t Type) bool {
	if _, _, ok := BitIntInfo(t); ok {
		return true
	}
	b, ok := t.(*BuiltinType)
	if !ok {
		return false
	}
	switch b.Name {
	case "char", "int", "i8", "i16", "i32", "i64", "isize", "u8", "u16", "u32", "u64", "usize", "uintptr", "f16", "f32", "f64":
		return true
	default:
		return false
	}
}

// isUnsignedIntegerType reports whether t is a plain unsigned integer builtin — the only valid
// target types for a plain-enum tag ordinal cast (`.u32()` etc.). Floats and signed integers are
// excluded because the tag range guarantee `[0, N-1]` is only meaningful for unsigned arithmetic.
func isUnsignedIntegerType(t Type) bool {
	b, ok := t.(*BuiltinType)
	if !ok {
		return false
	}
	switch b.Name {
	case "u8", "u16", "u32", "u64", "usize", "uintptr":
		return true
	default:
		return false
	}
}

func IsFloatType(t Type) bool {
	b, ok := t.(*BuiltinType)
	if !ok {
		return false
	}
	switch b.Name {
	case "f16", "f32", "f64":
		return true
	default:
		return false
	}
}

func IsIntegralType(t Type) bool {
	if _, _, ok := BitIntInfo(t); ok {
		return true
	}
	switch b := t.(type) {
	case *BuiltinType:
		switch b.Name {
		case "char", "int", "i8", "i16", "i32", "i64", "isize", "u8", "u16", "u32", "u64", "usize", "uintptr":
			return true
		default:
			return false
		}
	default:
		return false
	}
}

func IsIntegralStorageType(t Type) bool {
	return IsIntegralType(t)
}

func IsTypeParamType(t Type) (*TypeParamType, bool) {
	tp, ok := t.(*TypeParamType)
	return tp, ok
}

func IsRefType(t Type) (*RefType, bool) {
	r, ok := t.(*RefType)
	return r, ok
}
