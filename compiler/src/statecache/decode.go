package statecache

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"reflect"
	"sync/atomic"
	"unsafe"
)

type decoder struct {
	registry    *Registry
	data        []byte
	at          int
	objects     []reflect.Value
	aliases     decodedAliasTable
	wideObjects map[int]wideObjectDescription
	depth       int
	budget      uint64
	strings     []string
	// rename, if set, gives each text of the state as this process is to see it.
	rename       func(string) (string, error)
	mapEntries   map[reflect.Type]decodedMapEntry
	sliceFill    map[reflect.Type]reflect.Value
	framed       bool
	sharedBudget *atomic.Uint64
	// ifaceWords caches, per (concrete, interface) type pair already checked assignable, the
	// interface's first word (itab or type), so a pointer-shaped value is stored without
	// reflect's per-assignment implements check.
	ifaceWords map[[2]reflect.Type]unsafe.Pointer
	// A direct cache avoids hashing common concrete/interface pairs. Type
	// IDs are validated against this decoder's fixed registry before lookup.
	// Collisions fall back to ifaceWords, retaining the same assignability check.
	ifaceWordCache [64]cachedInterfaceWord
}

type cachedInterfaceWord struct {
	id    uint64
	iface reflect.Type
	word  unsafe.Pointer
	typ   reflect.Type
}

func (r *Registry) Decode(data []byte) (any, error) {
	return r.DecodeWithLimit(data, decodeLimit(len(data)))
}

// decodeLimit bounds the memory for a state by the size of its file, so that a damaged file
// cannot ask for any amount, and a program that grows does not reach a fixed bound. An analysis
// takes about six times its file.
func decodeLimit(size int) uint64 {
	return max(4<<30, 16*uint64(size))
}

// DecodeWithLimit bounds container storage before allocating from a cache file.
func (r *Registry) DecodeWithLimit(data []byte, maxBytes uint64) (any, error) {
	return r.decode(data, maxBytes, nil)
}

// DecodeRenamed decodes like Decode and passes every distinct text through RENAME, whose error
// rejects the state. Byte slices keep their contents.
func (r *Registry) DecodeRenamed(data []byte, rename func(string) (string, error)) (any, error) {
	return r.decode(data, 4<<30, rename)
}

func (r *Registry) decode(data []byte, maxBytes uint64, rename func(string) (string, error)) (any, error) {
	if len(data) < 9+32+1+32 || !bytes.Equal(data[9:41], r.fingerprint[:]) {
		return nil, fmt.Errorf("state schema mismatch")
	}
	format := string(data[:9])
	if format != "ELISTATE3" && format != "ELISTATE4" && format != parallelChecksumFormat {
		return nil, fmt.Errorf("state schema mismatch")
	}
	payload := data[:len(data)-32]
	// The checksum runs beside decoding, which validates every reference and budget as it
	// goes, so a corrupt payload fails closed either way; the result is used only if it holds.
	checked := make(chan bool, 1)
	go func() {
		digest := stateChecksum(payload)
		checked <- bytes.Equal(digest[:], data[len(data)-32:])
	}()
	value, err := r.decodePayload(payload, data, maxBytes, rename)
	if !<-checked {
		return nil, fmt.Errorf("state checksum mismatch")
	}
	return value, err
}

