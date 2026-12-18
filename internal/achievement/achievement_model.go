package achievement

import "time"

type definition struct {
	code, name, category, icon, description string
	targets                                 []int64
}

var catalog = []definition{
	{"streak_warrior", "Streak Warrior", "konsistensi", "🪆", "Rekor hari belajar berturut-turut", []int64{7, 30, 100, 365}},
	{"xp_collector", "XP Collector", "konsistensi", "🪙", "Total XP pribadi", []int64{1000, 5000, 20000, 100000}},
	{"lesson_explorer", "Lesson Explorer", "belajar", "⛩️", "Pelajaran unik selesai", []int64{10, 50, 100, 500}},
	{"vocabulary_master", "Vocabulary Master", "belajar", "🦊", "Kosakata yang dikuasai di SRS", []int64{100, 500, 1000, 5000}},
	{"kanji_master", "Kanji Master", "belajar", "🖌️", "Kanji yang dikuasai di SRS", []int64{50, 200, 500, 2000}},
	{"grammar_master", "Grammar Master", "belajar", "📜", "Tata bahasa yang dikuasai di SRS", []int64{25, 100, 250, 500}},
	{"review_champion", "Review Champion", "belajar", "🌸", "Review kartu SRS yang tercatat", []int64{100, 500, 2000, 10000}},
	{"listening_expert", "Listening Expert", "belajar", "🎐", "Set menyimak unik selesai", []int64{10, 50, 100, 500}},
	{"reading_expert", "Reading Expert", "belajar", "📖", "Materi baca unik dengan penyelesaian tervalidasi", []int64{10, 50, 100, 500}},
	{"speaking_star", "Speaking Star", "belajar", "🐈", "Latihan bicara unik dengan penyelesaian tervalidasi", []int64{10, 50, 100, 500}},
	{"exam_challenger", "Exam Challenger", "jlpt", "🎌", "Simulasi JLPT selesai", []int64{1, 5, 15, 50}},
	{"mistake_hunter", "Mistake Hunter", "belajar", "🎯", "Kesalahan yang telah dikuasai", []int64{10, 50, 250, 1000}},
	{"first_step", "First Step", "belajar", "👣", "Pelajaran pertama selesai", []int64{1}},
	{"first_review", "First Review", "belajar", "🎴", "Review SRS pertama selesai", []int64{1}},
	{"perfect_score", "Perfect Score", "belajar", "💮", "Mencapai nilai sempurna pada evaluasi Gakkobit", []int64{1}},
	{"course_graduate", "Course Graduate", "belajar", "🎓", "Kursus pertama selesai", []int64{1}},
	{"league_debut", "League Debut", "liga", "🚩", "Bergabung ke liga pertama", []int64{1}},
	{"weekly_champion", "Weekly Champion", "liga", "🏆", "Menjuarai kelompok berisi minimal 10 peserta", []int64{1}},
	{"top_three", "Top Three", "liga", "🥉", "Masuk tiga besar kelompok berisi minimal 10 peserta", []int64{1}},
	{"shogun", "Shogun", "liga", "👑", "Mencapai liga Shogun", []int64{1}},
	{"n5_challenger", "N5 Challenger", "jlpt", "📝", "Lulus simulasi internal Gakkobit N5", []int64{1}},
	{"n4_challenger", "N4 Challenger", "jlpt", "📝", "Lulus simulasi internal Gakkobit N4", []int64{1}},
	{"n3_challenger", "N3 Challenger", "jlpt", "📝", "Lulus simulasi internal Gakkobit N3", []int64{1}},
	{"n2_challenger", "N2 Challenger", "jlpt", "📝", "Lulus simulasi internal Gakkobit N2", []int64{1}},
	{"n1_challenger", "N1 Challenger", "jlpt", "📝", "Lulus simulasi internal Gakkobit N1", []int64{1}},
}

type Award struct {
	Code     string    `json:"code"`
	Tier     int       `json:"tier"`
	EarnedAt time.Time `json:"earned_at"`
	Seen     bool      `json:"seen"`
}

type Achievement struct {
	Code        string  `json:"code"`
	Name        string  `json:"name"`
	Category    string  `json:"category"`
	Icon        string  `json:"icon"`
	Description string  `json:"description"`
	Value       int64   `json:"current_value"`
	Targets     []int64 `json:"targets"`
	Awards      []Award `json:"awards"`
	Featured    bool    `json:"is_featured"`
	Available   bool    `json:"available"`
}
