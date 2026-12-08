package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"holyarrs-declarative/internal/app"
	"holyarrs-declarative/internal/schema"
	"holyarrs-declarative/internal/spec"
	"holyarrs-declarative/internal/validate"
)

var version = "dev"

const usage = `holyarrs-declarative reconciles a HolyArrs instance with a YAML file.

Usage: holyarrs-declarative <command> [flags]

Commands:
  plan         show what would change (exit 2 when the instance has drifted)
  apply        make the instance match the file, then exit
  watch        apply, then keep reconciling (the sidecar mode)
  validate     check the file and its secrets without changing anything
  schema       print a JSON Schema for the config file
  healthcheck  query a running watch process (for container health checks)
  version      print the version

Common flags:
  -config PATH   config file (default $HOLYARRS_DECLARATIVE_CONFIG or /etc/holyarrs-declarative/config.yaml)
  -json          machine-readable output (plan, apply)
`

func defaultConfig() string {
	if v := os.Getenv("HOLYARRS_DECLARATIVE_CONFIG"); v != "" {
		return v
	}
	return "/etc/holyarrs-declarative/config.yaml"
}

func newLogger() *slog.Logger {
	level := slog.LevelInfo
	switch strings.ToLower(os.Getenv("HOLYARRS_DECLARATIVE_LOG")) {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	opts := &slog.HandlerOptions{Level: level}
	if strings.ToLower(os.Getenv("HOLYARRS_DECLARATIVE_LOG_FORMAT")) == "json" {
		return slog.New(slog.NewJSONHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stderr, opts))
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	case "version":
		fmt.Fprintln(stdout, version)
		return 0
	case "plan", "apply":
		return runReconcile(cmd, rest, stdout, stderr)
	case "watch":
		return runWatch(rest, stdout, stderr)
	case "validate":
		return runValidate(rest, stdout, stderr)
	case "schema":
		return runSchema(rest, stdout, stderr)
	case "healthcheck":
		return runHealthcheck(rest, stderr)
	}
	fmt.Fprintf(stderr, "unknown command %q\n\n%s", cmd, usage)
	return 2
}

func commonFlags(name string, stderr io.Writer) (*flag.FlagSet, *string, *bool) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := fs.String("config", defaultConfig(), "config file")
	asJSON := fs.Bool("json", false, "machine-readable output")
	return fs, cfg, asJSON
}

func runReconcile(cmd string, args []string, stdout, stderr io.Writer) int {
	fs, cfgPath, asJSON := commonFlags(cmd, stderr)
	timeout := fs.Duration("timeout", 10*time.Minute, "overall time limit")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	a, err := app.New(*cfgPath, version, stdout, newLogger())
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	rep, err := a.Once(ctx, cmd == "apply")
	if err != nil {
		fmt.Fprintln(stderr, "error:", a.Resolver.Redact(err.Error()))
		return 1
	}
	if err := a.Emit(rep, *asJSON); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if !rep.OK() {
		return 1
	}
	if cmd == "plan" && rep.Drift() > 0 {
		return 2
	}
	return 0
}

func runWatch(args []string, stdout, stderr io.Writer) int {
	fs, cfgPath, _ := commonFlags("watch", stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	a, err := app.New(*cfgPath, version, stdout, newLogger())
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if err := a.Watch(context.Background()); err != nil {
		fmt.Fprintln(stderr, "error:", a.Resolver.Redact(err.Error()))
		return 1
	}
	return 0
}

func loadSpecFile(path string) (*spec.Doc, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return spec.Parse(raw)
}

func liveSpec(ctx context.Context, a *app.App, cfgPath string) (*spec.Doc, error) {
	cfg, err := a.LoadConfig()
	if err != nil {
		return nil, err
	}
	client, err := a.Client(cfg)
	if err != nil {
		return nil, err
	}
	if _, err := client.WaitReady(ctx, cfg.Connection.ReadyTimeout); err != nil {
		return nil, err
	}
	raw, err := client.Spec(ctx)
	if err != nil {
		return nil, err
	}
	return spec.Parse(raw)
}

func runValidate(args []string, stdout, stderr io.Writer) int {
	fs, cfgPath, _ := commonFlags("validate", stderr)
	specPath := fs.String("spec", "", "OpenAPI file from HolyArrs for field checks")
	live := fs.Bool("live", false, "read the OpenAPI description from the running HolyArrs")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	a, err := app.New(*cfgPath, version, stdout, newLogger())
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	cfg, err := a.LoadConfig()
	if err != nil {
		fmt.Fprintln(stderr, "error:", a.Resolver.Redact(err.Error()))
		return 1
	}
	var doc *spec.Doc
	switch {
	case *specPath != "":
		doc, err = loadSpecFile(*specPath)
	case *live:
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		doc, err = liveSpec(ctx, a, *cfgPath)
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", a.Resolver.Redact(err.Error()))
		return 1
	}
	res := validate.Check(cfg, a.Registry, a.Resolver, doc)
	for _, w := range res.Warnings {
		fmt.Fprintln(stdout, "warning:", w)
	}
	for _, e := range res.Errors {
		fmt.Fprintln(stdout, "error:", e)
	}
	if !res.OK() {
		return 1
	}
	fmt.Fprintf(stdout, "config is valid (%d warning(s))\n", len(res.Warnings))
	return 0
}

func runSchema(args []string, stdout, stderr io.Writer) int {
	fs, cfgPath, _ := commonFlags("schema", stderr)
	specPath := fs.String("spec", "", "OpenAPI file from HolyArrs")
	live := fs.Bool("live", false, "read the OpenAPI description from the running HolyArrs")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	a, err := app.New(*cfgPath, version, stdout, newLogger())
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	var doc *spec.Doc
	switch {
	case *specPath != "":
		doc, err = loadSpecFile(*specPath)
	case *live:
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		doc, err = liveSpec(ctx, a, *cfgPath)
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", a.Resolver.Redact(err.Error()))
		return 1
	}
	out, err := schema.Generate(a.Registry, doc)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	fmt.Fprintln(stdout, string(out))
	return 0
}

func runHealthcheck(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("healthcheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	addr := fs.String("addr", "127.0.0.1:8080", "health address of the watch process")
	ready := fs.Bool("ready", false, "check readiness (last reconcile succeeded) instead of liveness")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	path := "/healthz"
	if *ready {
		path = "/readyz"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + *addr + path)
	if err != nil {
		fmt.Fprintln(stderr, "unhealthy:", err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(stderr, "unhealthy: HTTP", resp.StatusCode)
		return 1
	}
	return 0
}
