package jlpt

import (
	"context"
	"fmt"

	"nihon-no-hikari-api/internal/listening"

	"github.com/google/uuid"
)

type SeedStimulusSpec struct {
	Key         string
	Section     Section
	Title       string
	ContentHTML string
}

type SeedQuestionSpec struct {
	Section         Section
	MondaiType      MondaiType
	StimulusKey     string
	PromptText      string
	PromptHTML      string
	NarabekaeSlots  *NarabekaeSlots
	Options         []QuestionOptionInput
	CorrectIndex    int16
	ExplanationHTML string
	PointsWeight    float64
	AudioScript     []listening.ScriptTurn
	AudioPauseSec   int
}

type SeedPackageSpec struct {
	Level        string
	Code         string
	Title        string
	Description  string
	OrderIndex   int
	IsFreeTeaser bool
	Stimuli      []SeedStimulusSpec
	Questions    []SeedQuestionSpec
}

type SeedSummary struct {
	CreatedPackages []string
	SkippedPackages []string
}

// StarterMockPackageSpecs returns realistic, curated starter mock packages for N5 #1 and N4 #1 (both free teasers).
func StarterMockPackageSpecs() []SeedPackageSpec {
	return []SeedPackageSpec{
		n5StarterPackageSpec(),
		n4StarterPackageSpec(),
	}
}

// SeedStarterPackages idempotently seeds N5 Paket #1 and N4 Paket #1 via the JLPT service/repository.
func SeedStarterPackages(ctx context.Context, svc Service, repo Repository) (SeedSummary, error) {
	summary := SeedSummary{
		CreatedPackages: []string{},
		SkippedPackages: []string{},
	}

	for _, spec := range StarterMockPackageSpecs() {
		if _, exists, err := repo.GetPackageByCode(ctx, spec.Code); err != nil {
			return summary, fmt.Errorf("cek paket %s: %w", spec.Code, err)
		} else if exists {
			summary.SkippedPackages = append(summary.SkippedPackages, spec.Code)
			continue
		}

		// 1. Create stimulus groups
		stimIDs := make(map[string]uuid.UUID, len(spec.Stimuli))
		for _, st := range spec.Stimuli {
			created, err := svc.CreateStimulusGroup(ctx, StimulusGroupInput{
				Level:       spec.Level,
				Section:     st.Section,
				Title:       st.Title,
				ContentHTML: st.ContentHTML,
			})
			if err != nil {
				return summary, fmt.Errorf("buat stimulus %s (%s): %w", st.Key, spec.Code, err)
			}
			stimIDs[st.Key] = created.ID
		}

		// 2. Create mock questions grouped by timed session
		bySession := make(map[TimedSessionCode][]PackageSessionQuestionInput)
		for _, qSpec := range spec.Questions {
			var sgID *uuid.UUID
			if qSpec.StimulusKey != "" {
				if id, ok := stimIDs[qSpec.StimulusKey]; ok {
					sgID = &id
				}
			}
			pause := qSpec.AudioPauseSec
			if pause <= 0 {
				pause = DefaultAudioPause
			}
			createdQ, err := svc.CreateQuestion(ctx, QuestionInput{
				Level:           spec.Level,
				Section:         qSpec.Section,
				MondaiType:      qSpec.MondaiType,
				Usage:           UsageMock,
				StimulusGroupID: sgID,
				PromptText:      qSpec.PromptText,
				PromptHTML:      qSpec.PromptHTML,
				NarabekaeSlots:  qSpec.NarabekaeSlots,
				Options:         qSpec.Options,
				CorrectIndex:    qSpec.CorrectIndex,
				ExplanationHTML: qSpec.ExplanationHTML,
				PointsWeight:    qSpec.PointsWeight,
				AudioScript:     qSpec.AudioScript,
				AudioPauseSec:   &pause,
			})
			if err != nil {
				return summary, fmt.Errorf("buat soal (%s / %s): %w", spec.Code, qSpec.MondaiType, err)
			}
			sessCode, ok := TimedSessionForSection(spec.Level, qSpec.Section)
			if !ok {
				return summary, fmt.Errorf("section %s tidak memiliki sesi untuk level %s", qSpec.Section, spec.Level)
			}
			bySession[sessCode] = append(bySession[sessCode], PackageSessionQuestionInput{
				QuestionID:   createdQ.ID,
				OrderIndex:   len(bySession[sessCode]),
				PointsWeight: qSpec.PointsWeight,
			})
		}

		// 3. Create package, assign questions, and publish
		pkg, err := svc.CreatePackage(ctx, CreatePackageInput{
			Level:        spec.Level,
			Code:         spec.Code,
			Title:        spec.Title,
			Description:  spec.Description,
			OrderIndex:   spec.OrderIndex,
			IsFreeTeaser: spec.IsFreeTeaser,
		})
		if err != nil {
			return summary, fmt.Errorf("buat paket %s: %w", spec.Code, err)
		}

		bp, _ := BlueprintForLevel(spec.Level)
		sessUpdates := make([]PackageSessionUpdateInput, len(bp.TimedSessions))
		for i, ts := range bp.TimedSessions {
			sessUpdates[i] = PackageSessionUpdateInput{
				SessionCode: ts.SessionCode,
				Questions:   bySession[ts.SessionCode],
			}
		}
		updated, err := svc.UpdatePackage(ctx, pkg.ID, UpdatePackageInput{
			Title:        pkg.Title,
			Description:  pkg.Description,
			OrderIndex:   pkg.OrderIndex,
			IsFreeTeaser: pkg.IsFreeTeaser,
			Version:      pkg.Version,
			Sessions:     sessUpdates,
		})
		if err != nil {
			return summary, fmt.Errorf("assign soal paket %s: %w", spec.Code, err)
		}
		if _, err := svc.PublishPackage(ctx, updated.ID, true); err != nil {
			return summary, fmt.Errorf("publikasi paket %s: %w", spec.Code, err)
		}
		summary.CreatedPackages = append(summary.CreatedPackages, spec.Code)
	}
	return summary, nil
}

