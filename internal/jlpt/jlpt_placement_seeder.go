package jlpt

import (
	"context"
	"fmt"

	"nihon-no-hikari-api/internal/listening"
)

type PlacementSeedSummary struct {
	CreatedStages []PlacementStage
	SkippedStages []PlacementStage
}

type PlacementStageSeedSpec struct {
	Stage     PlacementStage
	Level     string
	Questions []SeedQuestionSpec
}

// StarterPlacementStageSpecs returns realistic, high-quality placement question pools
// (strictly usage='placement', never shared with mock packages) for kana (8), N5 (8), and N4 (8).
func StarterPlacementStageSpecs() []PlacementStageSeedSpec {
	return []PlacementStageSeedSpec{
		kanaPlacementSpec(),
		n5PlacementSpec(),
		n4PlacementSpec(),
	}
}

// SeedStarterPlacementPools idempotently seeds placement questions for kana, N5, and N4.
func SeedStarterPlacementPools(ctx context.Context, svc Service, pRepo PlacementRepository) (PlacementSeedSummary, error) {
	summary := PlacementSeedSummary{
		CreatedStages: []PlacementStage{},
		SkippedStages: []PlacementStage{},
	}

	for _, spec := range StarterPlacementStageSpecs() {
		existing, err := pRepo.ListPlacementPoolByStage(ctx, spec.Stage)
		if err != nil {
			return summary, fmt.Errorf("cek pool placement %s: %w", spec.Stage, err)
		}
		if len(existing) >= 8 {
			summary.SkippedStages = append(summary.SkippedStages, spec.Stage)
			continue
		}

		for _, qSpec := range spec.Questions {
			pause := qSpec.AudioPauseSec
			if pause <= 0 {
				pause = DefaultAudioPause
			}
			weight := qSpec.PointsWeight
			if weight <= 0 {
				weight = 1
			}
			if _, err := svc.CreateQuestion(ctx, QuestionInput{
				Level:           spec.Level,
				Section:         qSpec.Section,
				MondaiType:      qSpec.MondaiType,
				Usage:           UsagePlacement,
				PromptText:      qSpec.PromptText,
				PromptHTML:      qSpec.PromptHTML,
				NarabekaeSlots:  qSpec.NarabekaeSlots,
				Options:         qSpec.Options,
				CorrectIndex:    qSpec.CorrectIndex,
				ExplanationHTML: qSpec.ExplanationHTML,
				PointsWeight:    weight,
				AudioScript:     qSpec.AudioScript,
				AudioPauseSec:   &pause,
			}); err != nil {
				return summary, fmt.Errorf("buat soal placement %s: %w", spec.Stage, err)
			}
		}
		summary.CreatedStages = append(summary.CreatedStages, spec.Stage)
	}
	return summary, nil
}

