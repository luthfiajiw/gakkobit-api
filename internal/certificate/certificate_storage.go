package certificate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/google/uuid"
)

type certificateBlob struct {
	Data     []byte
	Bucket   *string
	Path     *string
	Checksum string
}

func checksum(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func (s *Service) persist(ctx context.Context, d Document, pdf []byte) (certificateBlob, error) {
	blob := certificateBlob{Checksum: checksum(pdf)}
	if s.bucket == "" {
		blob.Data = pdf
		return blob, nil
	}
	if s.storage == nil {
		return certificateBlob{}, errors.New("certificate storage is unavailable")
	}

	path := "certificates/" + d.ID.String() + "/certificate.pdf"
	if err := s.storage.Upload(ctx, s.bucket, path, "application/pdf", bytes.NewReader(pdf)); err != nil {
		// A previous attempt may have uploaded the object before its database transaction committed.
		if updateErr := s.storage.Replace(ctx, s.bucket, path, "application/pdf", bytes.NewReader(pdf)); updateErr != nil {
			return certificateBlob{}, errors.Join(err, updateErr)
		}
	}
	blob.Bucket, blob.Path = &s.bucket, &path
	return blob, nil
}

func (s *Service) download(ctx context.Context, user, id uuid.UUID) ([]byte, error) {
	blob, err := s.repo.download(ctx, user, id)
	if err != nil {
		return nil, err
	}
	if blob.Bucket != nil && blob.Path != nil {
		if s.storage == nil {
			return nil, errors.New("certificate storage is unavailable")
		}
		blob.Data, err = s.storage.ReadPrivate(ctx, *blob.Bucket, *blob.Path, 2_000_000)
		if err != nil {
			return nil, err
		}
	}
	if len(blob.Data) == 0 || checksum(blob.Data) != blob.Checksum {
		return nil, errors.New("invalid certificate checksum")
	}
	return blob.Data, nil
}
