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
	nbtcaOrigin     = "https://auth.app.nbtca.space"
)

// Config describes how Stoa signs people in.
type Config struct {
	// Issuer overrides the selected provider's origin.
	Issuer string
	// NBTCAClientID selects NBTCA's public Logto client. Empty keeps m1ngsama ID.
	NBTCAClientID string
	// Origin is Stoa's own origin, such as https://meet.m1ng.space. The callback is Origin + "/auth/callback".
	Origin string
	// Key signs cookies. It must be at least 32 bytes and stay the same across restarts.
	Key []byte
	// Client fetches keys and exchanges authorization codes. Nil uses a 10 s timeout.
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
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Return   string `json:"r"`
	Verifier string `json:"v,omitempty"`
}

// New checks cfg and returns an Auth for it.
func New(cfg Config) (*Auth, error) {
	if len(cfg.Key) < 32 {
		return nil, errors.New("session key must be at least 32 bytes")
	}
	if cfg.Issuer == "" {
		cfg.Issuer = "https://auth.m1ng.space"
		if cfg.NBTCAClientID != "" {
			cfg.Issuer = nbtcaOrigin
		}
	}
	if cfg.Issuer == nbtcaOrigin && cfg.NBTCAClientID == "" {
		return nil, errors.New("NBTCA sign-in requires -nbtca-client-id")
	}
	for _, u := range []string{cfg.Issuer, cfg.Origin} {
		p, err := url.Parse(u)
		if err != nil || (p.Scheme != "https" && p.Scheme != "http") || p.Hostname() == "" || u != p.Scheme+"://"+p.Host {
			return nil, errors.New("issuer and origin must be origins such as https://example.com")
		}
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: 10 * time.Second}
	}
	cookies := sealer{key: cfg.Key}
	if cfg.NBTCAClientID != "" {
		if strings.TrimSpace(cfg.NBTCAClientID) != cfg.NBTCAClientID {
			return nil, errors.New("invalid NBTCA client ID")
		}
		if cfg.Issuer != nbtcaOrigin && (!localOrigin(cfg.Issuer) || !localOrigin(cfg.Origin)) {
			return nil, errors.New("use the NBTCA issuer or a local test server with -nbtca-client-id")
		}
		if !localOrigin(cfg.Origin) && !strings.HasPrefix(cfg.Origin, "https://") {
			return nil, errors.New("NBTCA sign-in requires HTTPS outside localhost")
		}
		client := *cfg.Client
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		cfg.Client = &client
		cookies.context = "nbtca\x00" + cfg.Issuer + "\x00" + cfg.NBTCAClientID + "\x00" + cfg.Origin + "\x00"
	}
	a := &Auth{
		cfg:    cfg,
		secure: strings.HasPrefix(cfg.Origin, "https://"),
		seal:   cookies,
		verify: newVerifier(cfg),
		now:    time.Now,
	}
	a.verify.now = func() time.Time { return a.now() }
	return a, nil
}

// Register adds the sign-in routes to mux.
func (a *Auth) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /auth/start", a.start)
	if a.cfg.NBTCAClientID != "" {
		mux.HandleFunc("GET /auth/callback", a.callback)
	} else {
		mux.HandleFunc("POST /auth/callback", a.callback)
	}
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
	if err != nil || id.Sub == "" {
		return Identity{}, false
	}
	if a.cfg.NBTCAClientID != "" {
		// Legacy rooms store the bare m1ngsama subject. Logto subjects belong to a separate issuer.
		id.Sub = a.verify.issuer + "#" + id.Sub
	}
	return id, true
}

func (a *Auth) start(w http.ResponseWriter, r *http.Request) {
	st := state{State: rand.Text(), Nonce: rand.Text(), Return: safeReturn(r.URL.Query().Get("return"))}
	path := "/sso/start"
	q := url.Values{
		"client_id":    {a.verify.audience},
		"redirect_uri": {a.cfg.Origin + "/auth/callback"},
		"state":        {st.State},
		"nonce":        {st.Nonce},
		"ui_locales":   {"zh-CN"},
	}
	if a.cfg.NBTCAClientID != "" {
		path = "/oidc/auth"
		st.Verifier = rand.Text() + rand.Text()
		q.Set("response_type", "code")
		q.Set("scope", "openid profile")
		q.Set("code_challenge_method", "S256")
		q.Set("code_challenge", challenge(st.Verifier))
	}
	a.setCookie(w, stateCookie, seal(a.seal, st, a.now().Add(stateLifetime)), stateLifetime, a.statePolicy())
	u, _ := url.Parse(a.cfg.Issuer + path)
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (a *Auth) callback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	c, err := r.Cookie(stateCookie)
	if err != nil {
		http.Error(w, "登录已过期，请返回重新登录", http.StatusBadRequest)
		return
	}
	a.clearCookie(w, stateCookie, a.statePolicy())
	st, err := unseal[state](a.seal, c.Value, a.now())
	if err != nil || st.State == "" || st.Nonce == "" {
		http.Error(w, "登录已过期，请返回重新登录", http.StatusBadRequest)
		return
	}
	var q url.Values
	if a.cfg.NBTCAClientID != "" {
		q = r.URL.Query()
	} else {
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "无法读取登录请求，请重试", http.StatusBadRequest)
			return
		}
		q = r.PostForm
	}
	if len(q["state"]) != 1 || q.Get("state") != st.State {
		http.Error(w, "登录请求不匹配，请返回重新登录", http.StatusBadRequest)
		return
	}
	token := q.Get("id_token")
	if a.cfg.NBTCAClientID != "" {
		if st.Verifier == "" || len(q["iss"]) != 1 || q.Get("iss") != a.verify.issuer {
			http.Error(w, "登录请求不匹配，请返回重新登录", http.StatusBadRequest)
			return
		}
		if q.Has("error") || len(q["code"]) != 1 || q.Get("code") == "" {
			http.Error(w, "未完成登录，请返回会议室重试", http.StatusBadRequest)
			return
		}
		token, err = a.exchange(r.Context(), q.Get("code"), st.Verifier)
		if err != nil {
			slog.Warn("authorization code exchange failed", "err", err)
			http.Error(w, "暂时无法完成登录，请稍后重试", http.StatusBadGateway)
			return
		}
	}
	id, err := a.verify.verify(r.Context(), token, st.Nonce)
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
	if a.cfg.NBTCAClientID != "" {
		w.Header().Set("Stoa-Auth-Provider", "nbtca")
	}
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
	path := "/sign-out"
	if a.cfg.NBTCAClientID != "" {
		path = "/oidc/session/end"
	}
	u, _ := url.Parse(a.cfg.Issuer + path)
	u.RawQuery = url.Values{
		"client_id":                {a.verify.audience},
		"post_logout_redirect_uri": {a.cfg.Origin + "/"},
		"ui_locales":               {"zh-CN"},
	}.Encode()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"redirect": u.String()})
}

func (a *Auth) statePolicy() http.SameSite {
	if a.cfg.NBTCAClientID != "" {
		return http.SameSiteLaxMode
	}
	return http.SameSiteNoneMode
}

// The m1ngsama state cookie must survive the IdP's cross-site form post, so it is SameSite=None,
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
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.ContainsAny(p, "\\\r\n\t") {
		return "/"
	}
	return p
}
