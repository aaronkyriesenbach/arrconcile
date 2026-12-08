package app

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"holyarrs-declarative/internal/api"
	"holyarrs-declarative/internal/config"
	"holyarrs-declarative/internal/engine"
	"holyarrs-declarative/internal/manifest"
	"holyarrs-declarative/internal/secrets"
	"holyarrs-declarative/internal/spec"
)

type App struct {
	ConfigPath string
	Registry   *manifest.Registry
	Resolver   *secrets.Resolver
	Log        *slog.Logger
	Out        io.Writer
	Version    string
}

func New(configPath, version string, out io.Writer, log *slog.Logger) (*App, error) {
	reg, err := manifest.Default()
	if err != nil {
		return nil, err
	}
	return &App{ConfigPath: configPath, Registry: reg, Resolver: secrets.NewResolver(), Log: log, Out: out, Version: version}, nil
}

func (a *App) LoadConfig() (*config.Config, error) {
	cfg, err := config.Load(a.ConfigPath, a.Registry, a.Resolver)
	if err != nil {
		return nil, err
	}
	return cfg, nil
}

func (a *App) keyFunc(c config.Connection) (api.KeyFunc, error) {
	switch {
	case c.APIKey != "":
		key := c.APIKey
		a.Resolver.Remember(key)
		return func() (string, error) { return key, nil }, nil
	case c.APIKeyFile != "":
		path := c.APIKeyFile
		return func() (string, error) {
			b, err := os.ReadFile(path)
			if err != nil {
				return "", fmt.Errorf("cannot read API key file %s: %w", path, err)
			}
			key := strings.TrimSpace(string(b))
			if key == "" {
				return "", fmt.Errorf("API key file %s is empty", path)
			}
			a.Resolver.Remember(key)
			return key, nil
		}, nil
	}
	return nil, fmt.Errorf("no API key: set holyarrs.apiKeyFile (or HOLYARRS_API_KEY_FILE)")
}

func (a *App) Client(cfg *config.Config) (*api.Client, error) {
	kf, err := a.keyFunc(cfg.Connection)
	if err != nil {
		return nil, err
	}
	return api.New(api.Options{BaseURL: cfg.Connection.URL, Key: kf, UserAgent: "holyarrs-declarative/" + a.Version})
}

type Session struct {
	App     *App
	Client  *api.Client
	Engine  *engine.Engine
	Version string
}

func (a *App) Connect(ctx context.Context, cfg *config.Config, apply bool) (*Session, error) {
	client, err := a.Client(cfg)
	if err != nil {
		return nil, err
	}
	about, err := client.WaitReady(ctx, cfg.Connection.ReadyTimeout)
	if err != nil {
		return nil, a.redactErr(err)
	}
	s := &Session{App: a, Client: client, Version: about.Version}
	s.Engine = engine.New(client, a.Registry, a.Resolver, nil, apply)
	s.RefreshSpec(ctx)
	return s, nil
}

func (a *App) redactErr(err error) error {
	return fmt.Errorf("%s", a.Resolver.Redact(err.Error()))
}

func (s *Session) RefreshSpec(ctx context.Context) {
	raw, err := s.Client.Spec(ctx)
	if err != nil {
		s.App.Log.Warn("could not read the HolyArrs API description; field checks are limited", "error", s.App.Resolver.Redact(err.Error()))
		s.Engine.Spec = nil
		return
	}
	doc, err := spec.Parse(raw)
	if err != nil {
		s.App.Log.Warn("could not parse the HolyArrs API description", "error", err)
		s.Engine.Spec = nil
		return
	}
	s.Engine.Spec = doc
}

func (a *App) Once(ctx context.Context, apply bool) (*engine.Report, error) {
	cfg, err := a.LoadConfig()
	if err != nil {
		return nil, err
	}
	if _, err := config.SecretDigest(cfg, a.Resolver); err != nil {
		return nil, err
	}
	s, err := a.Connect(ctx, cfg, apply)
	if err != nil {
		return nil, err
	}
	a.Log.Info("connected", "holyarrs", s.Version, "apply", apply)
	return s.Engine.Reconcile(ctx, cfg), nil
}

func (a *App) Emit(rep *engine.Report, asJSON bool) error {
	if asJSON {
		b, err := rep.JSON()
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(a.Out, string(b))
		return err
	}
	_, err := fmt.Fprint(a.Out, rep.Text())
	return err
}

func backoff(failures int, ceiling time.Duration) time.Duration {
	d := 15 * time.Second
	for i := 1; i < failures && d < ceiling; i++ {
		d *= 2
	}
	if d > ceiling {
		d = ceiling
	}
	return d
}
