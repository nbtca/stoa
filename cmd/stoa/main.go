// Command stoa runs the Stoa meeting server.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/m1ngsama/stoa/internal/sfu"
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
	icePort := flag.Int("ice-port", 7881, "UDP `port` for all media traffic")
	publicIPs := flag.String("public-ip", "", "comma-separated public `addresses` to advertise when behind 1:1 NAT")
	static := flag.String("static", "", "`directory` of the built web client to serve at /")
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

	cfg := sfu.Config{ICEPort: *icePort}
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
