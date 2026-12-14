package semantic

import (
	"bytes"
	"strconv"
	"sync"

	"elisacore/src/ast"
)

type TypeID uint64

var canonicalTypeIDRegistry = struct {
	mu   sync.RWMutex
	next TypeID
	ids  map[string]TypeID
}{
	next: 1,
	ids:  map[string]TypeID{},
}

func CanonicalTypeID(t Type) TypeID {
	id, _ := TryCanonicalTypeID(t)
	return id
}

func TryCanonicalTypeID(t Type) (TypeID, bool) {
	var storage [128]byte
	b := *bytes.NewBuffer(storage[:0])
	if !writeTypeIDKeyPooled(&b, t) {
		return 0, false
	}
	key := b.Bytes()
	// Map lookup may borrow these bytes; insertion below makes an owned string.
	canonicalTypeIDRegistry.mu.RLock()
	id, ok := canonicalTypeIDRegistry.ids[string(key)]
	canonicalTypeIDRegistry.mu.RUnlock()
	if ok {
		return id, true
	}
	canonicalTypeIDRegistry.mu.Lock()
	defer canonicalTypeIDRegistry.mu.Unlock()
	if id, ok := canonicalTypeIDRegistry.ids[string(key)]; ok {
		return id, true
	}
	id = canonicalTypeIDRegistry.next
	canonicalTypeIDRegistry.next++
	canonicalTypeIDRegistry.ids[string(key)] = id
	return id, true
}

func canonicalTypeIDKey(t Type) (string, bool) {
	// Most keys fit without allocating a buffer; String still copies the result.
	var storage [128]byte
	b := *bytes.NewBuffer(storage[:0])
	if !writeTypeIDKeyPooled(&b, t) {
		return "", false
	}
	return b.String(), true
}

func writeTypeIDKeyPooled(b *bytes.Buffer, t Type) bool {
	active := typeIDActivePool.Get().(*typeIDActive)
	defer func() {
		// pop clears every used slot, including unsuccessful encoding. Do not
		// retain unusually deep backing arrays in the shared scratch pool.
		if cap(active.frames) <= maxTypeIDPooledFrames {
			typeIDActivePool.Put(active)
		}
	}()
	nextCycleID := 1
	return appendTypeIDKey(b, t, active, &nextCycleID)
}

const maxTypeIDPooledFrames = 64

var typeIDActivePool = sync.Pool{New: func() any { return &typeIDActive{frames: make([]typeIDActiveFrame, 0, 16)} }}

// typeIDActive tracks the current path; meeting a type on that path is a cycle.
// Each invocation rebuilds the current structural key; only active-frame storage
// is reused across calls, with source-type references cleared on pop.
type typeIDActive struct {
	frames []typeIDActiveFrame
}

type typeIDActiveFrame struct {
	t  Type
	id int
}

func (s *typeIDActive) lookup(t Type) (int, bool) {
	for i := len(s.frames) - 1; i >= 0; i-- {
		if s.frames[i].t == t {
			return s.frames[i].id, true
		}
	}
	return 0, false
}

func (s *typeIDActive) push(t Type, id int) {
	s.frames = append(s.frames, typeIDActiveFrame{t: t, id: id})
}

func (s *typeIDActive) pop() {
	index := len(s.frames) - 1
	s.frames[index] = typeIDActiveFrame{}
	s.frames = s.frames[:index]
}

