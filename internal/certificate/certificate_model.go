package certificate

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	errInvalid  = errors.New("Nama, kursus, atau persetujuan tidak valid.")
	errLocked   = errors.New("Selesaikan semua modul wajib untuk membuat sertifikat.")
	errConflict = errors.New("Status sertifikat tidak memungkinkan tindakan ini.")
	errDisabled = errors.New("Penerbitan sertifikat sedang dinonaktifkan.")
)

type Document struct {
	ID          uuid.UUID  `json:"id"`
	CourseID    uuid.UUID  `json:"course_id"`
	Code        string     `json:"certificate_code"`
	Recipient   string     `json:"recipient_name"`
	Title       string     `json:"course_title"`
	Level       string     `json:"course_level"`
	Assessment  *bool      `json:"assessment_passed"`
	CompletedAt time.Time  `json:"completed_at"`
	IssuedAt    *time.Time `json:"issued_at"`
	Status      string     `json:"status"`
}

type Verification struct {
	Status      string     `json:"status"`
	Valid       bool       `json:"valid"`
	Code        string     `json:"certificate_code"`
	Issuer      string     `json:"issuer"`
	Recipient   string     `json:"recipient_name,omitempty"`
	Title       string     `json:"course_title,omitempty"`
	Level       string     `json:"course_level,omitempty"`
	Assessment  *bool      `json:"assessment_passed,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	IssuedAt    *time.Time `json:"issued_at,omitempty"`
}

type IssueInput struct {
	CourseID  uuid.UUID `json:"course_id"`
	Recipient string    `json:"recipient_name"`
	Confirmed bool      `json:"name_confirmed"`
	Consent   bool      `json:"verification_consent"`
}

type Eligibility struct {
	Eligible      bool       `json:"eligible"`
	CourseTitle   string     `json:"course_title"`
	Status        string     `json:"status"`
	CertificateID *uuid.UUID `json:"certificate_id"`
}

type AvailableCourse struct {
	CourseID    uuid.UUID `json:"course_id"`
	Title       string    `json:"course_title"`
	CompletedAt time.Time `json:"completed_at"`
}
