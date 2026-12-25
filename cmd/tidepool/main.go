// Command tidepool turns the containers on a Docker host into a living aquarium.
//
//	tidepool              serve the web UI (default)
//	tidepool healthcheck  exit 0 if the local server is healthy (for Docker HEALTHCHECK)
//	tidepool version      print the version
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/MattHbrook/Tidepool/internal/config"
	"github.com/MattHbrook/Tidepool/internal/demo"
	"github.com/MattHbrook/Tidepool/internal/docker"
	"github.com/MattHbrook/Tidepool/internal/engine"
	"github.com/MattHbrook/Tidepool/internal/ha"
	"github.com/MattHbrook/Tidepool/internal/notify"
	"github.com/MattHbrook/Tidepool/internal/server"
	"github.com/MattHbrook/Tidepool/internal/store"
	"github.com/MattHbrook/Tidepool/internal/tank"
	"github.com/MattHbrook/Tidepool/internal/times"
	"github.com/MattHbrook/Tidepool/web"
)

// maxConns caps open HTTP connections (about 10 KB each when idle).
const maxConns = 512

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "healthcheck":
			os.Exit(healthcheck())
		case "version", "--version", "-v":
			fmt.Println("tidepool", version)
			return
		case "serve":
		default:
			fmt.Fprintf(os.Stderr, "unknown command %q (try: serve, healthcheck, version)\n", os.Args[1])
			os.Exit(2)
		}
	}
	if err := run(); err != nil {
		slog.Error("tidepool stopped", "err", err)
		os.Exit(1)
	}
}

// healthcheck asks the running server's /healthz. Distroless has no curl,
// so the binary checks itself.
func healthcheck() int {
	cfg, _ := config.Load(nil)
	_, port, err := net.SplitHostPort(cfg.Listen)
	if err != nil || port == "" {
		port = "8765"
	}
	c := &http.Client{Timeout: 4 * time.Second}
	req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:"+port+"/healthz", nil)
	resp, err := c.Do(req)
	if err != nil {
		fmt.Fprintln(os.Stderr, "unhealthy:", err)
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "unhealthy:", resp.Status)
		return 1
	}
	return 0
}