func kanaPlacementSpec() PlacementStageSeedSpec {
	return PlacementStageSeedSpec{
		Stage: StageKana,
		Level: "KANA",
		Questions: []SeedQuestionSpec{
			{
				Section: SectionMojiGoi, MondaiType: MondaiKanjiYomi,
				PromptText: "Pilih bacaan romaji yang tepat untuk hiragana: あお",
				Options:    []QuestionOptionInput{{Label: "ao"}, {Label: "ai"}, {Label: "ue"}, {Label: "ie"}},
				CorrectIndex: 0, ExplanationHTML: "<p>あ (a) + お (o) = <strong>ao</strong> (biru).</p>",
			},
			{
				Section: SectionMojiGoi, MondaiType: MondaiKanjiYomi,
				PromptText: "Pilih bacaan romaji yang tepat untuk hiragana: さくら",
				Options:    []QuestionOptionInput{{Label: "sakura"}, {Label: "takara"}, {Label: "makura"}, {Label: "chikara"}},
				CorrectIndex: 0, ExplanationHTML: "<p>さ (sa) + く (ku) + ら (ra) = <strong>sakura</strong>.</p>",
			},
			{
				Section: SectionMojiGoi, MondaiType: MondaiKanjiYomi,
				PromptText: "Pilih bacaan romaji yang tepat untuk hiragana: つくえ",
				Options:    []QuestionOptionInput{{Label: "tsukue"}, {Label: "sukue"}, {Label: "tsukie"}, {Label: "kutsue"}},
				CorrectIndex: 0, ExplanationHTML: "<p>つ (tsu) + く (ku) + え (e) = <strong>tsukue</strong> (meja).</p>",
			},
			{
				Section: SectionMojiGoi, MondaiType: MondaiKanjiYomi,
				PromptText: "Pilih bacaan romaji yang tepat untuk hiragana: がっこう",
				Options:    []QuestionOptionInput{{Label: "gakkou"}, {Label: "kakou"}, {Label: "gakou"}, {Label: "gankou"}},
				CorrectIndex: 0, ExplanationHTML: "<p>が (ga) + っ (konsonan ganda k) + こ (ko) + う (u) = <strong>gakkou</strong> (sekolah).</p>",
			},
			{
				Section: SectionMojiGoi, MondaiType: MondaiKanjiYomi,
				PromptText: "Pilih bacaan romaji yang tepat untuk katakana: カメラ",
				Options:    []QuestionOptionInput{{Label: "kamera"}, {Label: "karera"}, {Label: "tamera"}, {Label: "kanera"}},
				CorrectIndex: 0, ExplanationHTML: "<p>カ (ka) + メ (me) + ラ (ra) = <strong>kamera</strong>.</p>",
			},
			{
				Section: SectionMojiGoi, MondaiType: MondaiKanjiYomi,
				PromptText: "Pilih bacaan romaji yang tepat untuk katakana: テレビ",
				Options:    []QuestionOptionInput{{Label: "terebi"}, {Label: "deribi"}, {Label: "teberi"}, {Label: "torebi"}},
				CorrectIndex: 0, ExplanationHTML: "<p>テ (te) + レ (re) + ビ (bi) = <strong>terebi</strong> (TV).</p>",
			},
			{
				Section: SectionMojiGoi, MondaiType: MondaiKanjiYomi,
				PromptText: "Pilih bacaan romaji yang tepat untuk katakana: コーヒー",
				Options:    []QuestionOptionInput{{Label: "koohii"}, {Label: "kohi"}, {Label: "koufu"}, {Label: "koosii"}},
				CorrectIndex: 0, ExplanationHTML: "<p>コ (ko) + ー (panjang) + ヒ (hi) + ー (panjang) = <strong>koohii</strong> (kopi).</p>",
			},
			{
				Section: SectionMojiGoi, MondaiType: MondaiKanjiYomi,
				PromptText: "Pilih hiragana yang tepat untuk kata: tomodachi (teman)",
				Options:    []QuestionOptionInput{{Label: "ともだち"}, {Label: "ともたち"}, {Label: "とぼだち"}, {Label: "どもだち"}},
				CorrectIndex: 0, ExplanationHTML: "<p>と (to) + も (mo) + だ (da) + ち (chi) = <strong>ともだち</strong>.</p>",
			},
		},
	}
}

