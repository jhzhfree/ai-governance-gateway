package provider

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type reviewPolicy struct {
	key              ed25519.PublicKey
	scope, directory string
}

type approvalReceipt struct {
	ticket  string
	expires time.Time
	digest  [32]byte
}

var reviewID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,79}$`)

func readReviewFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, ErrConfigurationInvalid
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, ErrConfigurationInvalid
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, ErrConfigurationInvalid
	}
	return b, nil
}

// WithSignedReview pins a reviewer's key at startup. Only the signed artifacts rotate.
func (m *Manager) WithSignedReview(scope, keyPath, directory string) (*Manager, error) {
	if !reviewID.MatchString(scope) || !filepath.IsAbs(directory) || !filepath.IsAbs(keyPath) {
		return nil, ErrConfigurationInvalid
	}
	data, err := readReviewFile(keyPath, 4096)
	if err != nil {
		return nil, err
	}
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "PUBLIC KEY" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, ErrConfigurationInvalid
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	key, ok := parsed.(ed25519.PublicKey)
	if err != nil || !ok {
		return nil, ErrConfigurationInvalid
	}
	copyManager := *m
	copyManager.review = &reviewPolicy{key, scope, directory}
	return &copyManager, nil
}

func (r *reviewPolicy) verify(revision int64, expected []byte) (approvalReceipt, error) {
	var receipt approvalReceipt
	path := filepath.Join(r.directory, fmt.Sprintf("%d.review", revision))
	raw, err := readReviewFile(path, (256<<10)+512)
	if err != nil {
		return receipt, err
	}
	sig, err := readReviewFile(path+".sig", ed25519.SignatureSize)
	if err != nil || !ed25519.Verify(r.key, raw, sig) {
		return receipt, ErrConfigurationInvalid
	}
	header, body, found := bytes.Cut(raw, []byte("\n"))
	fields := strings.Split(string(header), " ")
	if !found || len(fields) != 5 || fields[0] != "aigw-provider-v1" || fields[1] != r.scope || fields[2] != fmt.Sprint(revision) || !reviewID.MatchString(fields[4]) {
		return receipt, ErrConfigurationInvalid
	}
	expires, err := time.Parse(time.RFC3339, fields[3])
	if err != nil {
		return receipt, ErrConfigurationInvalid
	}
	cfg, err := DecodeConfig(body)
	if err != nil {
		return receipt, ErrConfigurationInvalid
	}
	normalized, err := json.Marshal(cfg)
	if err != nil || !bytes.Equal(normalized, expected) {
		return receipt, ErrConfigurationInvalid
	}
	return approvalReceipt{fields[4], expires, sha256.Sum256(raw)}, nil
}