func (r *Registry) decodePayload(payload, data []byte, maxBytes uint64, rename func(string) (string, error)) (any, error) {
	d := &decoder{registry: r, data: payload, at: 41, objects: []reflect.Value{{}}, budget: maxBytes, strings: []string{""}, rename: rename, framed: string(data[:9]) != "ELISTATE3"}
	id, err := d.uint()
	if err != nil {
		return nil, err
	}
	t, err := d.typ(id)
	if err != nil {
		return nil, err
	}
	if err := d.readObjects(); err != nil {
		return nil, err
	}
	if err := d.reserve(1, t.Size()); err != nil {
		return nil, err
	}
	v := reflect.New(t).Elem()
	if err := d.value(v); err != nil {
		return nil, err
	}
	if d.at != len(d.data) {
		return nil, fmt.Errorf("trailing state data")
	}
	return v.Interface(), nil
}
func (d *decoder) uint() (uint64, error) {
	if d.at < len(d.data) && d.data[d.at] < 0x80 {
		value := d.data[d.at]
		d.at++
		return uint64(value), nil
	}
	v, n := binary.Uvarint(d.data[d.at:])
	if n <= 0 {
		return 0, fmt.Errorf("truncated state integer")
	}
	d.at += n
	return v, nil
}
func (d *decoder) take(n uint64) ([]byte, error) {
	if n > uint64(len(d.data)-d.at) {
		return nil, fmt.Errorf("truncated state bytes")
	}
	v := d.data[d.at : d.at+int(n)]
	d.at += int(n)
	return v, nil
}
func (d *decoder) typ(id uint64) (reflect.Type, error) {
	if id == 0 || id > uint64(len(d.registry.types)) {
		return nil, fmt.Errorf("invalid state type ID")
	}
	return d.registry.types[id-1], nil
}
func (d *decoder) count() (int, error) {
	n, err := d.uint()
	if err != nil {
		return 0, err
	}
	if n > uint64(len(d.data)-d.at) {
		return 0, fmt.Errorf("state collection exceeds payload")
	}
	return int(n), nil
}
func (d *decoder) value(v reflect.Value) error {
	d.depth++
	if d.depth > 4096 {
		d.depth--
		return fmt.Errorf("state graph nesting exceeds limit")
	}
	err := d.valueAtDepth(v)
	d.depth--
	return err
}