func n5PlacementSpec() PlacementStageSeedSpec {
	return PlacementStageSeedSpec{
		Stage: StageN5,
		Level: "N5",
		Questions: []SeedQuestionSpec{
			{
				Section: SectionMojiGoi, MondaiType: MondaiKanjiYomi,
				PromptText: "この 学校の 学生 は とても 元気です。（「学生」の読み方はどれですか）",
				Options:    []QuestionOptionInput{{Label: "がくせい"}, {Label: "せんせい"}, {Label: "かいしゃいん"}, {Label: "ぎんこういん"}},
				CorrectIndex: 0, ExplanationHTML: "<p><strong>学生（がくせい）</strong> berarti pelajar/mahasiswa.</p>",
			},
			{
				Section: SectionMojiGoi, MondaiType: MondaiBunmyakuKitei,
				PromptText: "あついですね。つめたい みずを （　　）たいです。",
				Options:    []QuestionOptionInput{{Label: "のみ"}, {Label: "たべ"}, {Label: "よみ"}, {Label: "かき"}},
				CorrectIndex: 0, ExplanationHTML: "<p>Minum air dingin: <strong>みずを のむ</strong> → のみたいです.</p>",
			},
			{
				Section: SectionBunpou, MondaiType: MondaiBunpouKeishiki,
				PromptText: "わたしは まいにち ７じ（　　）おきます。",
				Options:    []QuestionOptionInput{{Label: "に"}, {Label: "で"}, {Label: "を"}, {Label: "と"}},
				CorrectIndex: 0, ExplanationHTML: "<p>Partikel <strong>に</strong> menandai titik waktu spesifik (pukul 7).</p>",
			},
			{
				Section: SectionBunpou, MondaiType: MondaiBunpouKeishiki,
				PromptText: "きょうは やすみですから、しごとを し（　　）いいです。",
				Options:    []QuestionOptionInput{{Label: "なくても"}, {Label: "ないで"}, {Label: "なければ"}, {Label: "ないから"}},
				CorrectIndex: 0, ExplanationHTML: "<p>Pola <strong>～なくてもいいです</strong> berarti tidak perlu melakukan sesuatu.</p>",
			},
			{
				Section: SectionBunpou, MondaiType: MondaiNarabekae,
				PromptText: "★ に入るものは どれですか。あした ＿＿ ＿＿ ★ ＿＿ つもりです。",
				NarabekaeSlots: &NarabekaeSlots{Prefix: "あした ", Suffix: " つもりです。", StarSlot: 2},
				Options: []QuestionOptionInput{
					{Label: "ともだちと"}, {Label: "こうえんで"}, {Label: "しゃしんを"}, {Label: "とる"},
				},
				CorrectIndex: 2, ExplanationHTML: "<p>Urutan: ともだちと(0) こうえんで(1) しゃしんを(2=★) とる(3) つもりです。</p>",
			},
			{
				Section: SectionDokkai, MondaiType: MondaiNaiyouRikaiTanbun,
				PromptText: "メモ：「田中さんへ。きょうの かいぎは 午後３時から ４時までです。場所は ２かいの へやです。」— かいぎは 何時からですか。",
				Options:    []QuestionOptionInput{{Label: "午後３時から"}, {Label: "午後４時から"}, {Label: "午後２時から"}, {Label: "午前３時から"}},
				CorrectIndex: 0, ExplanationHTML: "<p>Tertulis jelas: 「午後３時から ４時までです」.</p>",
			},
			{
				Section: SectionDokkai, MondaiType: MondaiNaiyouRikaiTanbun,
				PromptText: "「わたしは いぬが すきですが、ねこは あまり すきじゃありません。」— この人は どうですか。",
				Options:    []QuestionOptionInput{{Label: "いぬが すきです"}, {Label: "ねこが いちばん すきです"}, {Label: "いぬも ねこも きらいです"}, {Label: "いぬは あまり すきじゃありません"}},
				CorrectIndex: 0, ExplanationHTML: "<p>Pembicara menyukai anjing (いぬが すき), tetapi kurang menyukai kucing.</p>",
			},
			{
				Section: SectionChoukai, MondaiType: MondaiSokujiOutou,
				PromptText: "「いってきます。」に対する 最も よい 返事は どれですか。",
				Options: []QuestionOptionInput{
					{Label: "いってらっしゃい。", ScriptText: "いってらっしゃい。", Voice: "ja-JP-NanamiNeural"},
					{Label: "ただいま。", ScriptText: "ただいま。", Voice: "ja-JP-NanamiNeural"},
					{Label: "おかえりなさい。", ScriptText: "おかえりなさい。", Voice: "ja-JP-NanamiNeural"},
				},
				CorrectIndex: 0, ExplanationHTML: "<p>Respons terhadap 「いってきます」 saat berangkat adalah <strong>いってらっしゃい</strong>.</p>",
				AudioScript:  []listening.ScriptTurn{{Speaker: "男の人", Voice: "ja-JP-KeitaNeural", Text: "じゃあ、いってきます。", PauseMs: 500}},
			},
		},
	}
}

