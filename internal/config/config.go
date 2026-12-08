package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"holyarrs-declarative/internal/jsonx"
	"holyarrs-declarative/internal/manifest"
	"holyarrs-declarative/internal/secrets"
	"holyarrs-declarative/internal/yamlconv"
)

const (
	DefaultURL          = "http://127.0.0.1:6262"
	DefaultInterval     = 5 * time.Minute
	DefaultPoll         = 5 * time.Second
	DefaultReadyTimeout = 5 * time.Minute
)

type Connection struct {
	URL          string
	APIKeyFile   string
	APIKey       string
	ReadyTimeout time.Duration
}

type Watch struct {
	Interval   time.Duration
	Poll       time.Duration
	HealthAddr string
}

type Options struct {
	Strict bool
}

type Config struct {
	Connection Connection
	Watch      Watch
	Options    Options
	PruneAll   bool
	Prune      map[string]bool
	Sections   map[string]json.RawMessage
	Digest     string
}

func (c *Config) PruneEnabled(name string) bool {
	if v, ok := c.Prune[name]; ok {
		return v
	}
	return c.PruneAll
}

func parseDuration(raw json.RawMessage, def time.Duration, what string) (time.Duration, error) {
	if raw == nil || jsonx.IsNull(raw) {
		return def, nil
	}
	s, ok := jsonx.String(raw)
	if !ok {
		return 0, fmt.Errorf("%s must be a duration string such as \"5m\"", what)
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", what, err)
	}
	if d < 0 {
		return 0, fmt.Errorf("%s must not be negative", what)
	}
	return d, nil
}

func stringField(o jsonx.Object, key string) (string, error) {
	raw, ok := o[key]
	if !ok || jsonx.IsNull(raw) {
		return "", nil
	}
	s, ok := jsonx.String(raw)
	if !ok {
		return "", fmt.Errorf("%s must be a string", key)
	}
	return s, nil
}

func boolField(o jsonx.Object, key string) (bool, error) {
	raw, ok := o[key]
	if !ok || jsonx.IsNull(raw) {
		return false, nil
	}
	switch strings.TrimSpace(string(raw)) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, fmt.Errorf("%s must be true or false", key)
}

func checkKeys(section string, o jsonx.Object, allowed ...string) error {
	ok := map[string]bool{}
	for _, a := range allowed {
		ok[a] = true
	}
	for _, k := range o.SortedKeys() {
		if !ok[k] {
			return fmt.Errorf("%s: unknown field %q (allowed: %s)", section, k, strings.Join(allowed, ", "))
		}
	}
	return nil
}

func sectionObject(top jsonx.Object, name string) (jsonx.Object, error) {
	raw, ok := top[name]
	if !ok || jsonx.IsNull(raw) {
		return jsonx.Object{}, nil
	}
	o, err := jsonx.ParseObject(raw)
	if err != nil {
		return nil, fmt.Errorf("%s must be a mapping", name)
	}
	return o, nil
}

func (c *Config) parseConnection(top jsonx.Object, res *secrets.Resolver, env func(string) string) error {
	o, err := sectionObject(top, "holyarrs")
	if err != nil {
		return err
	}
	if err := checkKeys("holyarrs", o, "url", "apiKeyFile", "apiKey", "readyTimeout"); err != nil {
		return err
	}
	resolved, err := res.ResolveObject(o)
	if err != nil {
		return fmt.Errorf("holyarrs: %w", err)
	}
	conn := Connection{}
	if conn.URL, err = stringField(resolved.Values, "url"); err != nil {
		return err
	}
	if conn.URL == "" {
		conn.URL = env("HOLYARRS_URL")
	}
	if conn.URL == "" {
		conn.URL = DefaultURL
	}
	if conn.APIKeyFile, err = stringField(resolved.Values, "apiKeyFile"); err != nil {
		return err
	}
	if conn.APIKeyFile == "" {
		conn.APIKeyFile = env("HOLYARRS_API_KEY_FILE")
	}
	if conn.APIKey, err = stringField(resolved.Values, "apiKey"); err != nil {
		return err
	}
	if conn.APIKey == "" && conn.APIKeyFile == "" {
		conn.APIKey = env("HOLYARRS_API_KEY")
	}
	if conn.ReadyTimeout, err = parseDuration(resolved.Values["readyTimeout"], DefaultReadyTimeout, "holyarrs.readyTimeout"); err != nil {
		return err
	}
	if conn.APIKey != "" && conn.APIKeyFile != "" {
		return fmt.Errorf("holyarrs: set either apiKey or apiKeyFile, not both")
	}
	res.Remember(conn.APIKey)
	c.Connection = conn
	return nil
}