func (d *decoder) valueAtDepth(v reflect.Value) error {
	kind := v.Kind()
	switch kind {
	case reflect.Interface:
		id, err := d.uint()
		if err != nil {
			return err
		}
		if id == 0 {
			return nil
		}
		// A populated entry was created only after validating the registry ID,
		// concrete type and interface assignment. Reuse all three for the common
		// pointer case while still validating each referenced object.
		entry := &d.ifaceWordCache[id%uint64(len(d.ifaceWordCache))]
		if entry.word != nil && entry.id == id && entry.iface == v.Type() {
			ref, err := d.uint()
			if err != nil {
				return err
			}
			if ref == 0 {
				v.Set(reflect.Zero(entry.typ))
				return nil
			}
			if ref >= uint64(len(d.objects)) || d.objects[ref].Type() != entry.typ {
				return fmt.Errorf("invalid state reference")
			}
			d.setInterface(v, d.objects[ref], entry.word, true, id)
			return nil
		}
		typ, err := d.typ(id)
		if err != nil {
			return err
		}
		t := v.Type()
		// A cached interface word also certifies assignability for this type pair.
		key := [2]reflect.Type{typ, t}
		word, cached := entry.word, false
		if word != nil && id == entry.id && t == entry.iface {
			cached = true
		} else {
			word, cached = d.ifaceWords[key]
			if cached {
				*entry = cachedInterfaceWord{id, t, word, typ}
			}
		}
		if !cached && !typ.AssignableTo(t) {
			return fmt.Errorf("state type %s does not implement %s", typ, t)
		}
		// Reference objects already own a stable typed value. Setting the
		// interface from that value preserves identity without allocating an
		// intermediate mutable pointer/map/slice header for every occurrence.
		switch typ.Kind() {
		case reflect.Pointer, reflect.Map, reflect.Slice:
			ref, err := d.uint()
			if err != nil {
				return err
			}
			if ref == 0 {
				v.Set(reflect.Zero(typ)) // a typed nil, not a nil interface
				return nil
			}
			if ref >= uint64(len(d.objects)) || d.objects[ref].Type() != typ {
				return fmt.Errorf("invalid state reference")
			}
			d.setInterface(v, d.objects[ref], word, cached, id)
			return nil
		}
		if err := d.reserve(1, typ.Size()); err != nil {
			return err
		}
		inner := reflect.New(typ).Elem()
		if err := d.value(inner); err != nil {
			return err
		}
		v.Set(inner)

	case reflect.Pointer, reflect.Map, reflect.Slice:
		id, err := d.uint()
		if err != nil {
			return err
		}
		if id == 0 {
			return nil
		}
		if id >= uint64(len(d.objects)) || d.objects[id].Type() != v.Type() {
			return fmt.Errorf("invalid state reference")
		}
		v.Set(d.objects[id])

	case reflect.Struct:
		n, err := d.count()
		if err != nil || n == 0 {
			return err
		}
		t := v.Type()
		if allowed := d.registry.fieldMasks[t]; allowed != 0 {
			return d.maskedStructFields(v, t, n, allowed)
		}
		allowed := d.registry.fields[t]
		// The encoder emits nonzero fields in increasing schema order. Walk
		// that same order once: omissions remain valid, while duplicates,
		// descending IDs and excluded/unknown fields are rejected without a
		// per-value map or repeatedly scanning the entire schema.
		next := 0
		for i := 0; i < n; i++ {
			field, err := d.uint()
			if err != nil {
				return err
			}
			for next < len(allowed) && uint64(allowed[next]) < field {
				next++
			}
			if next == len(allowed) || uint64(allowed[next]) != field {
				return fmt.Errorf("invalid state field for %s", t)
			}
			next++
			if err := d.value(d.registry.access(v, int(field))); err != nil {
				return fmt.Errorf("%s.%s: %w", t, t.Field(int(field)).Name, err)
			}
		}
	case reflect.Array:
		for i := 0; i < v.Len(); i++ {
			if err := d.value(v.Index(i)); err != nil {
				return err
			}
		}
	case reflect.String:
		s, err := d.stateString()
		if err != nil {
			return err
		}
		if v.CanAddr() && v.CanSet() {
			// All Go string types share the string header representation. The
			// typed store preserves the GC write barrier, including for named
			// string types, without reflect's repeated kind and flag checks.
			*(*string)(unsafe.Pointer(v.UnsafeAddr())) = s
		} else {
			v.SetString(s)
		}
	default:
		x, err := d.uint()
		if err != nil {
			return err
		}
		switch kind {
		case reflect.Bool:
			if x > 1 {
				return fmt.Errorf("invalid boolean")
			}
			v.SetBool(x != 0)
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			n := int64(x>>1) ^ -int64(x&1)
			if v.OverflowInt(n) {
				return fmt.Errorf("state integer overflow")
			}
			// A checked, addressable int has the same representation for named types.
			if kind == reflect.Int && v.CanAddr() && v.CanSet() {
				*(*int)(unsafe.Pointer(v.UnsafeAddr())) = int(n)
			} else {
				v.SetInt(n)
			}
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			// Every decoded unsigned value fits uint64, including named uint64
			// types. Preserve the checked reflect path for narrower types.
			if kind == reflect.Uint64 && v.CanAddr() && v.CanSet() {
				*(*uint64)(unsafe.Pointer(v.UnsafeAddr())) = x
				break
			}
			if v.OverflowUint(x) {
				return fmt.Errorf("state integer overflow")
			}
			v.SetUint(x)
		case reflect.Float32:
			if x > math.MaxUint32 {
				return fmt.Errorf("state float overflow")
			}
			v.SetFloat(float64(math.Float32frombits(uint32(x))))
		case reflect.Float64:
			v.SetFloat(math.Float64frombits(x))
		case reflect.Func, reflect.Chan, reflect.UnsafePointer, reflect.Uintptr:
			if x != 0 {
				return fmt.Errorf("process-local state is forbidden")
			}
		default:
			return fmt.Errorf("unsupported state type %s", v.Type())
		}
	}
	return nil
}

