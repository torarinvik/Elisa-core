package llvm

/*
#include <stdlib.h>
*/
import "C"

import "unsafe"

// GoStringN copies length bytes of a C string.
func GoStringN(text *Char, length Int) string { return C.GoStringN(text, length) }

// GoBytes copies length bytes from C memory.
func GoBytes(pointer unsafe.Pointer, length Int) []byte { return C.GoBytes(pointer, length) }
