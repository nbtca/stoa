// Package auth signs people in through m1ngsama ID or NBTCA and keeps their session in a signed cookie.
package auth

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// Identity is a person authenticated by the configured provider.
type Identity struct {
	// Session returns an issuer-specific Sub for room ownership.
	Sub  string `json:"sub"`
	Name string `json:"name"`
}

type idClaims struct {
	jwt.Claims
	Name              string  `json:"name"`
	PreferredUsername string  `json:"preferred_username"`
	Username          string  `json:"username"`
	AuthorizedParty   string  `json:"azp"`
	Nonce             string  `json:"nonce"`
	TokenUse          *string `json:"token_use"`
}

// jwksRefresh bounds how often an unknown key ID makes the verifier fetch the key set again.
const jwksRefresh = time.Minute

// verifier checks ID tokens from one issuer for one audience against the issuer's JWKS.
type verifier struct {
	issuer, audience, jwksURL string
	algorithms                []jose.SignatureAlgorithm
	nbtca                     bool
	client                    *http.Client
	now                       func() time.Time

	mu      sync.Mutex
	keys    jose.JSONWebKeySet
	fetched time.Time
}

func newVerifier(cfg Config) *verifier {
	v := &verifier{
		issuer: cfg.Issuer, audience: "stoa", jwksURL: cfg.Issuer + "/oidc/jwks",
		client: cfg.Client, algorithms: []jose.SignatureAlgorithm{jose.EdDSA},
	}
	if cfg.NBTCAClientID != "" {
		v.nbtca = true
		v.issuer += "/oidc"
		v.audience = cfg.NBTCAClientID
		v.algorithms = []jose.SignatureAlgorithm{jose.RS256, jose.PS256, jose.ES384}
	}
	return v
}

func (v *verifier) verify(ctx context.Context, raw, nonce string) (Identity, error) {
	tok, err := jwt.ParseSigned(raw, v.algorithms)
	if err != nil {
		return Identity{}, fmt.Errorf("parse ID token: %w", err)
	}
	if len(tok.Headers) != 1 {
		return Identity{}, errors.New("ID token must have one signature")
	}
	key, err := v.key(ctx, tok.Headers[0].KeyID)
	if err != nil {
		return Identity{}, err
	}
	var c idClaims
	if err := tok.Claims(key, &c); err != nil {
		return Identity{}, fmt.Errorf("verify ID token: %w", err)
	}
	if err := c.ValidateWithLeeway(jwt.Expected{
		Issuer:      v.issuer,
		AnyAudience: jwt.Audience{v.audience},
		Time:        v.now(),
	}, 30*time.Second); err != nil {
		return Identity{}, fmt.Errorf("verify ID token: %w", err)
	}
	if v.nbtca {
		if len(c.Audience) != 1 || (c.AuthorizedParty != "" && c.AuthorizedParty != v.audience) {
			return Identity{}, errors.New("ID token is for another client")
		}
		if c.IssuedAt == nil {
			return Identity{}, errors.New("ID token has no issue time")
		}
	}
	if c.Expiry == nil {
		return Identity{}, errors.New("ID token has no expiry")
	}
	if c.TokenUse != nil {
		return Identity{}, errors.New("an access token is not an ID token")
	}
	if nonce == "" || c.Nonce != nonce {
		return Identity{}, errors.New("ID token nonce does not match this sign-in")
	}
	if c.Subject == "" {
		return Identity{}, errors.New("ID token has no subject")
	}
	name := cmp.Or(c.Name, c.PreferredUsername)
	if v.nbtca {
		name = cmp.Or(strings.TrimSpace(c.Name), strings.TrimSpace(c.Username), strings.TrimSpace(c.PreferredUsername), "已登录用户")
	}
	return Identity{Sub: c.Subject, Name: name}, nil
}

func (v *verifier) key(ctx context.Context, kid string) (*jose.JSONWebKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if k := v.keys.Key(kid); len(k) > 0 {
		return &k[0], nil
	}
	if v.now().Sub(v.fetched) < jwksRefresh {
		return nil, fmt.Errorf("unknown ID token key %q", kid)
	}
	keys, err := v.fetch(ctx)
	if err != nil {
		return nil, err
	}
	v.keys, v.fetched = keys, v.now()
	if k := v.keys.Key(kid); len(k) > 0 {
		return &k[0], nil
	}
	return nil, fmt.Errorf("unknown ID token key %q", kid)
}

func (v *verifier) fetch(ctx context.Context) (jose.JSONWebKeySet, error) {
	var keys jose.JSONWebKeySet
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.jwksURL, nil)
	if err != nil {
		return keys, err
	}
	res, err := v.client.Do(req)
	if err != nil {
		return keys, fmt.Errorf("fetch JWKS: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return keys, fmt.Errorf("fetch JWKS: %s answered %s", v.jwksURL, res.Status)
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, res.Body, 1<<20)).Decode(&keys); err != nil {
		return keys, fmt.Errorf("decode JWKS: %w", err)
	}
	return keys, nil
}
