package jlpt

import "strings"

type Section string

const (
	SectionMojiGoi Section = "moji_goi"
	SectionBunpou  Section = "bunpou"
	SectionDokkai  Section = "dokkai"
	SectionChoukai Section = "choukai"
)

var ValidSections = []Section{
	SectionMojiGoi, SectionBunpou, SectionDokkai, SectionChoukai,
}

func (s Section) Valid() bool {
	for _, v := range ValidSections {
		if s == v {
			return true
		}
	}
	return false
}

type QuestionUsage string

const (
	UsageMock      QuestionUsage = "mock"
	UsagePlacement QuestionUsage = "placement"
)

func (u QuestionUsage) Valid() bool {
	return u == UsageMock || u == UsagePlacement
}

type TimedSessionCode string

const (
	TimedSessionGengoDokkai  TimedSessionCode = "gengo_dokkai"
	TimedSessionMojiGoi      TimedSessionCode = "moji_goi"
	TimedSessionBunpouDokkai TimedSessionCode = "bunpou_dokkai"
	TimedSessionChoukai      TimedSessionCode = "choukai"
)

type ScoredSectionCode string

const (
	ScoredSectionGengo       ScoredSectionCode = "gengo"
	ScoredSectionDokkai      ScoredSectionCode = "dokkai"
	ScoredSectionGengoDokkai ScoredSectionCode = "gengo_dokkai"
	ScoredSectionChoukai     ScoredSectionCode = "choukai"
)

type MondaiType string

const (
	// Moji-Goi
	MondaiKanjiYomi     MondaiType = "kanji_yomi"
	MondaiHyouki        MondaiType = "hyouki"
	MondaiGokeisei      MondaiType = "gokeisei"
	MondaiBunmyakuKitei MondaiType = "bunmyaku_kitei"
	MondaiIikae         MondaiType = "iikae"
	MondaiYouhou        MondaiType = "youhou"

	// Bunpou
	MondaiBunpouKeishiki MondaiType = "bunpou_keishiki"
	MondaiNarabekae      MondaiType = "narabekae"
	MondaiBunshouBunpou  MondaiType = "bunshou_bunpou"

	// Dokkai
	MondaiNaiyouRikaiTanbun  MondaiType = "naiyou_rikai_tanbun"
	MondaiNaiyouRikaiChuubun MondaiType = "naiyou_rikai_chuubun"
	MondaiNaiyouRikaiChoubun MondaiType = "naiyou_rikai_choubun"
	MondaiTougouRikaiDokkai  MondaiType = "tougou_rikai_dokkai"
	MondaiShuchouRikai       MondaiType = "shuchou_rikai"
	MondaiJouhouKensaku      MondaiType = "jouhou_kensaku"

	// Choukai
	MondaiKadaiRikai         MondaiType = "kadai_rikai"
	MondaiPointRikai         MondaiType = "point_rikai"
	MondaiGaiyouRikai        MondaiType = "gaiyou_rikai"
	MondaiHatsuwaHyougen     MondaiType = "hatsuwa_hyougen"
	MondaiSokujiOutou        MondaiType = "sokuji_outou"
	MondaiTougouRikaiChoukai MondaiType = "tougou_rikai_choukai"
)

type MondaiSpec struct {
	Type         MondaiType `json:"type"`
	Section      Section    `json:"section"`
	Label        string     `json:"label"`
	JapaneseName string     `json:"japanese_name"`
	Levels       []string   `json:"levels"`
	OptionCount  int        `json:"option_count"`
}

type TimedSessionBlueprint struct {
	SessionCode     TimedSessionCode `json:"session_code"`
	Title           string           `json:"title"`
	OrderIndex      int              `json:"order_index"`
	DurationMinutes int              `json:"duration_minutes"`
	Sections        []Section        `json:"sections"`
}

