package routing

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// indexRange is one parsed selector token such as "0", "0-1" or "!1".
type indexRange struct {
	from   int
	to     int
	negate bool
}

var indexRangePattern = regexp.MustCompile(`^(-?\d+)(?:-(-?\d+))?$`)

// parseIndexRanges parses the documented selector grammar: N, N-M, !N and
// comma separated combinations.
func parseIndexRanges(spec string) ([]indexRange, error) {
	parts := strings.Split(spec, ",")
	ranges := make([]indexRange, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("selector %q contains an empty segment", spec)
		}
		negate := false
		if strings.HasPrefix(part, "!") {
			negate = true
			part = strings.TrimSpace(part[1:])
		}
		match := indexRangePattern.FindStringSubmatch(part)
		if match == nil {
			return nil, fmt.Errorf("selector segment %q is not N, N-M or !N", part)
		}
		from, err := strconv.Atoi(match[1])
		if err != nil {
			return nil, fmt.Errorf("selector segment %q has an invalid number: %v", part, err)
		}
		to := from
		if match[2] != "" {
			to, err = strconv.Atoi(match[2])
			if err != nil {
				return nil, fmt.Errorf("selector segment %q has an invalid number: %v", part, err)
			}
		}
		if from > to {
			return nil, fmt.Errorf("selector segment %q has a descending range", part)
		}
		ranges = append(ranges, indexRange{from: from, to: to, negate: negate})
	}
	return ranges, nil
}

// parseGroupIDSpec expands a group_id selector into the selected profile source
// indices. Source indices are numbered from the profile source order; base
// static nodes are -1. A selector without an inclusion segment starts from all
// source indices.
func parseGroupIDSpec(spec string, sourceCount int) (map[int]bool, error) {
	ranges, err := parseIndexRanges(spec)
	if err != nil {
		return nil, fmt.Errorf("group_id: %w", err)
	}
	allowed := func(index int) bool { return index >= -1 && index < sourceCount }
	hasInclude := false
	for _, r := range ranges {
		if !r.negate {
			hasInclude = true
		}
	}
	selected := map[int]bool{}
	if hasInclude {
		for _, r := range ranges {
			if r.negate {
				continue
			}
			for index := r.from; index <= r.to; index++ {
				if !allowed(index) {
					return nil, fmt.Errorf("group_id %q selects out-of-range group %d", spec, index)
				}
				selected[index] = true
			}
		}
	} else {
		for index := 0; index < sourceCount; index++ {
			selected[index] = true
		}
	}
	for _, r := range ranges {
		if !r.negate {
			continue
		}
		for index := r.from; index <= r.to; index++ {
			if !allowed(index) {
				return nil, fmt.Errorf("group_id %q excludes out-of-range group %d", spec, index)
			}
			delete(selected, index)
		}
	}
	return selected, nil
}

// parseInsertGroupIDSpec expands an insert_group_id selector. Insert nodes are
// numbered negatively: insert group N selects base static group -(N+1). The
// SubFusion base has exactly one static segment (-1), so only N=0 is valid.
func parseInsertGroupIDSpec(spec string) (map[int]bool, error) {
	ranges, err := parseIndexRanges(spec)
	if err != nil {
		return nil, fmt.Errorf("insert_group_id: %w", err)
	}
	hasInclude := false
	for _, r := range ranges {
		if !r.negate {
			hasInclude = true
		}
	}
	selected := map[int]bool{}
	if !hasInclude {
		// Only insert group 0 (base static nodes, numbered -1) exists today.
		selected[-1] = true
	}
	insertIndex := func(index int) (int, error) {
		if index < 0 {
			return 0, fmt.Errorf("insert_group_id %q must use non-negative insert groups", spec)
		}
		target := -(index + 1)
		if target != -1 {
			return 0, fmt.Errorf("insert_group_id %q selects insert group %d, but only the base static group (insert group 0) exists", spec, index)
		}
		return target, nil
	}
	for _, r := range ranges {
		if r.negate {
			continue
		}
		for index := r.from; index <= r.to; index++ {
			target, err := insertIndex(index)
			if err != nil {
				return nil, err
			}
			selected[target] = true
		}
	}
	for _, r := range ranges {
		if !r.negate {
			continue
		}
		for index := r.from; index <= r.to; index++ {
			target, err := insertIndex(index)
			if err != nil {
				return nil, err
			}
			delete(selected, target)
		}
	}
	return selected, nil
}

// parsePortSpec expands a port selector (N, N-M, !N, comma separated) into the
// matched port set.
func parsePortSpec(spec string) (map[int]bool, error) {
	ranges, err := parseIndexRanges(spec)
	if err != nil {
		return nil, fmt.Errorf("port: %w", err)
	}
	const (
		minPort = 0
		maxPort = 65535
	)
	selected := map[int]bool{}
	hasInclude := false
	for _, r := range ranges {
		if r.negate {
			continue
		}
		hasInclude = true
		if r.from < minPort || r.to > maxPort {
			return nil, fmt.Errorf("port %q is outside 0..65535", spec)
		}
		for port := r.from; port <= r.to; port++ {
			selected[port] = true
		}
	}
	if !hasInclude {
		for port := minPort; port <= maxPort; port++ {
			selected[port] = true
		}
	}
	for _, r := range ranges {
		if !r.negate {
			continue
		}
		if r.from < minPort || r.to > maxPort {
			return nil, fmt.Errorf("port %q is outside 0..65535", spec)
		}
		for port := r.from; port <= r.to; port++ {
			delete(selected, port)
		}
	}
	return selected, nil
}

// nodePort reads the port of one proxy mapping in the weakly typed way mihomo
// accepts it.
func nodePort(raw map[string]any) (int, bool) {
	value, ok := raw["port"]
	if !ok {
		return 0, false
	}
	switch v := value.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case uint64:
		return int(v), true
	case float64:
		if v != float64(int(v)) {
			return 0, false
		}
		return int(v), true
	case string:
		port, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return 0, false
		}
		return port, true
	}
	return 0, false
}

// asString reads one weakly typed string mapping value.
func asString(value any) string {
	text, _ := value.(string)
	return text
}