func run() error {
	cfg, err := config.Load(nil)
	level := slog.LevelInfo
	switch cfg.LogLevel {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(log)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	dbFile := "tidepool.db"
	if cfg.Demo {
		dbFile = "tidepool-demo.db" // never mix pretend fish with real ones
	}
	st, err := store.Open(filepath.Join(cfg.DataDir, dbFile))
	if err != nil {
		return fmt.Errorf("open database in %s: %w (is the data volume writable by uid 65532?)", cfg.DataDir, err)
	}
	defer st.Close()

	var src docker.Source
	var firstSeen func(string) time.Time
	if cfg.Demo {
		d := demo.New(uint64(time.Now().UnixNano()), 4*time.Second)
		if err := d.Backfill(ctx, st, time.Now()); err != nil {
			log.Warn("demo: backfilling history", "err", err)
		}
		go d.Run(ctx)
		src = d
		firstSeen = d.FirstSeen
		log.Info("demo mode: simulating a homelab, no Docker access needed")
	} else {
		c, err := docker.New(cfg.DockerHost)
		if err != nil {
			return err
		}
		src = c
		pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if err := c.Ping(pctx); err != nil {
			log.Warn("cannot reach Docker yet; will keep trying", "host", cfg.DockerHost, "err", err)
		}
		cancel()
	}
	if len(cfg.Hosts) > 0 {
		var extras []docker.Named
		for i, h := range cfg.Hosts {
			var s docker.Source
			if cfg.Demo && h.URL == "demo" {
				d := demo.New(uint64(time.Now().UnixNano())+uint64(i+1)*7919, 5*time.Second)
				go d.Run(ctx)
				s = d
			} else {
				c, err := docker.New(h.URL)
				if err != nil {
					return fmt.Errorf("TIDEPOOL_HOSTS %s: %w", h.Name, err)
				}
				s = c
			}
			extras = append(extras, docker.Named{Name: h.Name, Src: s})
			log.Info("extra docker host", "name", h.Name, "url", h.URL)
		}
		src = docker.NewMulti(src, extras)
	}

	n := notify.New(cfg.NotifyURL, cfg.NotifyFormat, cfg.NotifyKinds, cfg.NotifyCooldown, cfg.BaseURL, log)
	var onEntry func(e tank.Entry)
	if n != nil {
		onEntry = n.Handle
		log.Info("notifications enabled", "format", cfg.NotifyFormat, "events", strings.Join(cfg.NotifyKinds, ","))
	}

	eng := engine.New(src, st, engine.Config{
		PollInterval: cfg.PollInterval, StatsInterval: cfg.StatsInterval,
		StatsConcurrency: cfg.StatsConcurrency, Hide: cfg.Hide, ShowStopped: cfg.ShowStopped,
		SampleRetention: cfg.SampleRetention, JournalRetention: cfg.JournalRetention,
		TankName: cfg.TankName, Demo: cfg.Demo,
		NoDoctor: !cfg.Doctor, QuoteHealth: cfg.Logs, FirstSeen: firstSeen,
	}, log, onEntry)

	switch {
	case cfg.HAURL != "":
		hc, err := ha.New(cfg.HAURL, cfg.HAToken)
		if err != nil {
			return err
		}
		// Music and decor poll on the same interval: let them share one
		// download of the state dump per poll.
		hc.ShareStates(max(cfg.HAPoll-250*time.Millisecond, 750*time.Millisecond))
		players := "all"
		if len(cfg.HAPlayers) > 0 {
			players = strings.Join(cfg.HAPlayers, ",")
		}
		log.Info("home assistant: following media players", "url", cfg.HAURL, "players", players)
		go ha.WatchMusic(ctx, hc, cfg.HAPlayers, cfg.HAPoll, log, eng.SetMusic)
		if len(cfg.HADecor) > 0 {
			log.Info("home assistant: showing entities as decor", "entities", strings.Join(cfg.HADecor, ","))
			go ha.WatchDecor(ctx, hc, cfg.HADecor, cfg.HAPoll, log, eng.SetDecor)
		}
	case cfg.Demo:
		go demo.Music(ctx, eng.SetMusic)
		go demo.Decor(ctx, eng.SetDecor)
	}

	hostNames := append([]string(nil), cfg.AllowedHosts...)
	if u, err := url.Parse(cfg.BaseURL); err == nil && u.Host != "" {
		hostNames = append(hostNames, u.Host)
	}
	srv := &server.Server{
		Hosts: server.NewHostPolicy(hostNames...),
		Tank:  eng, Store: st, Static: web.Static(), User: cfg.BasicAuthUser, Pass: cfg.BasicAuthPass,
		Log: log, Version: version, Logs: cfg.Logs, NoDoctor: !cfg.Doctor,
		Settings: map[string]any{
			"tankName": cfg.TankName, "demo": cfg.Demo, "pollInterval": cfg.PollInterval.String(),
			"statsInterval": cfg.StatsInterval.String(), "showStopped": cfg.ShowStopped,
			"hide": cfg.Hide, "notifications": n != nil, "auth": cfg.BasicAuthUser != "",
			"historyRetention": cfg.SampleRetention.String(), "seasons": cfg.Seasons, "logs": cfg.Logs, "doctor": cfg.Doctor, "music": cfg.HAURL != "" || cfg.Demo,
		},
	}
	httpSrv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}

	engErr := make(chan error, 1)
	go func() { engErr <- eng.Run(ctx) }()
	if cfg.Digest != "" && n != nil {
		go deliverPaper(ctx, cfg.Digest, eng, n, log)
	}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(sctx)
	}()

	log.Info("tidepool is swimming", "version", version, "listen", cfg.Listen, "docker", cfg.DockerHost, "data", cfg.DataDir)
	if err := httpSrv.Serve(server.LimitListener(ln, maxConns)); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	if err := <-engErr; err != nil {
		return err
	}
	log.Info("tidepool drained; goodbye")
	return nil
}

// deliverPaper sends the Tidepool Times through the notifier every day at
// hh:mm local time (TIDEPOOL_DIGEST). A morning digest carries yesterday's
// full paper; a failed write or send is retried a few times.
func deliverPaper(ctx context.Context, at string, eng *engine.Engine, n *notify.Notifier, log *slog.Logger) {
	hh, mm, err := times.ParseClock(at)
	if err != nil {
		log.Warn("digest", "err", err)
		return
	}
	log.Info("morning paper enabled", "at", at)
	p := &times.Paperboy{
		HH: hh, MM: mm, Retries: 3, RetryEvery: 5 * time.Minute, Log: log,
		Now:   time.Now,
		Sleep: times.Sleep,
		Write: eng.Edition,
		Send: func(ctx context.Context, ed times.Edition) error {
			sctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			return n.Digest(sctx, fmt.Sprintf("%s · %s", ed.Masthead, ed.Dateline),
				ed.Headline+". "+ed.Dek, "/times?date="+ed.Date, time.Now())
		},
	}
	p.Run(ctx)
}