type ScoredSectionBlueprint struct {
	SectionCode  ScoredSectionCode `json:"section_code"`
	Title        string            `json:"title"`
	MaxScore     int               `json:"max_score"`
	MinPassScore int               `json:"min_pass_score"`
	Sections     []Section         `json:"sections"`
}

type LevelBlueprint struct {
	Level                string                   `json:"level"`
	TotalDurationMinutes int                      `json:"total_duration_minutes"`
	MaxTotalScore        int                      `json:"max_total_score"`
	TotalPassMark        int                      `json:"total_pass_mark"`
	TimedSessions        []TimedSessionBlueprint  `json:"timed_sessions"`
	ScoredSections       []ScoredSectionBlueprint `json:"scored_sections"`
}

type BlueprintCatalog struct {
	Levels      []LevelBlueprint `json:"levels"`
	MondaiTypes []MondaiSpec     `json:"mondai_types"`
}

var CanonicalJLPTLevels = []string{"N5", "N4", "N3", "N2", "N1"}

// Official JLPT mondai specifications verified against jlpt.jp.
var OfficialMondaiSpecs = []MondaiSpec{
	// Moji-Goi
	{Type: MondaiKanjiYomi, Section: SectionMojiGoi, Label: "Bacaan Kanji", JapaneseName: "漢字読み", Levels: []string{"N5", "N4", "N3", "N2", "N1"}, OptionCount: 4},
	{Type: MondaiHyouki, Section: SectionMojiGoi, Label: "Penulisan Kanji", JapaneseName: "表記", Levels: []string{"N5", "N4", "N3", "N2"}, OptionCount: 4},
	{Type: MondaiGokeisei, Section: SectionMojiGoi, Label: "Pembentukan Kata", JapaneseName: "語形成", Levels: []string{"N2"}, OptionCount: 4},
	{Type: MondaiBunmyakuKitei, Section: SectionMojiGoi, Label: "Kosakata dalam Konteks", JapaneseName: "文脈規定", Levels: []string{"N5", "N4", "N3", "N2", "N1"}, OptionCount: 4},
	{Type: MondaiIikae, Section: SectionMojiGoi, Label: "Sinonim / Parafrase", JapaneseName: "言い換え類義", Levels: []string{"N5", "N4", "N3", "N2", "N1"}, OptionCount: 4},
	{Type: MondaiYouhou, Section: SectionMojiGoi, Label: "Penggunaan Kata", JapaneseName: "用法", Levels: []string{"N4", "N3", "N2", "N1"}, OptionCount: 4},

	// Bunpou
	{Type: MondaiBunpouKeishiki, Section: SectionBunpou, Label: "Bentuk Tata Bahasa", JapaneseName: "文法形式の判断", Levels: []string{"N5", "N4", "N3", "N2", "N1"}, OptionCount: 4},
	{Type: MondaiNarabekae, Section: SectionBunpou, Label: "Susun Kalimat (★)", JapaneseName: "文の組み立て", Levels: []string{"N5", "N4", "N3", "N2", "N1"}, OptionCount: 4},
	{Type: MondaiBunshouBunpou, Section: SectionBunpou, Label: "Tata Bahasa dalam Teks", JapaneseName: "文章の文法", Levels: []string{"N5", "N4", "N3", "N2", "N1"}, OptionCount: 4},

	// Dokkai
	{Type: MondaiNaiyouRikaiTanbun, Section: SectionDokkai, Label: "Pemahaman Bacaan Pendek", JapaneseName: "内容理解（短文）", Levels: []string{"N5", "N4", "N3", "N2", "N1"}, OptionCount: 4},
	{Type: MondaiNaiyouRikaiChuubun, Section: SectionDokkai, Label: "Pemahaman Bacaan Menengah", JapaneseName: "内容理解（中文）", Levels: []string{"N5", "N4", "N3", "N2", "N1"}, OptionCount: 4},
	{Type: MondaiNaiyouRikaiChoubun, Section: SectionDokkai, Label: "Pemahaman Bacaan Panjang", JapaneseName: "内容理解（長文）", Levels: []string{"N3", "N1"}, OptionCount: 4},
	{Type: MondaiTougouRikaiDokkai, Section: SectionDokkai, Label: "Pemahaman Terpadu (A/B)", JapaneseName: "統合理解", Levels: []string{"N2", "N1"}, OptionCount: 4},
	{Type: MondaiShuchouRikai, Section: SectionDokkai, Label: "Pemahaman Argumen", JapaneseName: "主張理解", Levels: []string{"N2", "N1"}, OptionCount: 4},
	{Type: MondaiJouhouKensaku, Section: SectionDokkai, Label: "Pencarian Informasi", JapaneseName: "情報検索", Levels: []string{"N5", "N4", "N3", "N2", "N1"}, OptionCount: 4},

	// Choukai
	{Type: MondaiKadaiRikai, Section: SectionChoukai, Label: "Pemahaman Tugas", JapaneseName: "課題理解", Levels: []string{"N5", "N4", "N3", "N2", "N1"}, OptionCount: 4},
	{Type: MondaiPointRikai, Section: SectionChoukai, Label: "Pemahaman Poin Utama", JapaneseName: "ポイント理解", Levels: []string{"N5", "N4", "N3", "N2", "N1"}, OptionCount: 4},
	{Type: MondaiGaiyouRikai, Section: SectionChoukai, Label: "Pemahaman Garis Besar", JapaneseName: "概要理解", Levels: []string{"N3", "N2", "N1"}, OptionCount: 4},
	{Type: MondaiHatsuwaHyougen, Section: SectionChoukai, Label: "Ungkapan Lisan", JapaneseName: "発話表現", Levels: []string{"N5", "N4", "N3"}, OptionCount: 4},
	{Type: MondaiSokujiOutou, Section: SectionChoukai, Label: "Respons Cepat", JapaneseName: "即時応答", Levels: []string{"N5", "N4", "N3", "N2", "N1"}, OptionCount: 3},
	{Type: MondaiTougouRikaiChoukai, Section: SectionChoukai, Label: "Pemahaman Mendengar Terpadu", JapaneseName: "統合理解", Levels: []string{"N2", "N1"}, OptionCount: 4},
}

