package formula

import (
	"fmt"
	"sort"
)

// Plan returns a deterministic evaluation order for formula fields so that a
// formula is evaluated only after every formula field it references.
//
// formulas maps field logical IDs to formula expressions. Dependencies on
// fields that are not formulas are ignored: those values are supplied directly
// by the caller. A dependency cycle (including a field referencing itself) is
// reported as an error.
func Plan(formulas map[string]string) ([]string, error) {
	children := make(map[string][]string, len(formulas))
	indegree := make(map[string]int, len(formulas))

	for logicalID, expr := range formulas {
		node, err := NewParser(expr).Parse()
		if err != nil {
			return nil, fmt.Errorf("formula %q: %w", logicalID, err)
		}
		seen := make(map[string]struct{})
		for _, ref := range CollectFieldRefs(node) {
			if ref == logicalID {
				return nil, fmt.Errorf("formula %q references itself", logicalID)
			}
			if _, ok := formulas[ref]; !ok {
				continue
			}
			if _, dup := seen[ref]; dup {
				continue
			}
			seen[ref] = struct{}{}
			children[ref] = append(children[ref], logicalID)
			indegree[logicalID]++
		}
	}

	ready := make([]string, 0, len(formulas))
	for logicalID := range formulas {
		if indegree[logicalID] == 0 {
			ready = append(ready, logicalID)
		}
	}
	sort.Strings(ready)

	order := make([]string, 0, len(formulas))
	for len(ready) > 0 {
		current := ready[0]
		ready = ready[1:]
		order = append(order, current)

		for _, child := range children[current] {
			indegree[child]--
			if indegree[child] == 0 {
				ready = append(ready, child)
			}
		}
		sort.Strings(ready)
	}

	if len(order) != len(formulas) {
		cyclic := make([]string, 0)
		for logicalID := range formulas {
			if indegree[logicalID] > 0 {
				cyclic = append(cyclic, logicalID)
			}
		}
		sort.Strings(cyclic)
		return nil, fmt.Errorf("formula dependency cycle: %v", cyclic)
	}
	return order, nil
}
