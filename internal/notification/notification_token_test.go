package notification

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestUnsubscribeTokenGenerateAndVerify(t *testing.T) {
	secret := "test-hmac-secret-123"
	userID := uuid.New()
	issuedAt := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)

	token, err := GenerateUnsubscribeToken(secret, userID, issuedAt)
	if err != nil {
		t.Fatalf("GenerateUnsubscribeToken() error = %v", err)
	}

	// Valid within 90 days
	gotID, err := VerifyUnsubscribeToken(secret, token, issuedAt.Add(89*24*time.Hour))
	if err != nil {
		t.Fatalf("VerifyUnsubscribeToken() error = %v", err)
	}
	if gotID != userID {
		t.Fatalf("userID = %v; want %v", gotID, userID)
	}

	// Tampered signature rejected
	parts := strings.Split(token, ".")
	tampered := parts[0] + "." + parts[1][:len(parts[1])-1] + "X"
	if tampered == token {
		tampered = parts[0] + "." + parts[1][:len(parts[1])-1] + "Y"
	}
	if _, err := VerifyUnsubscribeToken(secret, tampered, issuedAt.Add(time.Hour)); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken for tampered signature, got %v", err)
	}

	// Tampered payload rejected
	if _, err := VerifyUnsubscribeToken(secret, "AAAA"+parts[0][4:]+"."+parts[1], issuedAt.Add(time.Hour)); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken for tampered payload, got %v", err)
	}

	// Wrong secret rejected
	if _, err := VerifyUnsubscribeToken("wrong-secret", token, issuedAt.Add(time.Hour)); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken for wrong secret, got %v", err)
	}

	// Expired (> 90 days) rejected
	if _, err := VerifyUnsubscribeToken(secret, token, issuedAt.Add(90*24*time.Hour+time.Second)); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken for expired token, got %v", err)
	}

	// Empty secret rejected on generate
	if _, err := GenerateUnsubscribeToken("", userID, issuedAt); !errors.Is(err, ErrEmptySecret) {
		t.Fatalf("expected ErrEmptySecret, got %v", err)
	}
}