func n5StarterPackageSpec() SeedPackageSpec {
	return SeedPackageSpec{
		Level:        "N5",
		Code:         "n5-mock-1",
		Title:        "Paket Simulasi JLPT N5 #1",
		Description:  "Simulasi lengkap JLPT N5 gratis mencakup sesi Moji-Goi (20 menit), Bunpou-Dokkai (40 menit), dan Choukai (30 menit) dengan estimasi skor skala resmi 180.",
		OrderIndex:   0,
		IsFreeTeaser: true,
		Stimuli: []SeedStimulusSpec{
			{
				Key:         "n5_dokkai_1",
				Section:     SectionDokkai,
				Title:       "Pengumuman Perpustakaan Kota",
				ContentHTML: "<p><strong>さくら図書館（としょかん）からのお知らせ</strong></p><p>あした（金曜日）は 図書館を 休みます。土曜日は 午前９時から 午後５時まで 開きます。本は 一人 ５さつまで ２週間 かりることが できます。</p>",
			},
		},
		Questions: []SeedQuestionSpec{
			// --- Session 1: Moji-Goi ---
			{
				Section:    SectionMojiGoi,
				MondaiType: MondaiKanjiYomi,
				PromptText: "あしたの 午前 に ともだちと 会います。（「午前」の読み方はどれですか）",
				PromptHTML: "<p>あしたの <u>午前</u> に ともだちと 会います。</p>",
				Options: []QuestionOptionInput{
					{Label: "ごぜん"},
					{Label: "ごご"},
					{Label: "まいあさ"},
					{Label: "ゆうがた"},
				},
				CorrectIndex:    0,
				ExplanationHTML: "<p><strong>午前（ごぜん）</strong> berarti pagi / AM (sebelum tengah hari).</p>",
				PointsWeight:    1,
			},
			{
				Section:    SectionMojiGoi,
				MondaiType: MondaiHyouki,
				PromptText: "まいにち でんしゃ で 会社へ 行きます。（「でんしゃ」の漢字はどれですか）",
				PromptHTML: "<p>まいにち <u>でんしゃ</u> で 会社へ 行きます。</p>",
				Options: []QuestionOptionInput{
					{Label: "電話"},
					{Label: "電車"},
					{Label: "電気"},
					{Label: "天気"},
				},
				CorrectIndex:    1,
				ExplanationHTML: "<p><strong>電車（でんしゃ）</strong> berarti kereta listrik. 電話 adalah telepon, 電気 listrik, 天気 cuaca.</p>",
				PointsWeight:    1,
			},
			{
				Section:    SectionMojiGoi,
				MondaiType: MondaiBunmyakuKitei,
				PromptText: "へやが くらいですから、でんきを （　　）ください。",
				Options: []QuestionOptionInput{
					{Label: "つけて"},
					{Label: "けして"},
					{Label: "あけて"},
					{Label: "しめて"},
				},
				CorrectIndex:    0,
				ExplanationHTML: "<p>Karena ruangan gelap (くらい), kita menyalakan lampu: <strong>でんきをつける</strong> → つけてください.</p>",
				PointsWeight:    1,
			},
			{
				Section:    SectionMojiGoi,
				MondaiType: MondaiIikae,
				PromptText: "この テストは とても やさしい です。（「やさしい」と同じ意味はどれですか）",
				PromptHTML: "<p>この テストは とても <u>やさしい</u> です。</p>",
				Options: []QuestionOptionInput{
					{Label: "むずかしい"},
					{Label: "かんたんだ"},
					{Label: "たのしい"},
					{Label: "いそがしい"},
				},
				CorrectIndex:    1,
				ExplanationHTML: "<p>Dalam konteks ujian, <strong>やさしい</strong> berarti mudah, sinonim dengan <strong>かんたんだ</strong>.</p>",
				PointsWeight:    1,
			},

			// --- Session 2: Bunpou & Dokkai ---
			{
				Section:    SectionBunpou,
				MondaiType: MondaiBunpouKeishiki,
				PromptText: "きのう デパート（　　）あたらしい くつを かいました。",
				Options: []QuestionOptionInput{
					{Label: "で"},
					{Label: "に"},
					{Label: "へ"},
					{Label: "を"},
				},
				CorrectIndex:    0,
				ExplanationHTML: "<p>Partikel <strong>で</strong> menandai tempat terjadinya suatu aksi (membeli sepatu di department store).</p>",
				PointsWeight:    1,
			},
			{
				Section:    SectionBunpou,
				MondaiType: MondaiNarabekae,
				PromptText: "★ に入るものは どれですか。きのう 友だちと ＿＿ ＿＿ ★ ＿＿ ました。",
				NarabekaeSlots: &NarabekaeSlots{
					Prefix:   "きのう 友だちと ",
					Suffix:   " ました。",
					StarSlot: 2,
				},
				Options: []QuestionOptionInput{
					{Label: "えいがを"},
					{Label: "見に"},
					{Label: "えきの ちかくへ"},
					{Label: "行き"},
				},
				CorrectIndex:    1,
				ExplanationHTML: "<p>Urutan yang benar: きのう 友だちと <strong>えきの ちかくへ</strong>(2) <strong>えいがを</strong>(0) <strong>見に</strong>(1=★) <strong>行き</strong>(3) ました。Pola <em>tempat + へ + tujuan + に行く</em>.</p>",
				PointsWeight:    1.5,
			},
			{
				Section:     SectionDokkai,
				MondaiType:  MondaiNaiyouRikaiTanbun,
				StimulusKey: "n5_dokkai_1",
				PromptText:      "図書館は いつ 休みますか。",
				Options: []QuestionOptionInput{
					{Label: "金曜日"},
					{Label: "土曜日"},
					{Label: "日曜日"},
					{Label: "月曜日"},
				},
				CorrectIndex:    0,
				ExplanationHTML: "<p>Tertulis jelas: 「あした（金曜日）は 図書館を 休みます」 (Hari Jumat perpustakaan libur).</p>",
				PointsWeight:    2,
			},
			{
				Section:     SectionDokkai,
				MondaiType:  MondaiJouhouKensaku,
				StimulusKey: "n5_dokkai_1",
				PromptText:  "一人が かりることが できる 本は 何さつまでですか。",
				Options: []QuestionOptionInput{
					{Label: "２さつまで"},
					{Label: "５さつまで"},
					{Label: "９さつまで"},
					{Label: "１０さつまで"},
				},
				CorrectIndex:    1,
				ExplanationHTML: "<p>Tertulis: 「本は 一人 ５さつまで ２週間 かりることが できます」 (maksimal 5 buku per orang).</p>",
				PointsWeight:    2,
			},

			// --- Session 3: Choukai ---
			{
				Section:    SectionChoukai,
				MondaiType: MondaiKadaiRikai,
				PromptText: "女の人は このあと まず 何を しますか。",
				Options: []QuestionOptionInput{
					{Label: "まどを しめる"},
					{Label: "ドアを あける"},
					{Label: "お茶を いれる"},
					{Label: "でんきを けす"},
				},
				CorrectIndex:    0,
				ExplanationHTML: "<p>Pria berkata anginnya dingin dan meminta wanita menutup jendela terlebih dahulu (「まず まどを しめて ください」).</p>",
				PointsWeight:    2,
				AudioPauseSec:   10,
				AudioScript: []listening.ScriptTurn{
					{Speaker: "男の人", Voice: "ja-JP-KeitaNeural", Text: "きょうは 風が つめたいですね。すみませんが、まず まどを しめて ください。", PauseMs: 400},
					{Speaker: "女の人", Voice: "ja-JP-NanamiNeural", Text: "はい、わかりました。それから お茶を いれますね。", PauseMs: 300},
				},
			},
			{
				Section:    SectionChoukai,
				MondaiType: MondaiSokujiOutou,
				PromptText: "会話の 返事として 最も よい ものを 一つ 選んで ください。",
				Options: []QuestionOptionInput{
					{Label: "1", ScriptText: "どういたしまして。", Voice: "ja-JP-KeitaNeural"},
					{Label: "2", ScriptText: "いただきます。", Voice: "ja-JP-KeitaNeural"},
					{Label: "3", ScriptText: "おやすみなさい。", Voice: "ja-JP-KeitaNeural"},
				},
				CorrectIndex:    0,
				ExplanationHTML: "<p>Respons sopan terhadap ucapan terima kasih 「ありがとうございました」 adalah <strong>どういたしまして</strong> (sama-sama).</p>",
				PointsWeight:    2,
				AudioPauseSec:   8,
				AudioScript: []listening.ScriptTurn{
					{Speaker: "女の人", Voice: "ja-JP-NanamiNeural", Text: "きょうは てつだって くれて、本当に ありがとうございました。", PauseMs: 600},
				},
			},
		},
	}
}

