package graphalgo

import "sort"

// WorkUnits splits dependency components into schedulable chunks while making
// every chunk of a caller's component wait for every chunk of each dependency component. The
// chunks of one component share one dependency slice.
func WorkUnits(deps [][]int, bodyWeights []int, components [][]int, chunk int) (units [][]int, unitOf, componentOf []int, componentUnits map[int][]int, unitDeps [][]int, weights []int) {
	for component, members := range components {
		for start := 0; start < len(members); start += chunk {
			units = append(units, members[start:min(start+chunk, len(members))])
			componentOf = append(componentOf, component)
		}
	}
	unitOf = make([]int, len(deps))
	componentUnits = make(map[int][]int)
	for unit, members := range units {
		for _, body := range members {
			unitOf[body] = unit
		}
		componentUnits[componentOf[unit]] = append(componentUnits[componentOf[unit]], unit)
	}
	weights = make([]int, len(units))
	for unit, members := range units {
		for _, body := range members {
			weights[unit] += bodyWeights[body] + 50
		}
	}
	unitDeps = make([][]int, len(units))
	seen := make([]int, len(units))
	for component, members := range components {
		// The chunks of a component read each other's bodies and follow the calls in them, so
		// each chunk depends on every outside callee of the whole component, not only its own.
		generation := component + 1
		var outside []int
		for _, body := range members {
			for _, dependency := range deps[body] {
				other := componentOf[unitOf[dependency]]
				if other == component || seen[componentUnits[other][0]] == generation {
					continue
				}
				seen[componentUnits[other][0]] = generation
				outside = append(outside, componentUnits[other]...)
			}
		}
		sort.Ints(outside)
		for _, unit := range componentUnits[component] {
			unitDeps[unit] = outside
		}
	}
	return
}
