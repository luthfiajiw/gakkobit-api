package reading

import (
	"context"
	"strings"
	"unicode"

	"nihon-no-hikari-api/pkg/jatokenizer"
)

type GlossLookup func(ctx context.Context, terms []string) (map[string]GlossMatch, error)

// CountNonSpaceRunes returns the number of non-whitespace Unicode characters in text.
func CountNonSpaceRunes(text string) int {
	count := 0
	for _, r := range text {
		if !unicode.IsSpace(r) {
			count++
		}
	}
	return count
}

// SplitParagraphs splits raw text on blank lines while normalizing line endings.
func SplitParagraphs(bodyRaw string) []string {
	normalized := strings.ReplaceAll(bodyRaw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")

	paragraphs := make([]string, 0)
	var current []string
	flush := func() {
		if len(current) == 0 {
			return
		}
		joined := strings.TrimSpace(strings.Join(current, "\n"))
		if joined != "" {
			paragraphs = append(paragraphs, joined)
		}
		current = current[:0]
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			flush()
			continue
		}
		current = append(current, trimmed)
	}
	flush()
	return paragraphs
}

func isSentenceTerminator(r rune) bool {
	return r == '。' || r == '！' || r == '？' || r == '!' || r == '?'
}

func isClosingDelimiter(r rune) bool {
	return r == '」' || r == '』' || r == '）' || r == ')' || r == '”' || r == '"' || r == '】'
}

// SplitSentences splits a paragraph on Japanese/ASCII sentence terminators (。！？!?)
// while keeping the punctuation and any immediately following closing quote/bracket.
func SplitSentences(paragraph string) []string {
	runes := []rune(strings.TrimSpace(paragraph))
	if len(runes) == 0 {
		return make([]string, 0)
	}

	sentences := make([]string, 0)
	start := 0
	for i := 0; i < len(runes); i++ {
		if !isSentenceTerminator(runes[i]) {
			continue
		}
		end := i + 1
		// Keep repeated terminators (e.g. ！？) and trailing closing brackets/quotes together.
		for end < len(runes) && (isSentenceTerminator(runes[end]) || isClosingDelimiter(runes[end])) {
			end++
		}
		seg := strings.TrimSpace(string(runes[start:end]))
		if seg != "" {
			sentences = append(sentences, seg)
		}
		start = end
		i = end - 1
	}
	if start < len(runes) {
		seg := strings.TrimSpace(string(runes[start:]))
		if seg != "" {
			sentences = append(sentences, seg)
		}
	}
	return sentences
}

// BuildAnnotation tokenizes bodyRaw into paragraphs -> sentences -> tokens, fills gloss_id
// from Kotoba (and single-kanji fallback), and applies admin token overrides.
func BuildAnnotation(ctx context.Context, tok jatokenizer.Tokenizer, bodyRaw string, overrides []TokenOverride, lookup GlossLookup) (StoredAnnotation, error) {
	rawParagraphs := SplitParagraphs(bodyRaw)
	paragraphs := make([]Paragraph, 0, len(rawParagraphs))

	termSet := make(map[string]struct{})
	for pIdx, pText := range rawParagraphs {
		rawSentences := SplitSentences(pText)
		sentences := make([]Sentence, 0, len(rawSentences))
		for _, sText := range rawSentences {
			rawTokens := tok.Tokenize(sText)
			tokens := make([]AnnotatedToken, 0, len(rawTokens))
			for _, t := range rawTokens {
				tokens = append(tokens, AnnotatedToken{
					Surface: t.Surface,
					Reading: t.Reading,
					Base:    t.BaseForm,
					POS:     t.POS,
				})
				if t.POS != "記号" {
					if t.BaseForm != "" {
						termSet[t.BaseForm] = struct{}{}
					}
					if t.Surface != "" {
						termSet[t.Surface] = struct{}{}
					}
				}
			}
			sentences = append(sentences, Sentence{
				Text:   sText,
				Tokens: tokens,
			})
		}
		paragraphs = append(paragraphs, Paragraph{
			Index:     pIdx,
			Sentences: sentences,
		})
	}

	if lookup != nil && len(termSet) > 0 {
		terms := make([]string, 0, len(termSet))
		for term := range termSet {
			terms = append(terms, term)
		}
		glosses, err := lookup(ctx, terms)
		if err != nil {
			return StoredAnnotation{}, err
		}
		for pi := range paragraphs {
			for si := range paragraphs[pi].Sentences {
				for ti := range paragraphs[pi].Sentences[si].Tokens {
					tk := &paragraphs[pi].Sentences[si].Tokens[ti]
					if tk.POS == "記号" {
						continue
					}
					if m, ok := glosses[tk.Base]; ok {
						tk.GlossID = m.GlossID
						tk.VocabularyID = m.VocabularyID
					} else if m, ok := glosses[tk.Surface]; ok {
						tk.GlossID = m.GlossID
						tk.VocabularyID = m.VocabularyID
					}
				}
			}
		}
	}

	appliedOverrides := make([]TokenOverride, 0, len(overrides))
	for _, ov := range overrides {
		if ov.Paragraph < 0 || ov.Paragraph >= len(paragraphs) {
			continue
		}
		p := &paragraphs[ov.Paragraph]
		if ov.Sentence < 0 || ov.Sentence >= len(p.Sentences) {
			continue
		}
		s := &p.Sentences[ov.Sentence]
		if ov.Token < 0 || ov.Token >= len(s.Tokens) {
			continue
		}
		tk := &s.Tokens[ov.Token]
		if ov.Reading != nil {
			tk.Reading = *ov.Reading
		}
		if ov.GlossID != nil {
			tk.GlossID = *ov.GlossID
		}
		appliedOverrides = append(appliedOverrides, ov)
	}

	return StoredAnnotation{
		Paragraphs: paragraphs,
		Overrides:  appliedOverrides,
	}, nil
}