// Official JLPT N5–N1 blueprints verified against jlpt.jp (including Dec 2020 N4/N5 and Dec 2022 N1 revisions).
var OfficialBlueprints = []LevelBlueprint{
	{
		Level:                "N5",
		TotalDurationMinutes: 90,
		MaxTotalScore:        180,
		TotalPassMark:        80,
		TimedSessions: []TimedSessionBlueprint{
			{SessionCode: TimedSessionMojiGoi, Title: "Moji・Goi (Kosakata)", OrderIndex: 0, DurationMinutes: 20, Sections: []Section{SectionMojiGoi}},
			{SessionCode: TimedSessionBunpouDokkai, Title: "Bunpou・Dokkai (Tata Bahasa & Membaca)", OrderIndex: 1, DurationMinutes: 40, Sections: []Section{SectionBunpou, SectionDokkai}},
			{SessionCode: TimedSessionChoukai, Title: "Choukai (Mendengarkan)", OrderIndex: 2, DurationMinutes: 30, Sections: []Section{SectionChoukai}},
		},
		ScoredSections: []ScoredSectionBlueprint{
			{SectionCode: ScoredSectionGengoDokkai, Title: "Pengetahuan Bahasa & Membaca", MaxScore: 120, MinPassScore: 38, Sections: []Section{SectionMojiGoi, SectionBunpou, SectionDokkai}},
			{SectionCode: ScoredSectionChoukai, Title: "Mendengarkan (Choukai)", MaxScore: 60, MinPassScore: 19, Sections: []Section{SectionChoukai}},
		},
	},
	{
		Level:                "N4",
		TotalDurationMinutes: 115,
		MaxTotalScore:        180,
		TotalPassMark:        90,
		TimedSessions: []TimedSessionBlueprint{
			{SessionCode: TimedSessionMojiGoi, Title: "Moji・Goi (Kosakata)", OrderIndex: 0, DurationMinutes: 25, Sections: []Section{SectionMojiGoi}},
			{SessionCode: TimedSessionBunpouDokkai, Title: "Bunpou・Dokkai (Tata Bahasa & Membaca)", OrderIndex: 1, DurationMinutes: 55, Sections: []Section{SectionBunpou, SectionDokkai}},
			{SessionCode: TimedSessionChoukai, Title: "Choukai (Mendengarkan)", OrderIndex: 2, DurationMinutes: 35, Sections: []Section{SectionChoukai}},
		},
		ScoredSections: []ScoredSectionBlueprint{
			{SectionCode: ScoredSectionGengoDokkai, Title: "Pengetahuan Bahasa & Membaca", MaxScore: 120, MinPassScore: 38, Sections: []Section{SectionMojiGoi, SectionBunpou, SectionDokkai}},
			{SectionCode: ScoredSectionChoukai, Title: "Mendengarkan (Choukai)", MaxScore: 60, MinPassScore: 19, Sections: []Section{SectionChoukai}},
		},
	},
	{
		Level:                "N3",
		TotalDurationMinutes: 140,
		MaxTotalScore:        180,
		TotalPassMark:        95,
		TimedSessions: []TimedSessionBlueprint{
			{SessionCode: TimedSessionMojiGoi, Title: "Moji・Goi (Kosakata)", OrderIndex: 0, DurationMinutes: 30, Sections: []Section{SectionMojiGoi}},
			{SessionCode: TimedSessionBunpouDokkai, Title: "Bunpou・Dokkai (Tata Bahasa & Membaca)", OrderIndex: 1, DurationMinutes: 70, Sections: []Section{SectionBunpou, SectionDokkai}},
			{SessionCode: TimedSessionChoukai, Title: "Choukai (Mendengarkan)", OrderIndex: 2, DurationMinutes: 40, Sections: []Section{SectionChoukai}},
		},
		ScoredSections: []ScoredSectionBlueprint{
			{SectionCode: ScoredSectionGengo, Title: "Pengetahuan Bahasa (Moji・Goi・Bunpou)", MaxScore: 60, MinPassScore: 19, Sections: []Section{SectionMojiGoi, SectionBunpou}},
			{SectionCode: ScoredSectionDokkai, Title: "Membaca (Dokkai)", MaxScore: 60, MinPassScore: 19, Sections: []Section{SectionDokkai}},
			{SectionCode: ScoredSectionChoukai, Title: "Mendengarkan (Choukai)", MaxScore: 60, MinPassScore: 19, Sections: []Section{SectionChoukai}},
		},
	},
	{
		Level:                "N2",
		TotalDurationMinutes: 155,
		MaxTotalScore:        180,
		TotalPassMark:        90,
		TimedSessions: []TimedSessionBlueprint{
			{SessionCode: TimedSessionGengoDokkai, Title: "Gengo Chishiki・Dokkai (Kosakata, Tata Bahasa & Membaca)", OrderIndex: 0, DurationMinutes: 105, Sections: []Section{SectionMojiGoi, SectionBunpou, SectionDokkai}},
			{SessionCode: TimedSessionChoukai, Title: "Choukai (Mendengarkan)", OrderIndex: 1, DurationMinutes: 50, Sections: []Section{SectionChoukai}},
		},
		ScoredSections: []ScoredSectionBlueprint{
			{SectionCode: ScoredSectionGengo, Title: "Pengetahuan Bahasa (Moji・Goi・Bunpou)", MaxScore: 60, MinPassScore: 19, Sections: []Section{SectionMojiGoi, SectionBunpou}},
			{SectionCode: ScoredSectionDokkai, Title: "Membaca (Dokkai)", MaxScore: 60, MinPassScore: 19, Sections: []Section{SectionDokkai}},
			{SectionCode: ScoredSectionChoukai, Title: "Mendengarkan (Choukai)", MaxScore: 60, MinPassScore: 19, Sections: []Section{SectionChoukai}},
		},
	},
	{
		Level:                "N1",
		TotalDurationMinutes: 165,
		MaxTotalScore:        180,
		TotalPassMark:        100,
		TimedSessions: []TimedSessionBlueprint{
			{SessionCode: TimedSessionGengoDokkai, Title: "Gengo Chishiki・Dokkai (Kosakata, Tata Bahasa & Membaca)", OrderIndex: 0, DurationMinutes: 110, Sections: []Section{SectionMojiGoi, SectionBunpou, SectionDokkai}},
			{SessionCode: TimedSessionChoukai, Title: "Choukai (Mendengarkan)", OrderIndex: 1, DurationMinutes: 55, Sections: []Section{SectionChoukai}},
		},
		ScoredSections: []ScoredSectionBlueprint{
			{SectionCode: ScoredSectionGengo, Title: "Pengetahuan Bahasa (Moji・Goi・Bunpou)", MaxScore: 60, MinPassScore: 19, Sections: []Section{SectionMojiGoi, SectionBunpou}},
			{SectionCode: ScoredSectionDokkai, Title: "Membaca (Dokkai)", MaxScore: 60, MinPassScore: 19, Sections: []Section{SectionDokkai}},
			{SectionCode: ScoredSectionChoukai, Title: "Mendengarkan (Choukai)", MaxScore: 60, MinPassScore: 19, Sections: []Section{SectionChoukai}},
		},
	},
}

