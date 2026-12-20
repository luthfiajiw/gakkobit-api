package ai

import (
	"context"
	"encoding/json"
	"slices"
)

type Schema map[string]any

func Object(properties map[string]Schema) Schema {
	required := make([]string, 0, len(properties))
	for key := range properties {
		required = append(required, key)
	}
	slices.Sort(required)
	return Schema{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
}

func Array(items Schema) Schema { return Schema{"type": "array", "items": items} }
func String() Schema            { return Schema{"type": "string"} }
func Integer() Schema           { return Schema{"type": "integer"} }

type Prompt struct {
	Name, Instructions string
	Input              json.RawMessage
	Schema             Schema
	MaxOutputTokens    int
}

type Usage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

type Provider interface {
	Generate(context.Context, Prompt) (json.RawMessage, Usage, error)
}
