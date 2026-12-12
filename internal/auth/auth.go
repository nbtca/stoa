package auth

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	stateCookie   = "stoa_sso"
	sessionCookie = "stoa_session"
	stateLifetime = 10 * time.Minute
	// SessionLifetime is how long a sign-in lasts before the person signs in again.
	SessionLifetime = 30 * 24 * time.Hour
	clientID        = "stoa"
)

// Config describes how Stoa signs people in.
type Config struct {
	// Issuer is the m1ngsama ID origin, such as https://auth.m1ng.space.
	Issuer string
	// Origin is Stoa's own origin, such as https://meet.m1ng.space. The callback is Origin + "/auth/callback".
	Origin string
	// Key signs cookies. It must be at least 32 bytes and stay the same across restarts.
	Key []byte
	// Client fetches the issuer's JWKS. Nil means http.DefaultClient with a 10 s timeout.
	Client *http.Client
}

// Auth serves the sign-in routes and reads sessions from requests.
type Auth struct {
	cfg    Config
	secure bool
	seal   sealer
	verify *verifier
	now    func() time.Time
}

type state struct {
	State  string `json:"s"`
	Nonce  string `json:"n"`
	Return string `json:"r"`
}

// New checks cfg and returns an Auth for it.
func New(cfg Config) (*Auth, error) {
	if len(cfg.Key) < 32 {
		return nil, errors.New("session key must be at least 32 bytes")
	}
	for _, u := range []string{cfg.Issuer, cfg.Origin} {
		p, err := url.Parse(u)
		if err != nil || (p.Scheme != "https" && p.Scheme != "http") || p.Host == "" || p.Path != "" {
			return nil, errors.New("issuer and origin must be origins such as https://example.com")
		}
	}
	client := cfg.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	a := &Auth{
		cfg:    cfg,
		secure: strings.HasPrefix(cfg.Origin, "https://"),
		seal:   sealer{key: cfg.Key},
		verify: newVerifier(cfg.Issuer, clientID, client),
		now:    time.Now,
	}
	a.verify.now = func() time.Time { return a.now() }
	return a, nil
}

// Register adds the sign-in routes to mux.
func (a *Auth) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /auth/start", a.start)
	mux.HandleFunc("POST /auth/callback", a.callback)
	mux.HandleFunc("GET /auth/me", a.me)
	mux.HandleFunc("POST /auth/sign-out", a.signOut)
}

// SessionCookie returns the cookie that signs id in until SessionLifetime from now.
func (a *Auth) SessionCookie(id Identity) *http.Cookie {
	return &http.Cookie{Name: sessionCookie, Value: seal(a.seal, id, a.now().Add(SessionLifetime))}
}

// Session returns the signed-in person for r, or false for a guest.
func (a *Auth) Session(r *http.Request) (Identity, bool) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return Identity{}, false
	}
	id, err := unseal[Identity](a.seal, c.Value, a.now())
	return id, err == nil
}

func (a *Auth) start(w http.ResponseWriter, r *http.Request) {
	st := state{State: rand.Text(), Nonce: rand.Text(), Return: safeReturn(r.URL.Query().Get("return"))}
	a.setCookie(w, stateCookie, seal(a.seal, st, a.now().Add(stateLifetime)), stateLifetime, http.SameSiteNoneMode)
	u, _ := url.Parse(a.cfg.Issuer + "/sso/start")
	q := url.Values{
		"client_id":    {clientID},
		"redirect_uri": {a.cfg.Origin + "/auth/callback"},
		"state":        {st.State},
		"nonce":        {st.Nonce},
		"ui_locales":   {"zh-CN"},
	}
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (a *Auth) callback(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(stateCookie)
	if err != nil {
		http.Error(w, "登录已过期，请返回重新登录", http.StatusBadRequest)
		return
	}
	a.clearCookie(w, stateCookie, http.SameSiteNoneMode)
	st, err := unseal[state](a.seal, c.Value, a.now())
	if err != nil {
		http.Error(w, "登录已过期，请返回重新登录", http.StatusBadRequest)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if r.PostFormValue("state") != st.State {
		http.Error(w, "登录请求不匹配，请返回重新登录", http.StatusBadRequest)
		return
	}
	id, err := a.verify.verify(r.Context(), r.PostFormValue("id_token"), st.Nonce)
	if err != nil {
		slog.Info("sign-in rejected", "err", err)
		http.Error(w, "无法验证登录，请返回重新登录", http.StatusBadRequest)
		return
	}
	a.setCookie(w, sessionCookie, a.SessionCookie(id).Value, SessionLifetime, http.SameSiteLaxMode)
	http.Redirect(w, r, st.Return, http.StatusSeeOther)
}

func (a *Auth) me(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	id, ok := a.Session(r)
	if !ok {
		_, _ = w.Write([]byte("null"))
		return
	}
	_ = json.NewEncoder(w).Encode(id)
}

func (a *Auth) signOut(w http.ResponseWriter, r *http.Request) {
	// A cross-site form could otherwise sign people out.
	if r.Header.Get("Origin") != a.cfg.Origin {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	a.clearCookie(w, sessionCookie, http.SameSiteLaxMode)
	u, _ := url.Parse(a.cfg.Issuer + "/sign-out")
	u.RawQuery = url.Values{
		"client_id":                {clientID},
		"post_logout_redirect_uri": {a.cfg.Origin + "/"},
		"ui_locales":               {"zh-CN"},
	}.Encode()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"redirect": u.String()})
}

// The state cookie must survive the IdP's cross-site form post, so it is SameSite=None,
// which browsers accept only with Secure. Over plain HTTP, Lax is used instead; that works
// only when the IdP is on the same site, as with both on localhost in development.
func (a *Auth) setCookie(w http.ResponseWriter, name, value string, maxAge time.Duration, same http.SameSite) {
	if !a.secure {
		same = http.SameSiteLaxMode
	}
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   int(maxAge / time.Second),
		HttpOnly: true,
		Secure:   a.secure,
		SameSite: same,
	})
}

func (a *Auth) clearCookie(w http.ResponseWriter, name string, same http.SameSite) {
	a.setCookie(w, name, "", -time.Second, same)
}

// safeReturn keeps only same-origin paths, so the sign-in cannot redirect elsewhere.
func safeReturn(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.ContainsAny(p, "\\\r\n") {
		return "/"
	}
	return p
}