func appendTypeIDKey(b *bytes.Buffer, t Type, active *typeIDActive, nextCycleID *int) bool {
	if t == nil {
		appendKeyTag(b, "nil")
		return true
	}
	if id, ok := active.lookup(t); ok {
		appendKeyTag(b, "cycle")
		appendKeyInt(b, id)
		return true
	}
	active.push(t, *nextCycleID)
	appendKeyTag(b, "node")
	appendKeyInt(b, *nextCycleID)
	*nextCycleID++
	defer active.pop()
	switch tt := t.(type) {
	case *InvalidType:
		appendKeyTag(b, "invalid")
	case *NeverType:
		appendKeyTag(b, "never")
	case *NullType:
		appendKeyTag(b, "null")
	case *BuiltinType:
		appendKeyTag(b, "builtin")
		appendKeyString(b, tt.Name)
	case *IDType:
		appendKeyTag(b, "id")
		if !appendTypeIDKey(b, tt.Tag, active, nextCycleID) || !appendTypeIDKey(b, tt.Storage, active, nextCycleID) {
			return false
		}
	case *AddressSpaceType:
		appendKeyTag(b, "addrspace")
		appendKeyString(b, tt.Space)
		if !appendTypeIDKey(b, tt.Elem, active, nextCycleID) || !appendTypeIDKey(b, tt.Storage, active, nextCycleID) {
			return false
		}
	case *TypeParamType:
		appendKeyTag(b, "typeparam")
		appendKeyString(b, tt.Name)
	case *ConstParamType:
		appendKeyTag(b, "constparam")
		appendKeyString(b, tt.Name)
		if !appendTypeIDKey(b, tt.ValueType, active, nextCycleID) {
			return false
		}
	case *ConstValueType:
		appendKeyTag(b, "constvalue")
		appendKeyInt(b, int(tt.Value.Kind))
		appendKeyInt64(b, tt.Value.Int)
		appendKeyString(b, tt.Value.String)
		appendKeyBool(b, tt.Value.Bool)
	case *StructStateCaseType:
		appendKeyTag(b, "structstatecase")
		appendKeyString(b, tt.StructName)
		appendKeyString(b, tt.Case)
		appendKeyBool(b, tt.Unknown)
	case *StructStateSetType:
		appendKeyTag(b, "structstateset")
		appendKeyString(b, tt.StructName)
		appendKeyStringSlice(b, tt.Cases)
		appendKeyBool(b, tt.Unknown)
	case *RefStorageValueType:
		appendKeyTag(b, "refstoragevalue")
		appendKeyInt(b, int(tt.Storage))
	case *RegionParamType:
		appendKeyTag(b, "regionparam")
		appendKeyString(b, tt.Name)
	case *RegionValueType:
		appendKeyTag(b, "regionvalue")
		appendKeyString(b, tt.Name)
	case *ErrorSetType:
		appendKeyTag(b, "errorset")
		appendKeyStringSlice(b, tt.Tags)
		appendKeyStringSlice(b, tt.Params)
	case *ErrorUnionType:
		appendKeyTag(b, "errorunion")
		if !appendTypeIDKey(b, tt.Value, active, nextCycleID) || !appendTypeIDKey(b, tt.Errors, active, nextCycleID) {
			return false
		}
	case *OptionalType:
		appendKeyTag(b, "optional")
		if !appendTypeIDKey(b, tt.Value, active, nextCycleID) {
			return false
		}
	case *TupleType:
		appendKeyTag(b, "tuple")
		appendKeyLen(b, len(tt.Fields))
		for _, field := range tt.Fields {
			if !appendTypeIDKey(b, field.Type, active, nextCycleID) {
				return false
			}
		}
	case *ConstEnumType:
		appendKeyTag(b, "constenum")
		appendKeyString(b, tt.Name)
	case *RefType:
		appendKeyTag(b, "ref")
		appendKeyBool(b, tt.Mutable)
		appendKeyInt(b, int(tt.State))
		appendKeyInt(b, int(tt.Storage))
		appendKeyString(b, tt.Region)
		if !appendTypeIDKey(b, tt.Elem, active, nextCycleID) {
			return false
		}
	case *ArrayType:
		appendKeyTag(b, "array")
		appendKeyBool(b, tt.HasConstSize)
		appendKeyInt64(b, tt.ConstSize)
		appendKeyString(b, tt.Size)
		appendKeyString(b, tt.ConstParam)
		if !appendTypeIDKey(b, tt.Elem, active, nextCycleID) {
			return false
		}
	case *DArrayType:
		appendKeyTag(b, "darray")
		if !appendTypeIDKey(b, tt.Elem, active, nextCycleID) || !appendShapeIDKey(b, tt.Shape) {
			return false
		}
	case *ViewType:
		if tt.Mutable {
			appendKeyTag(b, "mutable-darrayview")
		} else {
			appendKeyTag(b, "darrayview")
		}
		if !appendTypeIDKey(b, tt.Elem, active, nextCycleID) {
			return false
		}
	case *StoreRowsViewType:
		if tt == nil || tt.Store == nil {
			return false
		}
		appendKeyTag(b, "storerows")
		if !appendTypeIDKey(b, tt.Store, active, nextCycleID) {
			return false
		}
	case *StoreRowViewType:
		if tt == nil || tt.Store == nil {
			return false
		}
		appendKeyTag(b, "storerow")
		if !appendTypeIDKey(b, tt.Store, active, nextCycleID) {
			return false
		}
	case *CStrType:
		appendKeyTag(b, "cstr")
		if !appendShapeIDKey(b, tt.Shape) {
			return false
		}
	case *DictType:
		appendKeyTag(b, "dict")
		if !appendTypeIDKey(b, tt.Key, active, nextCycleID) || !appendTypeIDKey(b, tt.Value, active, nextCycleID) {
			return false
		}
	case *SetType:
		appendKeyTag(b, "set")
		if !appendTypeIDKey(b, tt.Elem, active, nextCycleID) {
			return false
		}
	case *DictEntryType:
		appendKeyTag(b, "dictentry")
		appendKeyBool(b, tt.Mutable)
		if !appendTypeIDKey(b, tt.Dict, active, nextCycleID) {
			return false
		}
	case *SViewType:
		appendKeyTag(b, "sview")
	case *PackedEnumStoreType:
		appendKeyTag(b, "packedstore")
		appendKeyString(b, tt.Name)
		if !appendTypeIDKey(b, tt.State, active, nextCycleID) {
			return false
		}
	case *PackedVariantViewType:
		if tt == nil || tt.Enum == nil || tt.Variant == nil {
			return false
		}
		appendKeyTag(b, "packedview")
		if !appendTypeIDKey(b, tt.Enum, active, nextCycleID) {
			return false
		}
		appendKeyString(b, tt.Variant.Name)
	case *EnumType:
		appendKeyTag(b, "enum")
		appendKeyString(b, tt.Name)
	case *StructType:
		appendKeyTag(b, "struct")
		appendKeyString(b, tt.Name)
	case *OpaqueType:
		appendKeyTag(b, "opaque")
		appendKeyString(b, tt.Name)
	case *GenericInstanceType:
		appendKeyTag(b, "genericinstance")
		appendKeyString(b, tt.Name)
		if !appendTypeIDKey(b, tt.Base, active, nextCycleID) || !appendTypeSliceIDKey(b, tt.Args, active, nextCycleID) {
			return false
		}
	case *AggregateStateType:
		appendKeyTag(b, "aggregatestate")
		appendKeyRefStateSlice(b, aggregateStateStates(tt))
		if !appendTypeIDKey(b, tt.Base, active, nextCycleID) {
			return false
		}
	case *FuncType:
		appendKeyTag(b, "func")
		appendKeyBool(b, tt.Variadic)
		appendKeyInt(b, funcTypeExplicitParamCount(tt))
		appendKeyStringSlice(b, tt.ExplicitParamNames)
		appendKeyStringSlice(b, tt.ImplicitParamNames)
		appendGenericParamSlice(b, tt.GenericParams)
		appendKeyStringSlice(b, tt.TypeParams)
		appendKeyStringSlice(b, tt.RegionParams)
		appendKeyStringSlice(b, tt.InferredRegionParams)
		appendKeyString(b, tt.ReturnRegion)
		appendKeyStringSlice(b, tt.PermissionParams)
		appendKeyStringSlice(b, tt.UsedPermissionParams)
		appendKeyStringSlice(b, tt.Permissions)
		appendKeyStringSlice(b, tt.ShapeParams)
		appendKeyStringSlice(b, tt.FreshReturnShapeParams)
		if !appendTypeSliceIDKey(b, tt.Params, active, nextCycleID) || !appendTypeIDKey(b, tt.Return, active, nextCycleID) {
			return false
		}
	default:
		return false
	}
	return true
}