func (d *decoder) reserve(count uint64, size uintptr) error {
	if d.sharedBudget != nil {
		for {
			remaining := d.sharedBudget.Load()
			if size != 0 && count > remaining/uint64(size) {
				return fmt.Errorf("state allocation budget exceeded")
			}
			if d.sharedBudget.CompareAndSwap(remaining, remaining-count*uint64(size)) {
				return nil
			}
		}
	}
	if size != 0 && count > d.budget/uint64(size) {
		return fmt.Errorf("state allocation budget exceeded")
	}
	d.budget -= count * uint64(size)
	return nil
}

// stateString copies each distinct byte string once. Later references share its
// immutable bytes, never the input buffer. Both bytes and dictionary entries
// count against the caller's decode allocation budget.
func (d *decoder) stateString() (string, error) {
	code, err := d.uint()
	if err != nil {
		return "", err
	}
	if d.framed {
		if code >= uint64(len(d.strings)) {
			return "", fmt.Errorf("invalid state string ID")
		}
		return d.strings[code], nil
	}
	if code == 0 {
		return "", nil
	}
	if code&1 == 0 {
		id := code >> 1
		if id >= uint64(len(d.strings)) {
			return "", fmt.Errorf("invalid state string ID")
		}
		return d.strings[id], nil
	}
	n := code >> 1
	if n == 0 {
		return "", fmt.Errorf("empty state string literal")
	}
	b, err := d.take(n)
	if err != nil {
		return "", err
	}
	if err := d.reserve(n, 1); err != nil {
		return "", err
	}
	if err := d.reserve(1, reflect.TypeFor[string]().Size()); err != nil {
		return "", err
	}
	s := string(b)
	if d.rename != nil {
		if s, err = d.rename(s); err != nil {
			return "", err
		}
	}
	d.strings = append(d.strings, s)
	return s, nil
}

// setInterface stores x, a pointer or map value already checked assignable to v's interface
// type, into v. The interface's words are (itab or type, data pointer); for pointer-shaped
// x the data word is x itself.
func (d *decoder) setInterface(v, x reflect.Value, word unsafe.Pointer, cached bool, id uint64) {
	if !cached {
		key := [2]reflect.Type{x.Type(), v.Type()}
		if !v.CanAddr() || (x.Kind() != reflect.Pointer && x.Kind() != reflect.Map) {
			v.Set(x)
			return
		}
		proto := reflect.New(v.Type()).Elem()
		proto.Set(x)
		word = (*[2]unsafe.Pointer)(proto.Addr().UnsafePointer())[0]
		if d.ifaceWords == nil {
			d.ifaceWords = map[[2]reflect.Type]unsafe.Pointer{}
		}
		d.ifaceWords[key] = word
		d.ifaceWordCache[id%uint64(len(d.ifaceWordCache))] = cachedInterfaceWord{id, v.Type(), word, x.Type()}
	}
	if !v.CanAddr() {
		v.Set(x)
		return
	}
	slot := (*[2]unsafe.Pointer)(unsafe.Pointer(v.UnsafeAddr()))
	slot[0], slot[1] = word, x.UnsafePointer()
}

// Small schemas can check membership and wire order in a single mask.
// Clearing fields through the current ID rejects duplicates and descending IDs.
func (d *decoder) maskedStructFields(v reflect.Value, t reflect.Type, n int, allowed uint64) error {
	for i := 0; i < n; i++ {
		field, err := d.uint()
		if err != nil {
			return err
		}
		bit := uint64(1) << field
		if allowed&bit == 0 {
			return fmt.Errorf("invalid state field for %s", t)
		}
		allowed &^= bit | (bit - 1)
		if err := d.value(d.registry.access(v, int(field))); err != nil {
			return fmt.Errorf("%s.%s: %w", t, t.Field(int(field)).Name, err)
		}
	}
	return nil
}
