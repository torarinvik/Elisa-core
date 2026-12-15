package ast

import "strings"

// The space keeps both the type and its constructor distinct from user identifiers.
// Keeping the source spelling lets diagnostics and formatting round-trip it.
const dynamicProtocolPrefix = "dyn "

func DynamicProtocolName(protocol string) string {
	return dynamicProtocolPrefix + protocol
}

func DynamicProtocol(name string) (string, bool) {
	return strings.CutPrefix(strings.TrimPrefix(name, "owned "), dynamicProtocolPrefix)
}
