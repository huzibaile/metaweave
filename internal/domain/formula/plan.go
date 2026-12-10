package formula

import (
	"fmt"
	"sort"
)

// Plan 返回公式字段的确定性求值顺序，使每个公式仅在
// 其所引用的所有公式字段求值之后才求值。
//
// formulas 将字段逻辑 ID 映射到公式表达式。
// 对非公式字段的依赖会被忽略：
// 这些值由调用方直接提供。
// 依赖环（包括字段引用自身）会被报告为错误。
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
