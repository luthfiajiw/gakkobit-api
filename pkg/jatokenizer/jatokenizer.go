// Package jatokenizer wraps Kagome v2 + IPADIC behind a small interface
// so the underlying morphological analyzer or dictionary can be swapped cleanly.
package jatokenizer

import (
	"strings"
	"sync"
	"unicode"

	"github.com/ikawaha/kagome-dict/dict"
	"github.com/ikawaha/kagome-dict/ipa"
	"github.com/ikawaha/kagome/v2/tokenizer"
)

type Token struct {
	Surface  string `json:"surface"`
	Reading  string `json:"reading"`
	BaseForm string `json:"base_form"`
	POS      string `json:"pos"`
}

type Tokenizer interface {
	Tokenize(text string) []Token
}

type kagomeTokenizer struct {
	t *tokenizer.Tokenizer
}

var (
	ipaDictOnce sync.Once
	ipaDictInst *dict.Dict
)

func loadIPADict() *dict.Dict {
	ipaDictOnce.Do(func() {
		ipaDictInst = ipa.Dict()
	})
	return ipaDictInst
}

// NewIPATokenizer returns a Tokenizer backed by the embedded Kagome IPADIC dictionary.
func NewIPATokenizer() (Tokenizer, error) {
	t, err := tokenizer.New(loadIPADict(), tokenizer.OmitBosEos())
	if err != nil {
		return nil, err
	}
	return &kagomeTokenizer{t: t}, nil
}

func (k *kagomeTokenizer) Tokenize(text string) []Token {
	if text == "" {
		return make([]Token, 0)
	}
	raw := k.t.Tokenize(text)
	out := make([]Token, 0, len(raw))
	for _, tok := range raw {
		if tok.Class == tokenizer.DUMMY || tok.Surface == "" {
			continue
		}

		base := tok.Surface
		if bf, ok := tok.BaseForm(); ok && bf != "" && bf != "*" {
			base = bf
		}

		pos := ""
		if tags := tok.POS(); len(tags) > 0 && tags[0] != "" && tags[0] != "*" {
			pos = tags[0]
		}

		reading := ""
		if ContainsKanji(tok.Surface) {
			if r, ok := tok.Reading(); ok && r != "" && r != "*" {
				reading = KatakanaToHiragana(r)
			}
		}

		out = append(out, Token{
			Surface:  tok.Surface,
			Reading:  reading,
			BaseForm: base,
			POS:      pos,
		})
	}
	return out
}

// ContainsKanji returns true when s contains at least one CJK Han ideograph.
func ContainsKanji(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// KatakanaToHiragana converts standard katakana runes (ァ..ヶ) to hiragana,
// preserving prolonged sound marks (ー) and non-katakana characters.
func KatakanaToHiragana(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r >= 0x30A1 && r <= 0x30F6 {
			b.WriteRune(r - 0x60)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
