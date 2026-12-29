package auth

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

func TestNBTCAOrigins(t *testing.T) {
	cfg := Config{Origin: "https://meet.nbtca.space", NBTCAClientID: "client", Key: make([]byte, 32)}
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	a.start(w, httptest.NewRequest("GET", "/auth/start", nil))
	loc, err := w.Result().Location()
	if err != nil || loc.Host != "auth.app.nbtca.space" || loc.Path != "/oidc/auth" {
		t.Fatalf("unexpected NBTCA endpoint %v, %v", loc, err)
	}
	c := w.Result().Cookies()[0]
	if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
		t.Error("state cookie needs Secure, HttpOnly and SameSite=Lax")
	}
	for _, bad := range []struct{ origin, issuer, client string }{
		{cfg.Origin, nbtcaOrigin, ""},
		{"http://meet.example", nbtcaOrigin, "client"},
		{cfg.Origin, "http://localhost:8080", "client"},
		{cfg.Origin, "https://example.com", "client"},
		{cfg.Origin + "?query", nbtcaOrigin, "client"},
	} {
		if _, err := New(Config{Origin: bad.origin, Issuer: bad.issuer, NBTCAClientID: bad.client, Key: cfg.Key}); err == nil {
			t.Errorf("accepted invalid configuration %+v", bad)
		}
	}
}

func TestNBTCARejectsInvalidCallbacks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oidc/token" || r.PostFormValue("code") != "redirect" {
			t.Errorf("unexpected exchange or redirect to %s", r.URL.Path)
		}
		http.Redirect(w, r, "/unexpected", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	cfg := Config{Origin: "http://localhost", Issuer: srv.URL, NBTCAClientID: "client", Key: make([]byte, 32)}
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	a.Register(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/auth/start", nil))
	loc, err := w.Result().Location()
	if err != nil {
		t.Fatal(err)
	}
	state := "state=" + loc.Query().Get("state")
	valid := state + "&iss=" + url.QueryEscape(srv.URL+"/oidc")
	for query, want := range map[string]int{
		"state=wrong&code=x":                                     400,
		state + "&code=x":                                        400,
		state + "&iss=other&code=x":                              400,
		valid + "&iss=other&code=x":                              400,
		valid + "&state=other&code=x":                            400,
		valid + "&code=x&code=y":                                 400,
		valid + "&code=x&error=denied&error_description=private": 400,
		valid:                    400,
		valid + "&code=redirect": 502,
	} {
		r := httptest.NewRequest("GET", "/auth/callback?"+query, nil)
		r.AddCookie(w.Result().Cookies()[0])
		out := httptest.NewRecorder()
		mux.ServeHTTP(out, r)
		cookies := out.Result().Cookies()
		if out.Code != want || len(cookies) != 1 || cookies[0].Name != stateCookie || cookies[0].MaxAge >= 0 || strings.Contains(out.Body.String(), "private") {
			t.Errorf("callback %s = %d %s, want %d and only a cleared state cookie", query, out.Code, out.Body, want)
		}
	}
}

func TestNBTCAIDToken(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES384, Key: jose.JSONWebKey{Key: key, KeyID: "k"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(Config{Origin: "https://meet.example", NBTCAClientID: "client", Key: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	a.verify.keys.Keys = []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k"}}
	for field, value := range map[string]any{
		"username": "Ada", "nonce": "other", "iss": nbtcaOrigin, "aud": "other", "azp": "other",
		"iat": nil, "exp": 1, "sub": "", "audiences": []string{"client", "other"},
	} {
		t.Run(field, func(t *testing.T) {
			claims := map[string]any{"iss": nbtcaOrigin + "/oidc", "sub": "123", "aud": "client", "nonce": "ok",
				"iat": time.Now().Unix(), "exp": time.Now().Add(time.Minute).Unix()}
			if field == "audiences" {
				field = "aud"
			}
			claims[field] = value
			raw, err := jwt.Signed(signer).Claims(claims).Serialize()
			if err != nil {
				t.Fatal(err)
			}
			id, err := a.verify.verify(t.Context(), raw, "ok")
			if field == "username" {
				if err != nil || id.Name != "Ada" {
					t.Fatalf("expected username as display name, got %+v, %v", id, err)
				}
			} else if err == nil {
				t.Errorf("accepted invalid %s claim", field)
			}
		})
	}
}
