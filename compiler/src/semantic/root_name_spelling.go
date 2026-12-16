package semantic

import "strings"

// A name is normally looked up innermost first: locals, then the enclosing
// modules, then the top level. The root spelling of a declaration is its full
// name behind a leading dot (`.STEP`, shown as `::STEP`). It skips the first two
// and names the declaration alone. No source text produces it: the compiler uses
// it where it moves an expression into a scope that hides a name it reads.
const rootNamePrefix = "."

// RootSpelling returns the root spelling of the full name of a declaration.
func RootSpelling(fullName string) string {
	return rootNamePrefix + fullName
}

// CutRootSpelling returns the full name behind a root spelling, and whether name
// is one. Any other name comes back as it is.
func CutRootSpelling(name string) (fullName string, isRoot bool) {
	return strings.CutPrefix(name, rootNamePrefix)
}
