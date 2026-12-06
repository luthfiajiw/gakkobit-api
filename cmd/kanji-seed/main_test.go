package main

import (
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"nihon-no-hikari-api/internal/testdb"
)

const fixtureKANJIDIC2 = `<?xml version="1.0" encoding="UTF-8"?>
<kanjidic2>
  <header>
    <database_version>2025-100</database_version>
    <date_of_creation>2025-04-10</date_of_creation>
  </header>
  <character>
    <literal>水</literal>
    <radical>
      <rad_value rad_type="classical">85</rad_value>
    </radical>
    <misc>
      <stroke_count>4</stroke_count>
      <freq>223</freq>
    </misc>
    <reading_meaning>
      <rmgroup>
        <reading r_type="ja_on">スイ</reading>
        <reading r_type="ja_kun">みず</reading>
        <reading r_type="ja_kun">みず-</reading>
        <meaning>water</meaning>
        <meaning m_lang="fr">eau</meaning>
      </rmgroup>
    </reading_meaning>
  </character>
  <character>
    <literal>火</literal>
    <radical>
      <rad_value rad_type="classical">86</rad_value>
    </radical>
    <misc>
      <stroke_count>4</stroke_count>
      <freq>574</freq>
    </misc>
    <reading_meaning>
      <rmgroup>
        <reading r_type="ja_on">カ</reading>
        <reading r_type="ja_kun">ひ</reading>
        <meaning>fire</meaning>
      </rmgroup>
    </reading_meaning>
  </character>
  <character>
    <literal>龍</literal>
    <radical>
      <rad_value rad_type="classical">212</rad_value>
    </radical>
    <misc>
      <stroke_count>16</stroke_count>
    </misc>
    <reading_meaning>
      <rmgroup>
        <reading r_type="ja_on">リュウ</reading>
        <meaning>dragon</meaning>
      </rmgroup>
    </reading_meaning>
  </character>
</kanjidic2>`

const fixtureMizuSVG = `<?xml version="1.0" encoding="UTF-8"?>
<svg xmlns="http://www.w3.org/2000/svg" xmlns:kvg="https://kanjivg.tagaini.net/" viewBox="0 0 109 109">
<g id="kvg:StrokePaths_06c34">
  <g kvg:element="水">
    <path id="kvg:06c34-s1" d="M52.77,15.08c1.08,1.08,1.67,2.49,1.76,5.52c0.4,14.55-0.26,65.16-0.26,70.12"/>
    <path id="kvg:06c34-s2" d="M17.5,45.75c1.75,0.62,3.7,0.8,5.25,0.5c3.25-0.62,13.34-3.75,15.84-4.75"/>
    <path id="kvg:06c34-s3" d="M81.22,27.5c0.09,0.82-0.23,1.89-0.76,2.54c-4.71,5.71-10.71,10.71-19.71,15.46"/>
    <path id="kvg:06c34-s4" d="M56.25,44.75c6.93,9.72,18.77,22.92,28.72,30.14"/>
  </g>
</g>
</svg>`

