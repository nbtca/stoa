package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
)

func localOrigin(origin string) bool {
	u, _ := url.Parse(origin)
	return u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()
}

func challenge(verifier string) string {
	hash := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(hash[:])
}

func (a *Auth) exchange(ctx context.Context, code, verifier string) (string, error) {
	form := url.Values{
		"client_id":     {a.cfg.NBTCAClientID},
		"code":          {code},
		"code_verifier": {verifier},
		"grant_type":    {"authorization_code"},
		"redirect_uri":  {a.cfg.Origin + "/auth/callback"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.Issuer+"/oidc/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := a.cfg.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token endpoint returned HTTP %d", res.StatusCode)
	}
	var token struct {
		IDToken string `json:"id_token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, res.Body, 1<<20)).Decode(&token); err != nil {
		return "", errors.New("invalid token response")
	}
	if token.IDToken == "" {
		return "", errors.New("missing ID token")
	}
	return token.IDToken, nil
}