func n4PlacementSpec() PlacementStageSeedSpec {
	return PlacementStageSeedSpec{
		Stage: StageN4,
		Level: "N4",
		Questions: []SeedQuestionSpec{
			{
				Section: SectionMojiGoi, MondaiType: MondaiKanjiYomi,
				PromptText: "新しい 仕事に やっと 慣れました。（「慣れました」の読み方はどれですか）",
				Options:    []QuestionOptionInput{{Label: "なれました"}, {Label: "しれました"}, {Label: "はれました"}, {Label: "とれました"}},
				CorrectIndex: 0, ExplanationHTML: "<p><strong>慣れる（なれる）</strong> berarti terbiasa.</p>",
			},
			{
				Section: SectionMojiGoi, MondaiType: MondaiIikae,
				PromptText: "この へんは 交通が とても べんり です。（「べんり」に近い意味はどれですか）",
				Options:    []QuestionOptionInput{{Label: "つごうがよくて 使いやすい"}, {Label: "にぎやかで うるさい"}, {Label: "しずかで くらい"}, {Label: "とおくて ふべんだ"}},
				CorrectIndex: 0, ExplanationHTML: "<p><strong>便利（べんり）</strong> berarti praktis / mudah digunakan.</p>",
			},
			{
				Section: SectionBunpou, MondaiType: MondaiBunpouKeishiki,
				PromptText: "かぜを ひいた（　　）、きょうは アルバイトを 休みました。",
				Options:    []QuestionOptionInput{{Label: "ので"}, {Label: "のに"}, {Label: "ながら"}, {Label: "ばあい"}},
				CorrectIndex: 0, ExplanationHTML: "<p><strong>～ので</strong> menyatakan sebab/alasan yang halus (karena masuk angin, hari ini libur part-time).</p>",
			},
			{
				Section: SectionBunpou, MondaiType: MondaiBunpouKeishiki,
				PromptText: "日本の 文化に ついて もっと 知る（　　）、本を たくさん 読んでいます。",
				Options:    []QuestionOptionInput{{Label: "ために"}, {Label: "ように"}, {Label: "そうに"}, {Label: "らしく"}},
				CorrectIndex: 0, ExplanationHTML: "<p><strong>V-る + ために</strong> menyatakan tujuan yang disengaja (demi mengetahui lebih banyak budaya Jepang).</p>",
			},
			{
				Section: SectionBunpou, MondaiType: MondaiNarabekae,
				PromptText: "★ に入るものは どれですか。あした テストが あるので、＿＿ ＿＿ ★ ＿＿ ことに した。",
				NarabekaeSlots: &NarabekaeSlots{Prefix: "あした テストが あるので、", Suffix: " ことに した。", StarSlot: 2},
				Options: []QuestionOptionInput{
					{Label: "きょうは"}, {Label: "ゲームを"}, {Label: "しないで"}, {Label: "勉強する"},
				},
				CorrectIndex: 2, ExplanationHTML: "<p>Urutan: きょうは(0) ゲームを(1) しないで(2=★) 勉強する(3) ことに した。</p>",
			},
			{
				Section: SectionDokkai, MondaiType: MondaiNaiyouRikaiTanbun,
				PromptText: "「来月から 駅の 近くに 新しい スーパーが できます。夜１１時まで 開いているので、仕事が おそく 終わっても 買い物が できて たすかります。」— 筆者は どうして うれしいですか。",
				Options:    []QuestionOptionInput{{Label: "仕事が おそく 終わっても 買い物できるから"}, {Label: "スーパーの 食べ物が とても 安いから"}, {Label: "駅の 中で 働けるから"}, {Label: "夜１１時に 仕事が 終わるから"}},
				CorrectIndex: 0, ExplanationHTML: "<p>Karena supermarket buka sampai jam 11 malam, tetap bisa berbelanja meski pulang kerja larut.</p>",
			},
			{
				Section: SectionDokkai, MondaiType: MondaiJouhouKensaku,
				PromptText: "お知らせ：「にほんご教室：毎週火曜日・木曜日 19:00〜20:30。参加費は 無料ですが、テキスト代 1,500円が かかります。」— テキスト代は いくらですか。",
				Options:    []QuestionOptionInput{{Label: "1,500円"}, {Label: "無料（0円）"}, {Label: "1,900円"}, {Label: "2,030円"}},
				CorrectIndex: 0, ExplanationHTML: "<p>Biaya ikut gratis (無料), tetapi biaya buku teks (テキスト代) adalah 1.500 yen.</p>",
			},
			{
				Section: SectionChoukai, MondaiType: MondaiSokujiOutou,
				PromptText: "「お先に しつれいします。」に対する 最も よい 返事は どれですか。",
				Options: []QuestionOptionInput{
					{Label: "おつかれさまでした。", ScriptText: "おつかれさまでした。", Voice: "ja-JP-KeitaNeural"},
					{Label: "ごちそうさまでした。", ScriptText: "ごちそうさまでした。", Voice: "ja-JP-KeitaNeural"},
					{Label: "はじめまして。", ScriptText: "はじめまして。", Voice: "ja-JP-KeitaNeural"},
				},
				CorrectIndex: 0, ExplanationHTML: "<p>Ucapan balasan saat rekan kerja pamit pulang duluan (「お先にしつれいします」) adalah <strong>おつかれさまでした</strong>.</p>",
				AudioScript:  []listening.ScriptTurn{{Speaker: "女の人", Voice: "ja-JP-NanamiNeural", Text: "きょうは これで お先に しつれいします。", PauseMs: 500}},
			},
		},
	}
}
