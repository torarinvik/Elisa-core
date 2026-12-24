package semantic

import (
	"elisacore/src/ast"
	"fmt"
	"sort"
	"strings"
)

// An edited body can change what the declaration phase says about functions whose own header
// stays as it was: the hidden region parameters inferred from a body, the parameters it stores
// through, the stores it builds in, and the same for its callers. Such a function is declared
// again as one with a new header is: the old declaration goes, the new one takes its place, and
// whoever mentions the name is analyzed again.

// declarationsToRepeat lists those functions by qualified name, with the scratch phase that
// found them. It is the error that ends the first attempt at an update.
type declarationsToRepeat struct {
	names   map[string]bool
	reason  string // the first difference, for the case that a full analysis has to follow
	scratch *ast.File
	pre     *preBodyState
	stats   RetainedUpdateStats // of the first attempt
}

func (d *declarationsToRepeat) Error() string { return d.reason }

// declaredDifferently compares the declaration results of every function that both programs
// have and that the update does not replace already. It returns nil when all agree.
func declaredDifferently(old, current *preBodyState, replaced map[string]bool) *declarationsToRepeat {
	if old == nil || current == nil {
		return nil
	}
	var different []string
	for key, now := range current.fingerprint {
		before, known := old.fingerprint[key]
		if known && !replaced[key] && (before != now || old.classification[key] != current.classification[key]) {
			different = append(different, key)
		}
	}
	if len(different) == 0 {
		return nil
	}
	sort.Strings(different)
	first := different[0]
	difference := firstFieldDifference(old.fingerprint[first], current.fingerprint[first])
	if difference == "" {
		difference = " (" + old.classification[first] + " -> " + current.classification[first] + ")"
	}
	repeat := &declarationsToRepeat{names: map[string]bool{}, pre: current}
	repeat.reason = fmt.Sprintf("declaration results of %s changed%s, %d in all", first, difference, len(different))
	for _, key := range different {
		namespace, name, _ := cutLast(key, "::")
		name, _, _ = cutLast(name, "#")
		repeat.names[joinQualifiedName(namespace, name)] = true
	}
	return repeat
}

// cutLast is strings.Cut at the last separator.
func cutLast(text, separator string) (before, after string, found bool) {
	if at := strings.LastIndex(text, separator); at >= 0 {
		return text[:at], text[at+len(separator):], true
	}
	return text, "", false
}
