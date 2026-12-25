package semantic

// genericInstanceVisitLimit bounds the instances of one struct that a walk follows. Only a
// struct whose fields name ever larger instances of it (`Grow[darray[T]]` in `Grow[T]`) has more.
const genericInstanceVisitLimit = 32

type instanceVisit int

const (
	instanceNew     instanceVisit = iota
	instanceKnown                 // the walk has been here
	instanceEndless               // its instances never repeat: the walk must answer without a look inside
)

// visitGenericInstance tells a walk over a type's fields what to do at a generic instance.
// Substituting type arguments makes a new object each time, so looking the object up in seen,
// as for other types, finds no struct that comes back to itself.
func visitGenericInstance(seen map[Type]bool, instance *GenericInstanceType) instanceVisit {
	others := 0
	for visited := range seen {
		other, ok := visited.(*GenericInstanceType)
		if !ok || other == instance || other.Base != instance.Base {
			continue
		}
		if sameTypeArguments(other.Args, instance.Args) {
			return instanceKnown
		}
		others++
	}
	if others >= genericInstanceVisitLimit {
		return instanceEndless
	}
	return instanceNew
}

// sameTypeArguments also tells regions apart, which SameType does not promise.
func sameTypeArguments(first, second []Type) bool {
	if len(first) != len(second) {
		return false
	}
	for i := range first {
		if first[i] == second[i] {
			continue
		}
		if first[i] == nil || second[i] == nil || !SameType(first[i], second[i]) || first[i].String() != second[i].String() {
			return false
		}
	}
	return true
}
