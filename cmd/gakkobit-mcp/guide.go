package main

import (
	"encoding/json"

	"nihon-no-hikari-api/pkg/ai"
)

func candidateShape(schema ai.Schema) any {
	raw, err := json.Marshal(schema)
	if err != nil {
		return nil
	}
	var normalized map[string]any
	if json.Unmarshal(raw, &normalized) != nil {
		return nil
	}
	return shapeValue(normalized)
}
func shapeValue(schema map[string]any) any {
	switch schema["type"] {
	case "object":
		out := map[string]any{}
		if props, ok := schema["properties"].(map[string]any); ok {
			for k, v := range props {
				if child, ok := v.(map[string]any); ok {
					out[k] = shapeValue(child)
				}
			}
		}
		return out
	case "array":
		if child, ok := schema["items"].(map[string]any); ok {
			return []any{shapeValue(child)}
		}
		return []any{}
	case "integer", "number":
		return 0
	case "boolean":
		return false
	case "string":
		return "..."
	}
	return nil
}
