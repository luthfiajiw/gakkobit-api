// Explicit Kanji dataset seeder (KanjiVG + KANJIDIC2 + tanos.co.uk JLPT lists).
// Never runs on API startup; invoke manually via `go run ./cmd/kanji-seed ...`.
package main

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"nihon-no-hikari-api/config"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/kanastroke"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
	"golang.org/x/text/unicode/norm"
)

var canonicalLevels = []string{"N5", "N4", "N3", "N2", "N1"}

type SeedOptions struct {
	KanjiVGDir     string
	KANJIDIC2Path  string
	JLPTDir        string
	SourceVersion  string
	IncludeNonJLPT bool
	DryRun         bool
}

type jlptAssignment struct {
	LevelCode  string
	OrderIndex int
}

type kanjidicEntry struct {
	Character   string
	MeaningsEN  []string
	Onyomi      []string
	Kunyomi     []string
	StrokeCount int16
	RadicalID   *int16
	Frequency   *int
}

type SeedRecord struct {
	Character     string
	LevelCode     string
	OrderIndex    int
	MeaningsEN    []string
	Onyomi        []string
	Kunyomi       []string
	StrokeCount   int16
	RadicalID     *int16
	Frequency     *int
	StrokeData    *kanastroke.Data
	SourceVersion string
}

type SeedStats struct {
	TotalRecords      int
	WithStrokeData    int
	MissingStrokeData int
	StrokeWarnings    []string
	Upserted          int
}

func main() {
	_ = godotenv.Load()

	var opts SeedOptions
	flag.StringVar(&opts.KanjiVGDir, "kanjivg-dir", "", "Path to local KanjiVG SVG directory (files named <05x>.svg)")
	flag.StringVar(&opts.KANJIDIC2Path, "kanjidic2", "", "Path to local KANJIDIC2 XML or XML.gz file")
	flag.StringVar(&opts.JLPTDir, "jlpt-dir", "", "Path to local directory containing tanos.co.uk JLPT N5-N1 kanji lists")
	flag.StringVar(&opts.SourceVersion, "source-version", "", "Optional source version tag (defaults to KANJIDIC2 header version)")
	flag.BoolVar(&opts.IncludeNonJLPT, "include-non-jlpt", false, "Also import KANJIDIC2 kanji not listed in JLPT N5-N1")
	flag.BoolVar(&opts.DryRun, "dry-run", false, "Parse and validate input files without writing to PostgreSQL")
	flag.Parse()

	if strings.TrimSpace(opts.KanjiVGDir) == "" || strings.TrimSpace(opts.KANJIDIC2Path) == "" || strings.TrimSpace(opts.JLPTDir) == "" {
		log.Fatal("flags --kanjivg-dir, --kanjidic2, and --jlpt-dir are required")
	}

	records, stats, err := buildSeedRecords(opts)
	if err != nil {
		log.Fatalf("kanji-seed parse failed: %v", err)
	}
	for _, w := range stats.StrokeWarnings {
		log.Printf("warning: %s", w)
	}
	log.Printf("Parsed %d kanji records (%d with stroke_data, %d without stroke_data)", stats.TotalRecords, stats.WithStrokeData, stats.MissingStrokeData)

	if opts.DryRun {
		log.Print("Dry run enabled; skipping database write")
		return
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		log.Fatalf("load config failed: %v", err)
	}
	pool, err := db.NewPostgresPool(cfg.DBSource)
	if err != nil {
		log.Fatalf("connect database failed: %v", err)
	}
	defer pool.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	upserted, err := upsertSeedRecords(ctx, pool, records)
	if err != nil {
		log.Fatalf("upsert kanji failed: %v", err)
	}
	log.Printf("Seed complete: upserted %d kanji records as draft (admin-edited fields preserved)", upserted)
}

