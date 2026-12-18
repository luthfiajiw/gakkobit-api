package certificate

import (
	"bytes"
	_ "embed"
	"errors"
	"strings"
	"time"

	"github.com/go-pdf/fpdf"
	"github.com/skip2/go-qrcode"
)

//go:embed fonts/NotoSansJP-Regular.ttf
var japaneseFont []byte

//go:embed fonts/gakkobit-logo.png
var logo []byte

func renderPDF(d Document, verificationURL string, preview bool) ([]byte, error) {
	pdf := fpdf.New("L", "mm", "A4", "")
	pdf.SetMargins(0, 0, 0)
	pdf.SetAutoPageBreak(false, 0)
	pdf.SetTitle("Gakkobit Course Completion", false)
	pdf.SetAuthor("Gakkobit", false)
	pdf.AddUTF8FontFromBytes("Noto", "", japaneseFont)
	pdf.AddPage()

	pdf.SetFillColor(250, 248, 239)
	pdf.Rect(0, 0, 297, 210, "F")
	pdf.SetDrawColor(143, 98, 44)
	pdf.SetLineWidth(0.6)
	pdf.Rect(9, 9, 279, 192, "D")
	pdf.SetLineWidth(0.2)
	pdf.Rect(11, 11, 275, 188, "D")

	center := func(y, size float64, value string) {
		pdf.SetFont("Noto", "", size)
		for pdf.GetStringWidth(value) > 251 && size > 5 {
			size -= 0.5
			pdf.SetFontSize(size)
		}
		pdf.SetXY(12, y)
		pdf.MultiCell(273, 8, value, "", "C", false)
	}
	logoOptions := fpdf.ImageOptions{ImageType: "PNG"}
	pdf.RegisterImageOptionsReader("gakkobit", logoOptions, bytes.NewReader(logo))
	pdf.ImageOptions("gakkobit", 130, 20, 37, 0, false, logoOptions, 0, "")
	pdf.SetTextColor(22, 34, 58)
	center(39, 25, "Certificate of Course Completion")
	center(50, 17, "コース修了証明書")
	center(68, 11, "Gakkobit certifies that / 以下の受講者が")
	center(82, 29, d.Recipient)
	pdf.Line(49, 96, 248, 96)
	center(103, 11, "has completed the following course / 以下のコースを修了しました")
	center(117, 22, strings.Join(strings.Fields(d.Title), " "))
	if d.Assessment != nil && *d.Assessment {
		center(134, 11, "Passed the required internal assessments / コース内の必須試験に合格")
	}

	pdf.SetFont("Noto", "", 10)
	pdf.SetXY(22, 153)
	pdf.Cell(189, 8, "Course completed / 修了日   "+d.CompletedAt.Format(time.DateOnly))
	if preview {
		pdf.SetTextColor(158, 55, 52)
		center(164, 22, "PREVIEW / 見本")
	} else {
		if d.IssuedAt == nil {
			return nil, errors.New("issuance date is required")
		}
		pdf.SetXY(22, 164)
		pdf.Cell(189, 8, "Issued / 発行日   "+d.IssuedAt.Format(time.DateOnly))
		pdf.SetXY(22, 175)
		pdf.Cell(189, 8, "Verification code / 確認コード   "+d.Code)
		png, err := qrcode.Encode(verificationURL, qrcode.Medium, 320)
		if err != nil {
			return nil, err
		}
		image := fpdf.ImageOptions{ImageType: "PNG"}
		pdf.RegisterImageOptionsReader("verify", image, bytes.NewReader(png))
		pdf.ImageOptions("verify", 238, 149, 38, 38, false, image, 0, "")
	}
	var content bytes.Buffer
	if err := pdf.Output(&content); err != nil {
		return nil, err
	}
	if content.Len() > 2_000_000 {
		return nil, errors.New("certificate exceeds PDF size limit")
	}
	return content.Bytes(), nil
}
