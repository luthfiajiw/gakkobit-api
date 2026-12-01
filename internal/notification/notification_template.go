package notification

import (
	"fmt"
	"html"
	"net/url"
	"strings"
)

type RenderedReminderEmail struct {
	Subject                string
	TextBody               string
	HTMLBody               string
	ReviewURL              string
	UnsubscribeURL         string
	OneClickUnsubscribeURL string
}

func RenderDailyReminderEmail(appBaseURL string, candidate ReminderCandidate, unsubscribeToken string) RenderedReminderEmail {
	base := strings.TrimRight(strings.TrimSpace(appBaseURL), "/")
	if base == "" {
		base = "http://localhost:5173"
	}
	escapedToken := url.QueryEscape(unsubscribeToken)
	reviewURL := base + "/review"
	unsubscribeURL := base + "/notifications/unsubscribe?token=" + escapedToken
	oneClickUnsubscribeURL := base + "/api/v1/notifications/unsubscribe?token=" + escapedToken

	name := strings.TrimSpace(candidate.DisplayName)
	if name == "" {
		name = "Pelajar Gakkobit"
	}

	var subject, headline, summaryLine string
	switch {
	case candidate.StreakAtRisk && candidate.DueCount >= MinDueForReminder:
		subject = fmt.Sprintf("Streak %d hari Anda akan berakhir malam ini & %d kata menunggu! - Gakkobit", candidate.CurrentStreak, candidate.DueCount)
		headline = fmt.Sprintf("Jangan biarkan streak %d hari Anda terputus!", candidate.CurrentStreak)
		summaryLine = fmt.Sprintf("Anda memiliki %d kata yang jatuh tempo untuk direview hari ini. Selesaikan review singkat sekarang untuk menjaga streak %d hari Anda tetap menyala.", candidate.DueCount, candidate.CurrentStreak)
	case candidate.StreakAtRisk:
		subject = fmt.Sprintf("Streak %d hari Anda akan berakhir malam ini! - Gakkobit", candidate.CurrentStreak)
		headline = fmt.Sprintf("Pertahankan streak %d hari Anda hari ini!", candidate.CurrentStreak)
		summaryLine = fmt.Sprintf("Anda belum mencatat aktivitas belajar hari ini. Luangkan beberapa menit untuk review kosakata atau pelajaran agar streak %d hari Anda tetap aman.", candidate.CurrentStreak)
	default:
		subject = fmt.Sprintf("Ada %d kata yang perlu direview hari ini - Gakkobit", candidate.DueCount)
		headline = fmt.Sprintf("Ada %d kata menunggu giliran review Anda", candidate.DueCount)
		summaryLine = fmt.Sprintf("Waktu terbaik untuk memperkuat ingatan jangka panjang adalah saat kartu jatuh tempo. Yuk selesaikan %d kartu review Anda hari ini.", candidate.DueCount)
	}

	textBody := fmt.Sprintf(
		"Halo %s,\n\n%s\n\n%s\n\nMulai Review Sekarang: %s\n\n---\nTidak ingin menerima pengingat email harian? Berhenti berlangganan dalam satu klik:\n%s\n\nSalam,\nTim Gakkobit",
		name,
		headline,
		summaryLine,
		reviewURL,
		unsubscribeURL,
	)

	escapedName := html.EscapeString(name)
	escapedHeadline := html.EscapeString(headline)
	escapedSummary := html.EscapeString(summaryLine)
	escapedReviewURL := html.EscapeString(reviewURL)
	escapedUnsubURL := html.EscapeString(unsubscribeURL)

	htmlBody := fmt.Sprintf(`<div style="font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; max-width: 520px; margin: 0 auto; padding: 32px 24px; border: 1px solid #e5e7eb; border-radius: 12px; background-color: #ffffff;">
	<div style="text-align: center; margin-bottom: 20px;">
		<span style="font-size: 22px; font-weight: 800; color: #111827; letter-spacing: -0.5px;">Gakkobit</span>
	</div>
	<h2 style="color: #111827; font-size: 20px; font-weight: 700; margin: 0 0 12px; text-align: center;">%s</h2>
	<p style="color: #374151; font-size: 14px; line-height: 1.6; margin: 0 0 12px;">Halo <strong>%s</strong>,</p>
	<p style="color: #4b5563; font-size: 14px; line-height: 1.6; margin: 0 0 24px;">%s</p>
	<div style="text-align: center; margin: 0 0 28px;">
		<a href="%s" style="display: inline-block; background-color: #111827; color: #ffffff; text-decoration: none; font-size: 14px; font-weight: 600; padding: 12px 24px; border-radius: 8px;">Mulai Review Sekarang</a>
	</div>
	<hr style="border: none; border-top: 1px solid #f3f4f6; margin: 24px 0;" />
	<p style="color: #9ca3af; font-size: 12px; line-height: 1.5; text-align: center; margin: 0;">
		Anda menerima email ini karena pengingat belajar harian Gakkobit aktif.
		<a href="%s" style="color: #6b7280; text-decoration: underline;">Berhenti berlangganan pengingat email</a>.
	</p>
</div>`, escapedHeadline, escapedName, escapedSummary, escapedReviewURL, escapedUnsubURL)

	return RenderedReminderEmail{
		Subject:                subject,
		TextBody:               textBody,
		HTMLBody:               htmlBody,
		ReviewURL:              reviewURL,
		UnsubscribeURL:         unsubscribeURL,
		OneClickUnsubscribeURL: oneClickUnsubscribeURL,
	}
}