func writeFixtureFiles(t *testing.T, gzipXML bool) SeedOptions {
	t.Helper()
	tmp := t.TempDir()
	kvgDir := filepath.Join(tmp, "kanjivg")
	jlptDir := filepath.Join(tmp, "jlpt")
	if err := os.MkdirAll(kvgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(jlptDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(kvgDir, "06c34.svg"), []byte(fixtureMizuSVG), 0o644); err != nil {
		t.Fatal(err)
	}
	// CSV with header + BOM + N5 kanji
	if err := os.WriteFile(filepath.Join(jlptDir, "n5.csv"), []byte("\uFEFFkanji,meaning\n水,water\n火,fire\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	dicPath := filepath.Join(tmp, "kanjidic2.xml")
	if gzipXML {
		dicPath += ".gz"
		f, err := os.Create(dicPath)
		if err != nil {
			t.Fatal(err)
		}
		gz := gzip.NewWriter(f)
		if _, err := gz.Write([]byte(fixtureKANJIDIC2)); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := os.WriteFile(dicPath, []byte(fixtureKANJIDIC2), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	return SeedOptions{
		KanjiVGDir:    kvgDir,
		KANJIDIC2Path: dicPath,
		JLPTDir:       jlptDir,
	}
}

func TestBuildSeedRecordsXMLAndGzip(t *testing.T) {
	for _, gz := range []bool{false, true} {
		name := "xml"
		if gz {
			name = "xml.gz"
		}
		t.Run(name, func(t *testing.T) {
			opts := writeFixtureFiles(t, gz)
			records, stats, err := buildSeedRecords(opts)
			if err != nil {
				t.Fatalf("buildSeedRecords() error = %v", err)
			}
			// Only JLPT N5 kanji (水, 火) should be included by default; non-JLPT 龍 skipped.
			if len(records) != 2 || stats.TotalRecords != 2 || stats.WithStrokeData != 1 || stats.MissingStrokeData != 1 {
				t.Fatalf("unexpected stats/records: len=%d stats=%+v", len(records), stats)
			}

			mizu := records[0]
			if mizu.Character != "水" || mizu.LevelCode != "N5" || mizu.OrderIndex != 1 || mizu.StrokeCount != 4 {
				t.Fatalf("unexpected mizu record: %+v", mizu)
			}
			if mizu.RadicalID == nil || *mizu.RadicalID != 85 || mizu.Frequency == nil || *mizu.Frequency != 223 {
				t.Fatalf("unexpected mizu radical/freq: %+v", mizu)
			}
			if !reflect.DeepEqual(mizu.MeaningsEN, []string{"water"}) || !reflect.DeepEqual(mizu.Onyomi, []string{"スイ"}) || !reflect.DeepEqual(mizu.Kunyomi, []string{"みず", "みず-"}) {
				t.Fatalf("unexpected mizu readings/meanings: %+v", mizu)
			}
			if mizu.StrokeData == nil || mizu.StrokeData.ViewBox != 109 || len(mizu.StrokeData.Strokes) != 4 || len(mizu.StrokeData.Strokes[0].Points) != 32 {
				t.Fatalf("unexpected mizu stroke_data: %+v", mizu.StrokeData)
			}
			if mizu.SourceVersion != "kanjidic2-2025-100-2025-04-10" {
				t.Fatalf("unexpected source_version: %q", mizu.SourceVersion)
			}

			hi := records[1]
			if hi.Character != "火" || hi.OrderIndex != 2 || hi.StrokeData != nil {
				t.Fatalf("unexpected hi record: %+v", hi)
			}
		})
	}
}

func TestUpsertSeedRecordsIdempotentAndPreservesAdminEdits(t *testing.T) {
	pool := testdb.New(t, 26)
	ctx := context.Background()

	opts := writeFixtureFiles(t, false)
	records, _, err := buildSeedRecords(opts)
	if err != nil {
		t.Fatal(err)
	}

	// First seed run: inserts as draft
	n1, err := upsertSeedRecords(ctx, pool, records)
	if err != nil || n1 != 2 {
		t.Fatalf("first upsert failed: n=%d err=%v", n1, err)
	}

	var isPublished bool
	var meaningsID []string
	if err := pool.QueryRow(ctx, `SELECT is_published, meanings_id FROM public.kanji WHERE character = '水'`).Scan(&isPublished, &meaningsID); err != nil {
		t.Fatal(err)
	}
	if isPublished || len(meaningsID) != 0 {
		t.Fatalf("new seeded kanji must start as draft with empty meanings_id: published=%v meanings=%v", isPublished, meaningsID)
	}

	// Simulate admin editing meanings_id, publishing, and adding a manual example
	if _, err := pool.Exec(ctx, `
		UPDATE public.kanji
		SET meanings_id = ARRAY['air'], is_published = true, order_index = 99
		WHERE character = '水'
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO public.kanji_examples (kanji_id, word, reading, furigana, meaning_id, order_index)
		SELECT id, '水曜日', 'すいようび', '[{"text":"水曜日","reading":"すいようび"}]'::jsonb, 'hari Rabu', 1
		FROM public.kanji WHERE character = '水'
	`); err != nil {
		t.Fatal(err)
	}

	// Second seed run with updated upstream source_version: must preserve admin edits and examples
	records[0].SourceVersion = "kanjidic2-2026-001"
	n2, err := upsertSeedRecords(ctx, pool, records)
	if err != nil || n2 != 2 {
		t.Fatalf("second upsert failed: n=%d err=%v", n2, err)
	}

	var orderIdx int
	var sourceVer string
	var exampleCount int
	if err := pool.QueryRow(ctx, `
		SELECT is_published, meanings_id, order_index, source_version
		FROM public.kanji WHERE character = '水'
	`).Scan(&isPublished, &meaningsID, &orderIdx, &sourceVer); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM public.kanji_examples`).Scan(&exampleCount); err != nil {
		t.Fatal(err)
	}
	if !isPublished || !reflect.DeepEqual(meaningsID, []string{"air"}) || orderIdx != 99 || sourceVer != "kanjidic2-2026-001" || exampleCount != 1 {
		t.Fatalf("re-seed overwrote admin edits: published=%v meanings=%v order=%d ver=%q examples=%d", isPublished, meaningsID, orderIdx, sourceVer, exampleCount)
	}
}

func TestParseKANJIDIC2DeduplicatesCompatibilityVariants(t *testing.T) {
	// \uFA19 (神) normalizes to 神; \uF929 (朗) normalizes to 朗.
	xmlData := `<?xml version="1.0" encoding="UTF-8"?>
<kanjidic2>
  <header><database_version>2025-100</database_version></header>
  <character>
    <literal>神</literal>
    <radical><rad_value rad_type="classical">113</rad_value></radical>
    <misc><stroke_count>9</stroke_count><freq>342</freq></misc>
    <reading_meaning><rmgroup><reading r_type="ja_on">シン</reading><meaning>gods</meaning></rmgroup></reading_meaning>
  </character>
  <character>
    <literal>` + "\uFA19" + `</literal>
    <radical><rad_value rad_type="classical">113</rad_value></radical>
    <misc><stroke_count>10</stroke_count></misc>
    <reading_meaning><rmgroup><meaning>variant-only-meaning</meaning></rmgroup></reading_meaning>
  </character>
  <character>
    <literal>` + "\uF929" + `</literal>
    <radical><rad_value rad_type="classical">74</rad_value></radical>
    <misc><stroke_count>10</stroke_count></misc>
    <reading_meaning><rmgroup><meaning>variant-first</meaning></rmgroup></reading_meaning>
  </character>
  <character>
    <literal>朗</literal>
    <radical><rad_value rad_type="classical">74</rad_value></radical>
    <misc><stroke_count>10</stroke_count><freq>1234</freq></misc>
    <reading_meaning><rmgroup><reading r_type="ja_on">ロウ</reading><meaning>melodious</meaning></rmgroup></reading_meaning>
  </character>
</kanjidic2>`

	tmp := t.TempDir()
	dicPath := filepath.Join(tmp, "kanjidic2.xml")
	if err := os.WriteFile(dicPath, []byte(xmlData), 0o644); err != nil {
		t.Fatal(err)
	}
	jlptDir := filepath.Join(tmp, "jlpt")
	if err := os.MkdirAll(jlptDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(jlptDir, "n4.txt"), []byte("神\n朗\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	kvgDir := filepath.Join(tmp, "kanjivg")
	if err := os.MkdirAll(kvgDir, 0o755); err != nil {
		t.Fatal(err)
	}

	records, stats, err := buildSeedRecords(SeedOptions{
		KanjiVGDir:    kvgDir,
		KANJIDIC2Path: dicPath,
		JLPTDir:       jlptDir,
	})
	if err != nil {
		t.Fatalf("buildSeedRecords() error = %v", err)
	}
	if len(records) != 2 || stats.TotalRecords != 2 {
		t.Fatalf("expected 2 deduplicated records, got %d (%+v)", len(records), stats)
	}
	if records[0].Character != "神" || !reflect.DeepEqual(records[0].MeaningsEN, []string{"gods"}) || records[0].Frequency == nil || *records[0].Frequency != 342 {
		t.Fatalf("compatibility variant overwrote canonical 神: %+v", records[0])
	}
	if records[1].Character != "朗" || !reflect.DeepEqual(records[1].MeaningsEN, []string{"melodious"}) || records[1].Frequency == nil || *records[1].Frequency != 1234 {
		t.Fatalf("canonical 朗 did not replace compatibility variant: %+v", records[1])
	}
}
