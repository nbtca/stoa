package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// sealer signs small JSON values for cookies with HMAC-SHA256. The values are readable
// by the browser; they must not hold secrets.
type sealer struct {
	key     []byte
	context string
}

type sealed[T any] struct {
	Value   T     `json:"v"`
	Expires int64 `json:"e"`
}

func seal[T any](s sealer, v T, expires time.Time) string {
	body, err := json.Marshal(sealed[T]{Value: v, Expires: expires.Unix()})
	if err != nil {
		panic(err)
	}
	b := base64.RawURLEncoding.EncodeToString(body)
	return b + "." + s.sign(b)
}

var errBadCookie = errors.New("cookie is invalid or expired")

func unseal[T any](s sealer, cookie string, now time.Time) (T, error) {
	var zero T
	b, sig, ok := strings.Cut(cookie, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(s.sign(b))) {
		return zero, errBadCookie
	}
	body, err := base64.RawURLEncoding.DecodeString(b)
	if err != nil {
		return zero, errBadCookie
	}
	var v sealed[T]
	if err := json.Unmarshal(body, &v); err != nil || now.Unix() >= v.Expires {
		return zero, errBadCookie
	}
	return v.Value, nil
}

func (s sealer) sign(b string) string {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(s.context))
	m.Write([]byte(b))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}
