package src

import (
	"encoding/json/v2"
	"fmt"
	"maps"
)

// A config is held as a generic value between parsing & decoding, so env overrides can be merged over it &
// references resolved, before it's validated against its schema. A value is one of: nil, bool, string, a number
// (float64 from JSON, int/uint64/float64 from YAML), []any or map[string]any.

func parseJSON(data []byte) (any, error) {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, fmt.Errorf("parse config as JSON: %w", err)
	}
	return value, nil
}

func parseYAML(data []byte) (any, error) {
	value, err := decodeYAML(data)
	if err != nil {
		return nil, fmt.Errorf("parse config as YAML: %w", err)
	}
	return value, nil
}

// toValue converts v to a generic value via its JSON representation.
func toValue(v any) (any, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("serialize config as JSON: %w", err)
	}
	return parseJSON(data)
}

// normalizeYAML converts what the YAML decoder gives into a generic value, map keys becoming strings.
func normalizeYAML(value any) any {
	switch value := value.(type) {
	case map[string]any:
		for key, item := range value {
			value[key] = normalizeYAML(item)
		}
		return value
	case map[any]any:
		object := make(map[string]any, len(value))
		for key, item := range value {
			object[fmt.Sprint(key)] = normalizeYAML(item)
		}
		return object
	case []any:
		for i, item := range value {
			value[i] = normalizeYAML(item)
		}
		return value
	}
	return value
}

// cloneValue deep copies a generic value.
func cloneValue(value any) any {
	switch value := value.(type) {
	case map[string]any:
		object := maps.Clone(value)
		for key, item := range object {
			object[key] = cloneValue(item)
		}
		return object
	case []any:
		array := make([]any, len(value))
		for i, item := range value {
			array[i] = cloneValue(item)
		}
		return array
	}
	return value
}