func (c *Config) parseWatch(top jsonx.Object, env func(string) string) error {
	o, err := sectionObject(top, "watch")
	if err != nil {
		return err
	}
	if err := checkKeys("watch", o, "interval", "poll", "healthAddr"); err != nil {
		return err
	}
	w := Watch{}
	if w.Interval, err = parseDuration(o["interval"], DefaultInterval, "watch.interval"); err != nil {
		return err
	}
	if w.Poll, err = parseDuration(o["poll"], DefaultPoll, "watch.poll"); err != nil {
		return err
	}
	if w.Poll == 0 {
		w.Poll = DefaultPoll
	}
	if w.HealthAddr, err = stringField(o, "healthAddr"); err != nil {
		return err
	}
	if _, explicit := o["healthAddr"]; !explicit {
		w.HealthAddr = env("HOLYARRS_DECLARATIVE_HEALTH_ADDR")
	}
	c.Watch = w
	return nil
}

func (c *Config) parseOptions(top jsonx.Object) error {
	o, err := sectionObject(top, "options")
	if err != nil {
		return err
	}
	if err := checkKeys("options", o, "strict"); err != nil {
		return err
	}
	opts := Options{}
	if opts.Strict, err = boolField(o, "strict"); err != nil {
		return err
	}
	c.Options = opts
	return nil
}

func (c *Config) parsePrune(top jsonx.Object, reg *manifest.Registry) error {
	raw, ok := top["prune"]
	c.Prune = map[string]bool{}
	if !ok || jsonx.IsNull(raw) {
		return nil
	}
	switch strings.TrimSpace(string(raw)) {
	case "true":
		c.PruneAll = true
		return nil
	case "false":
		return nil
	}
	o, err := jsonx.ParseObject(raw)
	if err != nil {
		return fmt.Errorf("prune must be true, false or a mapping of resource name to true/false")
	}
	for _, k := range o.SortedKeys() {
		r, known := reg.Get(k)
		if !known {
			return fmt.Errorf("prune: unknown resource %q", k)
		}
		if r.Kind != manifest.Collection {
			return fmt.Errorf("prune: %q is a singleton and has nothing to delete", k)
		}
		b, err := boolField(o, k)
		if err != nil {
			return fmt.Errorf("prune.%s: %w", k, err)
		}
		c.Prune[k] = b
	}
	return nil
}

func Parse(data []byte, reg *manifest.Registry, res *secrets.Resolver, env func(string) string) (*Config, error) {
	js, err := yamlconv.ToJSON(data)
	if err != nil {
		return nil, fmt.Errorf("parse YAML: %w", err)
	}
	top := jsonx.Object{}
	if !jsonx.IsNull(js) {
		top, err = jsonx.ParseObject(js)
		if err != nil {
			return nil, fmt.Errorf("the config file must be a mapping at the top level")
		}
	}
	c := &Config{Sections: map[string]json.RawMessage{}}
	reserved := map[string]bool{"holyarrs": true, "watch": true, "options": true, "prune": true}
	var unknown []string
	for _, k := range top.SortedKeys() {
		if reserved[k] {
			continue
		}
		if _, ok := reg.Get(k); !ok {
			unknown = append(unknown, k)
			continue
		}
		if jsonx.IsNull(top[k]) {
			continue
		}
		c.Sections[k] = top[k]
	}
	if len(unknown) > 0 {
		return nil, fmt.Errorf("unknown top-level key(s) %s; valid resources: %s", strings.Join(unknown, ", "), strings.Join(reg.Names(), ", "))
	}
	if err := c.parseConnection(top, res, env); err != nil {
		return nil, err
	}
	if err := c.parseWatch(top, env); err != nil {
		return nil, err
	}
	if err := c.parseOptions(top); err != nil {
		return nil, err
	}
	if err := c.parsePrune(top, reg); err != nil {
		return nil, err
	}
	sum := sha256.New()
	sum.Write(data)
	c.Digest = hex.EncodeToString(sum.Sum(nil))
	return c, nil
}

func Load(path string, reg *manifest.Registry, res *secrets.Resolver) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	return Parse(data, reg, res, os.Getenv)
}

func SectionNames(c *Config) []string {
	names := make([]string, 0, len(c.Sections))
	for n := range c.Sections {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func SecretDigest(c *Config, res *secrets.Resolver) (string, error) {
	sum := sha256.New()
	sum.Write([]byte(c.Digest))
	for _, name := range SectionNames(c) {
		resolved, _, err := res.Resolve(c.Sections[name])
		if err != nil {
			return "", fmt.Errorf("%s: %w", name, err)
		}
		sum.Write([]byte(name))
		sum.Write(resolved)
	}
	conn := c.Connection
	if conn.APIKeyFile != "" {
		if b, err := os.ReadFile(conn.APIKeyFile); err == nil {
			sum.Write(b)
		}
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}