func buildSeedRecords(opts SeedOptions) ([]SeedRecord, SeedStats, error) {
	jlptMap, err := parseJLPTDir(opts.JLPTDir)
	if err != nil {
		return nil, SeedStats{}, fmt.Errorf("parse jlpt-dir: %w", err)
	}
	headerVersion, entries, err := parseKANJIDIC2(opts.KANJIDIC2Path)
	if err != nil {
		return nil, SeedStats{}, fmt.Errorf("parse kanjidic2: %w", err)
	}

	sourceVersion := strings.TrimSpace(opts.SourceVersion)
	if sourceVersion == "" {
		sourceVersion = headerVersion
	}
	if sourceVersion == "" {
		sourceVersion = "local"
	}

	records := make([]SeedRecord, 0, len(jlptMap))
	stats := SeedStats{}
	for _, entry := range entries {
		assign, inJLPT := jlptMap[entry.Character]
		if !inJLPT && !opts.IncludeNonJLPT {
			continue
		}
		if entry.StrokeCount <= 0 {
			continue
		}

		strokeData, err := loadKanjiVGStrokeData(opts.KanjiVGDir, entry.Character)
		if err != nil {
			stats.StrokeWarnings = append(stats.StrokeWarnings, fmt.Sprintf("%s: %v", entry.Character, err))
		}
		if strokeData != nil {
			stats.WithStrokeData++
		} else {
			stats.MissingStrokeData++
		}

		records = append(records, SeedRecord{
			Character:     entry.Character,
			LevelCode:     assign.LevelCode,
			OrderIndex:    assign.OrderIndex,
			MeaningsEN:    entry.MeaningsEN,
			Onyomi:        entry.Onyomi,
			Kunyomi:       entry.Kunyomi,
			StrokeCount:   entry.StrokeCount,
			RadicalID:     entry.RadicalID,
			Frequency:     entry.Frequency,
			StrokeData:    strokeData,
			SourceVersion: sourceVersion,
		})
	}
	stats.TotalRecords = len(records)
	return records, stats, nil
}

