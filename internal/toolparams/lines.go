package toolparams

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"strconv"
	"strings"
)

// Legacy ranges count both endpoints, starting at line one.
func legacyRange(params map[string]any) (map[string]any, error) {
	p, err := rename(params, []alias{{"from_line", "start_line"}, {"to_line", "end_line"}}, nil)
	if err != nil {
		return nil, err
	}
	start, hasStart, err := OptionalInt(p, "start_line")
	if err != nil {
		return nil, err
	}
	end, hasEnd, err := OptionalInt(p, "end_line")
	if err != nil {
		return nil, err
	}
	if !hasStart {
		start = 1
	}
	if start < 1 {
		return nil, fmt.Errorf("invalid start_line %d: must be >= 1", start)
	}
	if hasEnd && end < start {
		return nil, fmt.Errorf("invalid end_line %d: must be >= start_line (%d)", end, start)
	}
	if p["offset"] != nil || p["limit"] != nil {
		return nil, fmt.Errorf("cannot combine start_line/end_line with offset/limit")
	}
	out := maps.Clone(p)
	delete(out, "start_line")
	delete(out, "end_line")
	if hasStart {
		out["offset"] = start
	}
	if hasEnd {
		out["limit"] = end - start + 1
	}
	return out, nil
}

func OptionalInt(params map[string]any, key string) (int, bool, error) {
	raw, exists := params[key]
	if !exists || raw == nil {
		return 0, false, nil
	}
	if s, ok := raw.(string); ok && strings.TrimSpace(s) == "" {
		return 0, false, nil
	}
	val, err := parseStrictInt(raw)
	if err != nil {
		return 0, false, fmt.Errorf("invalid %s: must be an integer", key)
	}
	return val, true, nil
}

func parseStrictInt(raw any) (int, error) {
	maxInt := int64(^uint(0) >> 1)
	minInt := -maxInt - 1
	checkRange := func(n int64) (int, error) {
		if n < minInt || n > maxInt {
			return 0, fmt.Errorf("out of range")
		}
		return int(n), nil
	}

	switch x := raw.(type) {
	case int:
		return x, nil
	case int8:
		return int(x), nil
	case int16:
		return int(x), nil
	case int32:
		return int(x), nil
	case int64:
		return checkRange(x)
	case uint:
		if uint64(x) > uint64(maxInt) {
			return 0, fmt.Errorf("out of range")
		}
		return int(x), nil
	case uint8:
		return int(x), nil
	case uint16:
		return int(x), nil
	case uint32:
		return checkRange(int64(x))
	case uint64:
		if x > uint64(maxInt) {
			return 0, fmt.Errorf("out of range")
		}
		return int(x), nil
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f || f < float64(minInt) || f > float64(maxInt) {
			return 0, fmt.Errorf("not an integer")
		}
		return int(f), nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x || x < float64(minInt) || x > float64(maxInt) {
			return 0, fmt.Errorf("not an integer")
		}
		return int(x), nil
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return checkRange(n)
		}
		f, err := x.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f || f < float64(minInt) || f > float64(maxInt) {
			return 0, fmt.Errorf("not an integer")
		}
		return int(f), nil
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		if err != nil {
			return 0, err
		}
		return checkRange(n)
	default:
		return 0, fmt.Errorf("unsupported type")
	}
}