func n4StarterPackageSpec() SeedPackageSpec {
	return SeedPackageSpec{
		Level:        "N4",
		Code:         "n4-mock-1",
		Title:        "Paket Simulasi JLPT N4 #1",
		Description:  "Simulasi lengkap JLPT N4 gratis mencakup sesi Moji-Goi (25 menit), Bunpou-Dokkai (55 menit), dan Choukai (35 menit) dengan estimasi skor skala resmi 180.",
		OrderIndex:   0,
		IsFreeTeaser: true,
		Stimuli: []SeedStimulusSpec{
			{
				Key:         "n4_dokkai_1",
				Section:     SectionDokkai,
				Title:       "Email Undangan Pesta Perpisahan",
				ContentHTML: "<p>田中さんへ</p><p>来週の 土曜日に 山田さんの 送別会（そうべつかい）を 開く ことに なりました。場所は 駅前の レストラン「みどり」で、時間は 午後６時からです。さんか できる か どうか、水曜日までに メールで 知らせて ください。</p><p>佐藤より</p>",
			},
		},
		Questions: []SeedQuestionSpec{
			// --- Session 1: Moji-Goi ---
			{
				Section:    SectionMojiGoi,
				MondaiType: MondaiKanjiYomi,
				PromptText: "この 計画について みんなで 相談 しましょう。（「相談」の読み方はどれですか）",
				PromptHTML: "<p>この 計画について みんなで <u>相談</u> しましょう。</p>",
				Options: []QuestionOptionInput{
					{Label: "そうだん"},
					{Label: "しょうだん"},
					{Label: "そうたん"},
					{Label: "しょうたん"},
				},
				CorrectIndex:    0,
				ExplanationHTML: "<p><strong>相談（そうだん）</strong> berarti berdiskusi / berkonsultasi.</p>",
				PointsWeight:    1,
			},
			{
				Section:    SectionMojiGoi,
				MondaiType: MondaiHyouki,
				PromptText: "あぶないですから、ここに 入らないで ください。（「あぶない」の漢字はどれですか）",
				PromptHTML: "<p><u>あぶない</u>ですから、ここに 入らないで ください。</p>",
				Options: []QuestionOptionInput{
					{Label: "危ない"},
					{Label: "急ない"},
					{Label: "暗ない"},
					{Label: "苦ない"},
				},
				CorrectIndex:    0,
				ExplanationHTML: "<p><strong>危ない（あぶない）</strong> berarti berbahaya.</p>",
				PointsWeight:    1,
			},
			{
				Section:    SectionMojiGoi,
				MondaiType: MondaiBunmyakuKitei,
				PromptText: "雨が 降りそうだから、かさを （　　）行った ほうが いいよ。",
				Options: []QuestionOptionInput{
					{Label: "持って"},
					{Label: "着て"},
					{Label: "はいて"},
					{Label: "かぶって"},
				},
				CorrectIndex:    0,
				ExplanationHTML: "<p>Membawa payung pergi menggunakan <strong>持って行く（もっていく）</strong>.</p>",
				PointsWeight:    1,
			},
			{
				Section:    SectionMojiGoi,
				MondaiType: MondaiYouhou,
				PromptText: "「せっかく」の 使い方として 最も よい ものは どれですか。",
				Options: []QuestionOptionInput{
					{Label: "せっかく 日本へ 来たのだから、いろいろな 場所を 見たい。"},
					{Label: "きのう せっかく 雨が 降って、こまりました。"},
					{Label: "この かばんは せっかく 高いです。"},
					{Label: "あした せっかく テストを わすれました。"},
				},
				CorrectIndex:    0,
				ExplanationHTML: "<p><strong>せっかく</strong> dipakai untuk menyatakan kesempatan berharga atau usaha yang sudah dilakukan (mumpung sudah datang ke Jepang).</p>",
				PointsWeight:    1.5,
			},

			// --- Session 2: Bunpou & Dokkai ---
			{
				Section:    SectionBunpou,
				MondaiType: MondaiBunpouKeishiki,
				PromptText: "毎日 漢字を 練習すれば、だんだん 読める（　　）なりますよ。",
				Options: []QuestionOptionInput{
					{Label: "ように"},
					{Label: "ことに"},
					{Label: "ために"},
					{Label: "そうに"},
				},
				CorrectIndex:    0,
				ExplanationHTML: "<p>Pola <strong>～ようになる</strong> menyatakan perubahan kemampuan/keadaan (menjadi bisa membaca kanji).</p>",
				PointsWeight:    1,
			},
			{
				Section:    SectionBunpou,
				MondaiType: MondaiNarabekae,
				PromptText: "★ に入るものは どれですか。弟は ＿＿ ＿＿ ★ ＿＿ 寝て しまった。",
				NarabekaeSlots: &NarabekaeSlots{
					Prefix:   "弟は ",
					Suffix:   " 寝て しまった。",
					StarSlot: 2,
				},
				Options: []QuestionOptionInput{
					{Label: "テレビを"},
					{Label: "まま"},
					{Label: "つけた"},
					{Label: "部屋で"},
				},
				CorrectIndex:    2,
				ExplanationHTML: "<p>Urutan yang benar: 弟は <strong>部屋で</strong>(3) <strong>テレビを</strong>(0) <strong>つけた</strong>(2=★) <strong>まま</strong>(1) 寝て しまった。Pola <em>V-た + まま</em> (ketiduran dalam keadaan TV masih menyala).</p>",
				PointsWeight:    1.5,
			},
			{
				Section:     SectionDokkai,
				MondaiType:  MondaiNaiyouRikaiChuubun,
				StimulusKey: "n4_dokkai_1",
				PromptText:  "田中さんは 水曜日までに 何を しなければ なりませんか。",
				Options: []QuestionOptionInput{
					{Label: "レストランを 予約する"},
					{Label: "送別会に 参加できるか メールで 伝える"},
					{Label: "山田さんに プレゼントを 買う"},
					{Label: "土曜日の 午後６時に 駅で 待つ"},
				},
				CorrectIndex:    1,
				ExplanationHTML: "<p>Tertulis: 「さんか できる か どうか、水曜日までに メールで 知らせて ください」 (beritahu lewat email paling lambat Rabu apakah bisa ikut).</p>",
				PointsWeight:    2,
			},
			{
				Section:     SectionDokkai,
				MondaiType:  MondaiJouhouKensaku,
				StimulusKey: "n4_dokkai_1",
				PromptText:  "送別会は どこで、何時から 開かれますか。",
				Options: []QuestionOptionInput{
					{Label: "駅前のレストラン「みどり」・午後６時から"},
					{Label: "会社の会議室・午後６時から"},
					{Label: "駅前のレストラン「みどり」・午後５時から"},
					{Label: "佐藤さんの家・午後６時から"},
				},
				CorrectIndex:    0,
				ExplanationHTML: "<p>Tertulis: 「場所は 駅前の レストラン『みどり』で、時間は 午後６時からです」.</p>",
				PointsWeight:    2,
			},

			// --- Session 3: Choukai ---
			{
				Section:    SectionChoukai,
				MondaiType: MondaiPointRikai,
				PromptText: "男の人は どうして 電車に おくれましたか。",
				Options: []QuestionOptionInput{
					{Label: "ねぼうしたから"},
					{Label: "バスが なかなか 来なかったから"},
					{Label: "さいふを わすれて 家に 戻ったから"},
					{Label: "道を まちがえたから"},
				},
				CorrectIndex:    2,
				ExplanationHTML: "<p>Pria mengatakan ia sempat lupa dompet sehingga harus kembali ke rumah mengambilnya (「さいふを わすれて、家へ とりに もどったんです」).</p>",
				PointsWeight:    2,
				AudioPauseSec:   10,
				AudioScript: []listening.ScriptTurn{
					{Speaker: "女の人", Voice: "ja-JP-NanamiNeural", Text: "あれ、森さん、おそかったですね。ねぼうしたんですか。", PauseMs: 400},
					{Speaker: "男の人", Voice: "ja-JP-KeitaNeural", Text: "いいえ、駅まで 行ったんですが、さいふを わすれて、家へ とりに もどったんです。それで 電車に おくれて しまいました。", PauseMs: 300},
				},
			},
			{
				Section:    SectionChoukai,
				MondaiType: MondaiSokujiOutou,
				PromptText: "会話の 返事として 最も よい ものを 一つ 選んで ください。",
				Options: []QuestionOptionInput{
					{Label: "1", ScriptText: "はい、ぜひ お願いします。", Voice: "ja-JP-NanamiNeural"},
					{Label: "2", ScriptText: "こちらこそ、しつれいしました。", Voice: "ja-JP-NanamiNeural"},
					{Label: "3", ScriptText: "いいえ、もう 帰りました。", Voice: "ja-JP-NanamiNeural"},
				},
				CorrectIndex:    0,
				ExplanationHTML: "<p>Ketika ditawari bantuan 「重いですね。持ちましょうか」, jawaban alami untuk menerima adalah <strong>はい、ぜひ お願いします</strong>.</p>",
				PointsWeight:    2,
				AudioPauseSec:   8,
				AudioScript: []listening.ScriptTurn{
					{Speaker: "男の人", Voice: "ja-JP-KeitaNeural", Text: "その にもつ、重そうですね。いっしょに 持ちましょうか。", PauseMs: 600},
				},
			},
		},
	}
}
