package app

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"holyarrs-declarative/internal/config"
	"holyarrs-declarative/internal/engine"
)

type watcher struct {
	app        *App
	board      *StatusBoard
	session    *Session
	lastHash   string
	lastRun    time.Time
	nextTry    time.Time
	failures   int
	conn       config.Connection
	invalidMsg string
}

func (w *watcher) record(rep *engine.Report, runErr error) {
	now := time.Now()
	w.lastRun = now
	var errs []string
	ok := runErr == nil
	if runErr != nil {
		errs = append(errs, w.app.Resolver.Redact(runErr.Error()))
	}
	drift, warnings := 0, 0
	if rep != nil {
		drift, warnings = rep.Drift(), len(rep.Warnings)
		for _, p := range rep.Errors {
			ok = false
			errs = append(errs, p.Resource+": "+p.Message)
		}
	}
	if ok {
		w.failures = 0
	} else {
		w.failures++
	}
	w.board.Update(func(s *Status) {
		s.Ready = ok
		s.LastRun = now
		if ok {
			s.LastSuccess = now
		}
		s.Drift, s.Warnings, s.Errors, s.Failures = drift, warnings, errs, w.failures
		if w.session != nil {
			s.HolyArrsVersion = w.session.Version
		}
	})
}

func (w *watcher) logReport(rep *engine.Report) {
	for _, c := range rep.Changes {
		if c.Op == "resend" {
			w.app.Log.Debug("secrets sent", "resource", c.Resource, "key", c.Key)
			continue
		}
		w.app.Log.Info("applied", "op", c.Op, "resource", c.Resource, "key", c.Key, "details", c.Details)
	}
	for _, m := range rep.Warnings {
		w.app.Log.Warn(m)
	}
	for _, p := range rep.Errors {
		w.app.Log.Error(p.Message, "resource", p.Resource, "key", p.Key)
	}
}

func (w *watcher) reconcile(ctx context.Context, cfg *config.Config) {
	if w.session != nil && w.conn != cfg.Connection {
		w.app.Log.Info("connection settings changed; reconnecting")
		w.session = nil
	}
	if w.session == nil {
		s, err := w.app.Connect(ctx, cfg, true)
		if err != nil {
			w.app.Log.Error("cannot reach HolyArrs", "error", err)
			w.record(nil, err)
			return
		}
		w.session = s
		w.conn = cfg.Connection
		w.app.Log.Info("connected", "holyarrs", s.Version)
	} else {
		w.session.RefreshSpec(ctx)
	}
	rep := w.session.Engine.Reconcile(ctx, cfg)
	w.logReport(rep)
	w.record(rep, nil)
}

func (w *watcher) invalid(what string, err error) {
	msg := w.app.Resolver.Redact(err.Error())
	if msg == w.invalidMsg {
		return
	}
	w.invalidMsg = msg
	w.lastHash = ""
	w.app.Log.Error(what+"; keeping the last applied state", "error", msg)
	w.record(nil, err)
}

func (w *watcher) tick(ctx context.Context, force bool) {
	cfg, err := w.app.LoadConfig()
	if err != nil {
		w.invalid("config is invalid", err)
		return
	}
	hash, err := config.SecretDigest(cfg, w.app.Resolver)
	if err != nil {
		w.invalid("cannot resolve secrets", err)
		return
	}
	w.invalidMsg = ""
	now := time.Now()
	changed := hash != w.lastHash
	due := cfg.Watch.Interval > 0 && now.Sub(w.lastRun) >= cfg.Watch.Interval
	retry := w.failures > 0 && !now.Before(w.nextTry)
	if !(force || changed || due || retry) {
		return
	}
	if changed {
		w.app.Log.Info("config or secrets changed; reconciling")
	}
	w.lastHash = hash
	w.reconcile(ctx, cfg)
	if w.failures > 0 {
		ceiling := cfg.Watch.Interval
		if ceiling <= 0 || ceiling > 5*time.Minute {
			ceiling = 5 * time.Minute
		}
		w.nextTry = time.Now().Add(backoff(w.failures, ceiling))
		w.app.Log.Warn("will retry", "in", time.Until(w.nextTry).Round(time.Second).String())
	}
}

func (a *App) Watch(ctx context.Context) error {
	cfg, err := a.LoadConfig()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	board := &StatusBoard{}
	stop, err := serveHealth(ctx, cfg.Watch.HealthAddr, board)
	if err != nil {
		return fmt.Errorf("health server: %w", err)
	}
	defer stop()
	ctx, cancel := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	w := &watcher{app: a, board: board}
	a.Log.Info("watching", "config", a.ConfigPath, "interval", cfg.Watch.Interval.String(), "poll", cfg.Watch.Poll.String())
	w.tick(ctx, true)
	poll := time.NewTicker(cfg.Watch.Poll)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			a.Log.Info("stopping")
			return nil
		case <-hup:
			a.Log.Info("SIGHUP received; reconciling")
			w.tick(ctx, true)
		case <-poll.C:
			w.tick(ctx, false)
		}
	}
}