func appendShapeIDKey(b *bytes.Buffer, shape Shape) bool {
	if shape == nil {
		appendKeyTag(b, "shape:nil")
		return true
	}
	switch ss := shape.(type) {
	case *ShapeParam:
		appendKeyTag(b, "shape:param")
		appendKeyString(b, ss.Name)
	case *NamedShape:
		appendKeyTag(b, "shape:named")
		appendKeyString(b, ss.Name)
	case *WildcardShape:
		appendKeyTag(b, "shape:wildcard")
	case *FreshShape:
		appendKeyTag(b, "shape:fresh")
		appendKeyString(b, ss.Scope)
		appendKeyInt(b, ss.ID)
		appendKeyString(b, ss.Label)
		appendKeyString(b, ss.Origin)
	default:
		return false
	}
	return true
}

func appendTypeSliceIDKey(b *bytes.Buffer, types []Type, active *typeIDActive, nextCycleID *int) bool {
	appendKeyLen(b, len(types))
	for _, typ := range types {
		if !appendTypeIDKey(b, typ, active, nextCycleID) {
			return false
		}
	}
	return true
}

func appendGenericParamSlice(b *bytes.Buffer, params []ast.GenericParam) {
	appendKeyLen(b, len(params))
	for _, param := range params {
		appendKeyInt(b, int(param.Kind))
		appendKeyString(b, param.Name)
		appendKeyString(b, param.InterfaceBound)
		appendKeyString(b, param.StateOwner)
		appendKeyStringSlice(b, param.StateCases)
	}
}

