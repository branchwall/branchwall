package github

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// parsePrivateKey accepts an RSA key in PKCS#1 ("RSA PRIVATE KEY", what
// GitHub hands out) or PKCS#8 ("PRIVATE KEY") PEM.
func parsePrivateKey(pemBytes []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, errors.New("github: private key: no PEM block found")
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("github: private key: not PKCS#1 or PKCS#8: %w", err)
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("github: private key: want RSA, got %T", k)
	}
	return rk, nil
}

// appJWTLifetime is how long an App JWT is valid. GitHub allows at most 10
// minutes; 9 leaves room for clock drift.
const appJWTLifetime = 9 * time.Minute

// signAppJWT makes the RS256 JWT a GitHub App uses to authenticate as itself.
// iat is backdated 60 s against clock skew, as GitHub recommends.
func signAppJWT(key *rsa.PrivateKey, appID int64, now time.Time) (token string, exp time.Time, err error) {
	enc := base64.RawURLEncoding
	exp = now.Add(appJWTLifetime)
	claims, err := json.Marshal(struct {
		IAT int64  `json:"iat"`
		EXP int64  `json:"exp"`
		ISS string `json:"iss"`
	}{now.Add(-60 * time.Second).Unix(), exp.Unix(), strconv.FormatInt(appID, 10)})
	if err != nil {
		return "", time.Time{}, err
	}
	signing := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(nil, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", time.Time{}, err
	}
	return signing + "." + enc.EncodeToString(sig), exp, nil
}