func NormalizeLevelCode(level string) string {
	return strings.ToUpper(strings.TrimSpace(level))
}

func BlueprintForLevel(level string) (LevelBlueprint, bool) {
	norm := NormalizeLevelCode(level)
	for _, bp := range OfficialBlueprints {
		if bp.Level == norm {
			return bp, true
		}
	}
	return LevelBlueprint{}, false
}

func MondaiSpecFor(t MondaiType) (MondaiSpec, bool) {
	for _, spec := range OfficialMondaiSpecs {
		if spec.Type == t {
			return spec, true
		}
	}
	return MondaiSpec{}, false
}

func IsMondaiValidForLevelAndSection(t MondaiType, level string, section Section) bool {
	spec, ok := MondaiSpecFor(t)
	if !ok || spec.Section != section {
		return false
	}
	norm := NormalizeLevelCode(level)
	for _, l := range spec.Levels {
		if l == norm {
			return true
		}
	}
	return false
}

func ExpectedOptionCount(t MondaiType) int {
	if t == MondaiSokujiOutou {
		return 3
	}
	return 4
}

func SectionMatchesTimedSession(level string, section Section, sessionCode TimedSessionCode) bool {
	bp, ok := BlueprintForLevel(level)
	if !ok {
		return false
	}
	for _, ts := range bp.TimedSessions {
		if ts.SessionCode == sessionCode {
			for _, s := range ts.Sections {
				if s == section {
					return true
				}
			}
			return false
		}
	}
	return false
}

func TimedSessionForSection(level string, section Section) (TimedSessionCode, bool) {
	bp, ok := BlueprintForLevel(level)
	if !ok {
		return "", false
	}
	for _, ts := range bp.TimedSessions {
		for _, s := range ts.Sections {
			if s == section {
				return ts.SessionCode, true
			}
		}
	}
	return "", false
}

func GetBlueprintCatalog() BlueprintCatalog {
	return BlueprintCatalog{
		Levels:      OfficialBlueprints,
		MondaiTypes: OfficialMondaiSpecs,
	}
}