func appendKeyStringSlice(b *bytes.Buffer, values []string) {
	appendKeyLen(b, len(values))
	for _, value := range values {
		appendKeyString(b, value)
	}
}

func appendKeyRefStateSlice(b *bytes.Buffer, values []RefState) {
	appendKeyLen(b, len(values))
	for _, value := range values {
		appendKeyInt(b, int(value))
	}
}

func appendKeyTag(b *bytes.Buffer, tag string) {
	b.WriteString(tag)
	b.WriteByte('|')
}

func appendKeyString(b *bytes.Buffer, value string) {
	b.Write(strconv.AppendInt(b.AvailableBuffer(), int64(len(value)), 10))
	b.WriteByte(':')
	b.WriteString(value)
	b.WriteByte('|')
}

func appendKeyBool(b *bytes.Buffer, value bool) {
	if value {
		b.WriteByte('1')
	} else {
		b.WriteByte('0')
	}
	b.WriteByte('|')
}

func appendKeyLen(b *bytes.Buffer, value int) {
	b.Write(strconv.AppendInt(b.AvailableBuffer(), int64(value), 10))
	b.WriteByte('#')
}

func appendKeyInt(b *bytes.Buffer, value int) {
	b.Write(strconv.AppendInt(b.AvailableBuffer(), int64(value), 10))
	b.WriteByte('|')
}

func appendKeyInt64(b *bytes.Buffer, value int64) {
	b.Write(strconv.AppendInt(b.AvailableBuffer(), value, 10))
	b.WriteByte('|')
}

var typeIDKeyBufferPool = sync.Pool{New: func() any { return new(bytes.Buffer) }}

// sameTypeByCanonicalKey decides SameType from canonical keys built in pooled
// buffers, without materializing either key as a string. When `a` has a key,
// identical types are the same; when `b` also has one, the keys decide. Otherwise
// decided is false and the structural comparison runs.
func sameTypeByCanonicalKey(a, b Type) (same, decided bool) {
	left := typeIDKeyBufferPool.Get().(*bytes.Buffer)
	defer func() {
		left.Reset()
		typeIDKeyBufferPool.Put(left)
	}()
	if !appendCanonicalTypeIDKey(left, a) {
		return false, false
	}
	if a == b {
		return true, true
	}
	right := typeIDKeyBufferPool.Get().(*bytes.Buffer)
	defer func() {
		right.Reset()
		typeIDKeyBufferPool.Put(right)
	}()
	if !appendCanonicalTypeIDKey(right, b) {
		return false, false
	}
	return bytes.Equal(left.Bytes(), right.Bytes()), true
}

func appendCanonicalTypeIDKey(b *bytes.Buffer, t Type) bool {
	active := typeIDActivePool.Get().(*typeIDActive)
	defer func() {
		if cap(active.frames) <= maxTypeIDPooledFrames {
			typeIDActivePool.Put(active)
		}
	}()
	nextCycleID := 1
	return appendTypeIDKey(b, t, active, &nextCycleID)
}
