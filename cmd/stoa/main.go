// Command stoa runs the Stoa meeting server.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/nbtca/stoa/internal/api"
	"github.com/nbtca/stoa/internal/auth"
	"github.com/nbtca/stoa/internal/record"
	"github.com/nbtca/stoa/internal/sfu"
	"github.com/nbtca/stoa/internal/store"
)

var version = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "stoa:", err)
		os.Exit(1)
	}
}

func run() (err error) {
	httpAddr := flag.String("http", "127.0.0.1:8080", "`address` for HTTP and WebSocket signalling")
	icePort := flag.Int("ice-port", 7881, "`port` for all media traffic, over UDP and, for clients that cannot use UDP, TCP")
	publicIPs := flag.String("public-ip", "", "comma-separated public `addresses` to advertise when behind 1:1 NAT")
	static := flag.String("static", "", "`directory` of the built web client to serve at /")
	origin := flag.String("origin", "http://localhost:8080", "public `origin` people reach Stoa at, such as https://meet.m1ng.space")
	issuer := flag.String("issuer", "", "identity provider `origin` (defaults to m1ngsama ID or NBTCA when configured)")
	nbtcaClientID := flag.String("nbtca-client-id", "", "use NBTCA accounts with this Logto public client `ID`")
	data := flag.String("data", "data", "`directory` for created rooms, recordings, and the session key")
	debug := flag.Bool("debug", false, "log debug messages")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return nil
	}
	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))

	if err := os.MkdirAll(*data, 0o700); err != nil {
		return err
	}
	key, err := sessionKey(filepath.Join(*data, "session.key"))
	if err != nil {
		return err
	}
	signIn, err := auth.New(auth.Config{Issuer: *issuer, NBTCAClientID: *nbtcaClientID, Origin: *origin, Key: key})
	if err != nil {
		return err
	}
	rooms, err := store.Open(filepath.Join(*data, "rooms.json"))
	if err != nil {
		return err
	}

	recordings, err := record.Open(filepath.Join(*data, "recordings"))
	if err != nil {
		return err
	}

	cfg := sfu.Config{
		ICEPort: *icePort,
		Admit:   admit(signIn, rooms),
		Record: func(t sfu.TrackInfo) (sfu.Sink, error) {
			sink, err := recordings.Start(t.Room, t.Meeting, t.Track, t.Source, t.User, t.Name)
			if err != nil {
				// A nil *record.Sink in the interface would not compare equal to nil.
				return nil, err
			}
			return sink, nil
		},
	}
	if *publicIPs != "" {
		cfg.PublicIPs = strings.Split(*publicIPs, ",")
	}
	srv, err := sfu.NewServer(cfg)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, srv.Close()) }()

	mux := http.NewServeMux()
	mux.Handle("GET /ws", srv)
	signIn.Register(mux)
	(&api.Rooms{Auth: signIn, Store: rooms, Recordings: recordings, Origin: *origin, Now: time.Now}).Register(mux)
	if *static != "" {
		mux.Handle("GET /", spa(*static))
	}
	hs := &http.Server{Addr: *httpAddr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()
	slog.Info("stoa started", "version", version, "http", *httpAddr, "ice", srv.ICEAddr())

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := hs.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// admit lets anyone into a room that was created, as a guest unless signed in. The
// person who created the room moderates it.
func admit(signIn *auth.Auth, rooms *store.Rooms) func(*http.Request, string) (sfu.Admission, error) {
	return func(r *http.Request, name string) (sfu.Admission, error) {
		room, ok := rooms.Get(name)
		if !ok {
			return sfu.Admission{}, sfu.ErrNoRoom
		}
		id, ok := signIn.Session(r)
		if !ok {
			return sfu.Admission{Recording: room.Record}, nil
		}
		return sfu.Admission{User: id.Sub, Name: id.Name, Moderator: id.Sub == room.Owner, Recording: room.Record}, nil
	}
}

// sessionKey reads the key that signs session cookies, creating it on first start.
func sessionKey(path string) ([]byte, error) {
	key, err := os.ReadFile(path)
	if err == nil {
		if len(key) < 32 {
			return nil, fmt.Errorf("%s holds %d bytes, want at least 32", path, len(key))
		}
		return key, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key = make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, key, 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

// spa serves files from dir and falls back to index.html so client-side routes such as /r/name load the app.
func spa(dir string) http.Handler {
	root := os.DirFS(dir)
	files := http.FileServerFS(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" {
			files.ServeHTTP(w, r)
			return
		}
		if fi, err := fs.Stat(root, name); err != nil || fi.IsDir() {
			http.ServeFileFS(w, r, root, "index.html")
			return
		}
		files.ServeHTTP(w, r)
	})
}
