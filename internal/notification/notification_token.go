package notification

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

const futureSkewAllowance = 5 * time.Minute

// GenerateUnsubscribeToken produces a stateless HMAC-SHA256 signed token
// formatted as base64url(userID|issuedAtUnix).base64url(mac).
func GenerateUnsubscribeToken(secret string, userID uuid.UUID, issuedAt time.Time) (string, error) {
	if strings.TrimSpace(secret) == "" || userID == uuid.Nil {
		return "", ErrEmptySecret
	}
	payload := fmt.Sprintf("%s|%d", userID.String(), issuedAt.UTC().Unix())
	encodedPayload := base64.RawURLEncoding.EncodeToString([]byte(payload))

	mac := computeTokenMAC(secret, encodedPayload)
	encodedMAC := base64.RawURLEncoding.EncodeToString(mac)
	return encodedPayload + "." + encodedMAC, nil
}

// VerifyUnsubscribeToken validates an HMAC-SHA256 unsubscribe token in constant time
// and enforces the 90-day TTL relative to now.
func VerifyUnsubscribeToken(secret, token string, now time.Time) (uuid.UUID, error) {
	if strings.TrimSpace(secret) == "" {
		return uuid.Nil, ErrInvalidToken
	}
	token = strings.TrimSpace(token)
	parts := strings.Split(token, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return uuid.Nil, ErrInvalidToken
	}

	gotMAC, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return uuid.Nil, ErrInvalidToken
	}
	expectedMAC := computeTokenMAC(secret, parts[0])
	if len(gotMAC) != len(expectedMAC) || subtle.ConstantTimeCompare(gotMAC, expectedMAC) != 1 {
		return uuid.Nil, ErrInvalidToken
	}

	rawPayload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return uuid.Nil, ErrInvalidToken
	}
	fields := strings.Split(string(rawPayload), "|")
	if len(fields) != 2 {
		return uuid.Nil, ErrInvalidToken
	}

	userID, err := uuid.Parse(fields[0])
	if err != nil || userID == uuid.Nil {
		return uuid.Nil, ErrInvalidToken
	}
	issuedUnix, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil {
		return uuid.Nil, ErrInvalidToken
	}
	issuedAt := time.Unix(issuedUnix, 0).UTC()
	nowUTC := now.UTC()

	if issuedAt.After(nowUTC.Add(futureSkewAllowance)) {
		return uuid.Nil, ErrInvalidToken
	}
	if nowUTC.Sub(issuedAt) > TokenTTL {
		return uuid.Nil, ErrInvalidToken
	}

	return userID, nil
}

func computeTokenMAC(secret, encodedPayload string) []byte {
	h := hmac.New(sha256.New, []byte(secret))
	_, _ = h.Write([]byte(encodedPayload))
	return h.Sum(nil)
}
