package jatokenizer

import "testing"

func TestKatakanaToHiraganaAndContainsKanji(t *testing.T) {
	if got := KatakanaToHiragana("ニホンゴ"); got != "にほんご" {
		t.Fatalf("KatakanaToHiragana(ニホンゴ) = %q; want にほんご", got)
	}
	if got := KatakanaToHiragana("コーヒー"); got != "こーひー" {
		t.Fatalf("KatakanaToHiragana(コーヒー) = %q; want こーひー", got)
	}
	if !ContainsKanji("日本語") || !ContainsKanji("食べる") || ContainsKanji("ひらがな") || ContainsKanji("コーヒー") {
		t.Fatal("ContainsKanji returned unexpected result")
	}
}

func TestIPATokenizer(t *testing.T) {
	tok, err := NewIPATokenizer()
	if err != nil {
		t.Fatalf("NewIPATokenizer() error = %v", err)
	}

	if got := tok.Tokenize(""); len(got) != 0 {
		t.Fatalf("expected 0 tokens for empty string, got %d", len(got))
	}

	tokens := tok.Tokenize("日本語を勉強して、コーヒーを飲みました。")
	if len(tokens) == 0 {
		t.Fatal("expected non-empty tokens")
	}

	foundBenkyou := false
	foundCoffee := false
	foundNomi := false
	for _, tk := range tokens {
		if tk.Surface == "勉強" {
			foundBenkyou = true
			if tk.Reading != "べんきょう" || tk.BaseForm != "勉強" || tk.POS == "" {
				t.Fatalf("unexpected 勉強 token: %+v", tk)
			}
		}
		if tk.Surface == "コーヒー" {
			foundCoffee = true
			if tk.Reading != "" {
				t.Fatalf("katakana-only token must not carry furigana reading: %+v", tk)
			}
		}
		if tk.Surface == "飲み" {
			foundNomi = true
			if tk.Reading != "のみ" || tk.BaseForm != "飲む" {
				t.Fatalf("unexpected 飲み token: %+v", tk)
			}
		}
		if !ContainsKanji(tk.Surface) && tk.Reading != "" {
			t.Fatalf("non-kanji token %q must have empty reading, got %q", tk.Surface, tk.Reading)
		}
	}

	if !foundBenkyou || !foundCoffee || !foundNomi {
		t.Fatalf("missing expected tokens (benkyou=%v coffee=%v nomi=%v) in %+v", foundBenkyou, foundCoffee, foundNomi, tokens)
	}
}