func parseJLPTDir(dir string) (map[string]jlptAssignment, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	fileByLower := make(map[string]string, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		fileByLower[strings.ToLower(e.Name())] = filepath.Join(dir, e.Name())
	}

	assignments := make(map[string]jlptAssignment)
	foundFiles := 0

	for _, level := range canonicalLevels {
		lower := strings.ToLower(level)
		candidates := []string{
			lower + ".txt",
			lower + ".csv",
			"jlpt-" + lower + ".txt",
			"jlpt-" + lower + ".csv",
			"jlpt_" + lower + ".txt",
			"jlpt_" + lower + ".csv",
		}
		var path string
		for _, c := range candidates {
			if p, ok := fileByLower[c]; ok {
				path = p
				break
			}
		}
		if path == "" {
			continue
		}
		foundFiles++

		chars, err := parseJLPTListFile(path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
		order := 0
		for _, ch := range chars {
			if _, exists := assignments[ch]; exists {
				continue
			}
			order++
			assignments[ch] = jlptAssignment{
				LevelCode:  level,
				OrderIndex: order,
			}
		}
	}

	if foundFiles == 0 {
		return nil, errors.New("no JLPT N5-N1 list files found in directory")
	}
	return assignments, nil
}

func parseJLPTListFile(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	seen := make(map[string]struct{})
	result := make([]string, 0)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimPrefix(scanner.Text(), "\uFEFF")
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// Extract the first Han rune on the line (works for plain lists, CSV, and TSV).
		for _, r := range line {
			if unicode.Is(unicode.Han, r) {
				ch := norm.NFC.String(string(r))
				if _, ok := seen[ch]; !ok {
					seen[ch] = struct{}{}
					result = append(result, ch)
				}
				break
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

type xmlHeader struct {
	DatabaseVersion string `xml:"database_version"`
	DateOfCreation  string `xml:"date_of_creation"`
}

type xmlCharacter struct {
	Literal string `xml:"literal"`
	Radical struct {
		Values []struct {
			Type  string `xml:"rad_type,attr"`
			Value int    `xml:",chardata"`
		} `xml:"rad_value"`
	} `xml:"radical"`
	Misc struct {
		StrokeCounts []int `xml:"stroke_count"`
		Freq         *int  `xml:"freq"`
	} `xml:"misc"`
	ReadingMeaning struct {
		Groups []struct {
			Readings []struct {
				Type  string `xml:"r_type,attr"`
				Value string `xml:",chardata"`
			} `xml:"reading"`
			Meanings []struct {
				Lang  string `xml:"m_lang,attr"`
				Value string `xml:",chardata"`
			} `xml:"meaning"`
		} `xml:"rmgroup"`
	} `xml:"reading_meaning"`
}

func parseKANJIDIC2(path string) (string, []kanjidicEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", nil, err
	}
	defer f.Close()

	var reader io.Reader = f
	if strings.HasSuffix(strings.ToLower(path), ".gz") {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return "", nil, err
		}
		defer gz.Close()
		reader = gz
	}

	decoder := xml.NewDecoder(reader)
	var headerVersion string
	entries := make([]kanjidicEntry, 0)
	entryIdxByChar := make(map[string]int)
	entryCanonicalByChar := make(map[string]bool)

	for {
		tok, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", nil, err
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "header":
			var hdr xmlHeader
			if err := decoder.DecodeElement(&hdr, &start); err != nil {
				return "", nil, err
			}
			v := strings.TrimSpace(hdr.DatabaseVersion)
			d := strings.TrimSpace(hdr.DateOfCreation)
			switch {
			case v != "" && d != "":
				headerVersion = fmt.Sprintf("kanjidic2-%s-%s", v, d)
			case v != "":
				headerVersion = "kanjidic2-" + v
			case d != "":
				headerVersion = "kanjidic2-" + d
			}
		case "character":
			var ch xmlCharacter
			if err := decoder.DecodeElement(&ch, &start); err != nil {
				return "", nil, err
			}
			rawLiteral := strings.TrimSpace(ch.Literal)
			literal := norm.NFC.String(rawLiteral)
			if !kanastroke.ValidKanjiCharacter(literal) {
				continue
			}
			isCanonical := rawLiteral == literal
			if _, exists := entryIdxByChar[literal]; exists && (!isCanonical || entryCanonicalByChar[literal]) {
				// Never let a CJK Compatibility Ideograph (raw != NFC) or duplicate overwrite a canonical entry.
				continue
			}
			if len(ch.Misc.StrokeCounts) == 0 || ch.Misc.StrokeCounts[0] <= 0 {
				continue
			}

			var radicalID *int16
			for _, rv := range ch.Radical.Values {
				if rv.Type == "classical" && rv.Value >= 1 && rv.Value <= 214 {
					id := int16(rv.Value)
					radicalID = &id
					break
				}
			}

			var freq *int
			if ch.Misc.Freq != nil && *ch.Misc.Freq > 0 {
				v := *ch.Misc.Freq
				freq = &v
			}

			onyomi := make([]string, 0)
			kunyomi := make([]string, 0)
			meaningsEN := make([]string, 0)
			seenOn := make(map[string]struct{})
			seenKun := make(map[string]struct{})
			seenEn := make(map[string]struct{})

			for _, g := range ch.ReadingMeaning.Groups {
				for _, r := range g.Readings {
					val := strings.TrimSpace(r.Value)
					if val == "" {
						continue
					}
					switch r.Type {
					case "ja_on":
						if _, ok := seenOn[val]; !ok {
							seenOn[val] = struct{}{}
							onyomi = append(onyomi, val)
						}
					case "ja_kun":
						if _, ok := seenKun[val]; !ok {
							seenKun[val] = struct{}{}
							kunyomi = append(kunyomi, val)
						}
					}
				}
				for _, m := range g.Meanings {
					if m.Lang != "" && m.Lang != "en" {
						continue
					}
					val := strings.TrimSpace(m.Value)
					if val == "" {
						continue
					}
					if _, ok := seenEn[val]; !ok {
						seenEn[val] = struct{}{}
						meaningsEN = append(meaningsEN, val)
					}
				}
			}

			entry := kanjidicEntry{
				Character:   literal,
				MeaningsEN:  meaningsEN,
				Onyomi:      onyomi,
				Kunyomi:     kunyomi,
				StrokeCount: int16(ch.Misc.StrokeCounts[0]),
				RadicalID:   radicalID,
				Frequency:   freq,
			}
			if idx, exists := entryIdxByChar[literal]; exists {
				entries[idx] = entry
				entryCanonicalByChar[literal] = isCanonical
			} else {
				entryIdxByChar[literal] = len(entries)
				entryCanonicalByChar[literal] = isCanonical
				entries = append(entries, entry)
			}
		}
	}

	return headerVersion, entries, nil
}

func loadKanjiVGStrokeData(dir, character string) (*kanastroke.Data, error) {
	r, _ := utf8.DecodeRuneInString(character)
	filename := fmt.Sprintf("%05x.svg", r)
	path := filepath.Join(dir, filename)
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	data, err := kanastroke.ConvertKanji(string(raw), character)
	if err != nil {
		return nil, err
	}
	return &data, nil
}

func upsertSeedRecords(ctx context.Context, pool *pgxpool.Pool, records []SeedRecord) (int, error) {
	levelIDs := make(map[string]uuid.UUID, len(canonicalLevels))
	rows, err := pool.Query(ctx, `SELECT id, code FROM public.levels WHERE code = ANY($1)`, canonicalLevels)
	if err != nil {
		return 0, fmt.Errorf("load levels: %w", err)
	}
	for rows.Next() {
		var id uuid.UUID
		var code string
		if err := rows.Scan(&id, &code); err != nil {
			rows.Close()
			return 0, err
		}
		levelIDs[code] = id
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	count := 0
	for _, rec := range records {
		var levelID *uuid.UUID
		if rec.LevelCode != "" {
			if id, ok := levelIDs[rec.LevelCode]; ok {
				levelID = &id
			} else {
				return 0, fmt.Errorf("level %s not found in levels table", rec.LevelCode)
			}
		}

		var strokeJSON *string
		if rec.StrokeData != nil {
			b, err := json.Marshal(rec.StrokeData)
			if err != nil {
				return 0, err
			}
			s := string(b)
			strokeJSON = &s
		}

		// Idempotent upsert: new rows start as draft (is_published = false);
		// existing rows NEVER overwrite admin-edited meanings_id, is_published, or kanji_examples.
		if _, err := tx.Exec(ctx, `
			INSERT INTO public.kanji (
				character, level_id, order_index, meanings_en, onyomi, kunyomi,
				stroke_count, radical_id, frequency, stroke_data, source_version, is_published
			) VALUES (
				$1, $2, $3, $4, $5, $6,
				$7, $8, $9, $10::jsonb, $11, false
			)
			ON CONFLICT (character) DO UPDATE SET
				level_id = COALESCE(public.kanji.level_id, EXCLUDED.level_id),
				order_index = CASE WHEN public.kanji.order_index = 0 THEN EXCLUDED.order_index ELSE public.kanji.order_index END,
				meanings_en = EXCLUDED.meanings_en,
				onyomi = EXCLUDED.onyomi,
				kunyomi = EXCLUDED.kunyomi,
				stroke_count = EXCLUDED.stroke_count,
				radical_id = EXCLUDED.radical_id,
				frequency = EXCLUDED.frequency,
				stroke_data = COALESCE(EXCLUDED.stroke_data, public.kanji.stroke_data),
				source_version = EXCLUDED.source_version,
				updated_at = now()
		`,
			rec.Character,
			levelID,
			rec.OrderIndex,
			rec.MeaningsEN,
			rec.Onyomi,
			rec.Kunyomi,
			rec.StrokeCount,
			rec.RadicalID,
			rec.Frequency,
			strokeJSON,
			rec.SourceVersion,
		); err != nil {
			return 0, fmt.Errorf("upsert %s: %w", rec.Character, err)
		}
		count++
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return count, nil
}
