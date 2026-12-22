package ai

import (
	"html"
	"strings"
)

// ParagraphHTML renders generated plain text safely in HTML editor fields.
func ParagraphHTML(text string) string {
	var result strings.Builder
	for _, line := range strings.Split(text, "\n") {
		if line := strings.TrimSpace(line); line != "" {
			result.WriteString("<p>")
			result.WriteString(html.EscapeString(line))
			result.WriteString("</p>")
		}
	}
	return result.String()
}

func Exclusions(values []string) map[string]bool {
	keys := make(map[string]bool, len(values))
	for _, value := range values {
		keys[Key(value)] = true
	}
	return keys
}
