package auth

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// issuer is a stand-in for m1ngsama ID that serves a JWKS and signs ID tokens.
type issuer struct {
	srv *httptest.Server
	key ed25519.PrivateKey
	kid string
}

func newIssuer(t *testing.T) *issuer {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	is := &issuer{key: priv, kid: "k1"}
	is.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oidc/jwks" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
			{Key: pub, KeyID: is.kid, Algorithm: string(jose.EdDSA), Use: "sig"},
		}})
	}))
	t.Cleanup(is.srv.Close)
	return is
}

func (is *issuer) sign(t *testing.T, claims map[string]any) string {
	t.Helper()
	signer, err := jose.NewSigner(
		jose.SigningKey{Algorithm: jose.EdDSA, Key: jose.JSONWebKey{Key: is.key, KeyID: is.kid}},
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := jwt.Signed(signer).Claims(claims).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func (is *issuer) claims(nonce string) map[string]any {
	now := time.Now()
	return map[string]any{
		"iss": is.srv.URL, "aud": "stoa", "sub": "user-1", "name": "Ada",
		"nonce": nonce, "iat": now.Unix(), "exp": now.Add(2 * time.Minute).Unix(),
	}
}

// signIn runs /auth/start against a, then posts token to the callback as the IdP's
// hand-off page would, with token built from the state and nonce the start redirect carried.
func signIn(t *testing.T, a *Auth, token func(state, nonce string) (string, string)) (*http.Response, *cookiejar.Jar, *httptest.Server) {
	t.Helper()
	mux := http.NewServeMux()
	a.Register(mux)
	mux.HandleFunc("GET /r/team", func(w http.ResponseWriter, r *http.Request) {
		id, ok := a.Session(r)
		_, _ = io.WriteString(w, map[bool]string{true: "signed in as " + id.Name, false: "guest"}[ok])
	})
	app := httptest.NewServer(mux)
	t.Cleanup(app.Close)
	a.cfg.Origin = app.URL
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	res, err := client.Get(app.URL + "/auth/start?return=/r/team")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	loc, err := url.Parse(res.Header.Get("Location"))
	if err != nil || res.StatusCode != http.StatusFound {
		t.Fatalf("start = %d %q, want a redirect to the issuer", res.StatusCode, res.Header.Get("Location"))
	}
	q := loc.Query()
	if q.Get("client_id") != "stoa" || q.Get("redirect_uri") != app.URL+"/auth/callback" {
		t.Fatalf("start redirect query = %v, want client stoa and callback %s/auth/callback", q, app.URL)
	}
	idToken, state := token(q.Get("state"), q.Get("nonce"))
	client.CheckRedirect = nil
	res, err = client.PostForm(app.URL+"/auth/callback", url.Values{"id_token": {idToken}, "state": {state}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	return res, jar, app
}

func newAuth(t *testing.T, is *issuer) *Auth {
	t.Helper()
	a, err := New(Config{Issuer: is.srv.URL, Origin: "http://placeholder.test", Key: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func body(t *testing.T, res *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSignInSetsSessionAndReturns(t *testing.T) {
	is := newIssuer(t)
	res, _, _ := signIn(t, newAuth(t, is), func(state, nonce string) (string, string) {
		return is.sign(t, is.claims(nonce)), state
	})
	if got := body(t, res); res.StatusCode != http.StatusOK || got != "signed in as Ada" {
		t.Errorf("after sign-in, return page = %d %q, want 200 signed in as Ada", res.StatusCode, got)
	}
}

func TestSignInRejects(t *testing.T) {
	is := newIssuer(t)
	other := newIssuer(t)
	tests := []struct {
		name  string
		token func(state, nonce string) (string, string)
	}{
		{"wrong state", func(_, nonce string) (string, string) { return is.sign(t, is.claims(nonce)), "forged" }},
		{"wrong nonce", func(state, _ string) (string, string) { return is.sign(t, is.claims("replayed")), state }},
		{"other audience", func(state, nonce string) (string, string) {
			c := is.claims(nonce)
			c["aud"] = "chan"
			return is.sign(t, c), state
		}},
		{"other issuer", func(state, nonce string) (string, string) {
			c := is.claims(nonce)
			c["iss"] = "https://evil.example"
			return is.sign(t, c), state
		}},
		{"expired", func(state, nonce string) (string, string) {
			c := is.claims(nonce)
			c["exp"] = time.Now().Add(-time.Minute).Unix()
			return is.sign(t, c), state
		}},
		{"no expiry", func(state, nonce string) (string, string) {
			c := is.claims(nonce)
			delete(c, "exp")
			return is.sign(t, c), state
		}},
		{"access token", func(state, nonce string) (string, string) {
			c := is.claims(nonce)
			c["token_use"] = "access"
			return is.sign(t, c), state
		}},
		{"no subject", func(state, nonce string) (string, string) {
			c := is.claims(nonce)
			delete(c, "sub")
			return is.sign(t, c), state
		}},
		{"signed by another key", func(state, nonce string) (string, string) {
			return other.sign(t, is.claims(nonce)), state
		}},
		{"not a JWT", func(state, _ string) (string, string) { return "x.y.z", state }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, jar, app := signIn(t, newAuth(t, is), tt.token)
			if res.StatusCode != http.StatusBadRequest {
				t.Errorf("callback = %d, want 400", res.StatusCode)
			}
			u, _ := url.Parse(app.URL)
			for _, c := range jar.Cookies(u) {
				if c.Name == sessionCookie {
					t.Errorf("callback set a session cookie")
				}
			}
		})
	}
}

func TestCallbackWithoutStartIsRefused(t *testing.T) {
	is := newIssuer(t)
	a := newAuth(t, is)
	mux := http.NewServeMux()
	a.Register(mux)
	app := httptest.NewServer(mux)
	defer app.Close()
	res, err := http.PostForm(app.URL+"/auth/callback", url.Values{"id_token": {is.sign(t, is.claims(""))}, "state": {""}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusBadRequest {
		t.Errorf("callback with no state cookie = %d, want 400", res.StatusCode)
	}
}

func TestSessionCookieCannotBeForged(t *testing.T) {
	a := newAuth(t, newIssuer(t))
	other := sealer{key: []byte(strings.Repeat("x", 32))}
	forged := seal(other, Identity{Sub: "admin", Name: "Admin"}, time.Now().Add(time.Hour))
	expired := seal(a.seal, Identity{Sub: "user-1"}, time.Now().Add(-time.Second))
	for name, value := range map[string]string{"other key": forged, "expired": expired, "garbage": "abc"} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: value})
		if id, ok := a.Session(r); ok {
			t.Errorf("%s cookie gave session %+v, want none", name, id)
		}
	}
}

func TestSafeReturn(t *testing.T) {
	for in, want := range map[string]string{
		"/r/team":              "/r/team",
		"":                     "/",
		"https://evil.example": "/",
		"//evil.example":       "/",
		"/\\evil.example":      "/",
		"/r/a\r\nSet-Cookie:x": "/",
	} {
		if got := safeReturn(in); got != want {
			t.Errorf("safeReturn(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSignOutNeedsSameOrigin(t *testing.T) {
	a := newAuth(t, newIssuer(t))
	a.cfg.Origin = "https://meet.example"
	for origin, want := range map[string]int{"https://meet.example": http.StatusOK, "https://evil.example": http.StatusForbidden, "": http.StatusForbidden} {
		r := httptest.NewRequest(http.MethodPost, "/auth/sign-out", nil)
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		a.signOut(w, r)
		if w.Code != want {
			t.Errorf("sign-out from origin %q = %d, want %d", origin, w.Code, want)
		}
	}
}
