package clikit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
)

// ParseActions extracts the JSON object from a model's output (tolerating any
// surrounding prose) and turns it into a key-sorted Action set — sorted so the
// proposal is deterministic regardless of JSON/map ordering. Backends share it
// so every Commander parses proposals the same way.
func ParseActions(output string) ([]Action, error) {
	obj := extractJSONObject([]byte(output))
	if obj == "" {
		return nil, fmt.Errorf("no JSON object in model output")
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(obj), &m); err != nil {
		return nil, fmt.Errorf("parsing proposal: %w", err)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	actions := make([]Action, 0, len(keys))
	for _, k := range keys {
		actions = append(actions, Action{Key: k, Value: valueToString(m[k])})
	}
	return actions, nil
}

// extractJSONObject returns the substring from the first '{' to the last '}',
// letting the model wrap its JSON in prose without breaking the parse.
func extractJSONObject(b []byte) string {
	i := bytes.IndexByte(b, '{')
	j := bytes.LastIndexByte(b, '}')
	if i < 0 || j < i {
		return ""
	}
	return string(b[i : j+1])
}

// valueToString normalises a JSON value to a facet-style string (booleans become
// on/off, matching how toggles are conventionally spelled).
func valueToString(v any) string {
	switch x := v.(type) {
	case bool:
		if x {
			return "on"
		}
		return "off"
	case string:
		return x
	default:
		return fmt.Sprintf("%v", x)
	}
}
