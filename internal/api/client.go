package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"holyarrs-declarative/internal/jsonx"
)

type KeyFunc func() (string, error)

type Options struct {
	BaseURL    string
	Key        KeyFunc
	HTTPClient *http.Client
	UserAgent  string
	Sleep      func(context.Context, time.Duration) error
}

type Client struct {
	root  string
	base  string
	key   KeyFunc
	hc    *http.Client
	ua    string
	sleep func(context.Context, time.Duration) error
}

type Error struct {
	Status  int
	Message string
	Field   string
}

func (e *Error) Error() string {
	if e.Field != "" {
		return fmt.Sprintf("HTTP %d: %s (field %s)", e.Status, e.Message, e.Field)
	}
	return fmt.Sprintf("HTTP %d: %s", e.Status, e.Message)
}

func IsStatus(err error, status int) bool {
	var ae *Error
	return errors.As(err, &ae) && ae.Status == status
}

func defaultSleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func New(o Options) (*Client, error) {
	u, err := url.Parse(o.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("holyarrs.url %q must be an http or https address", o.BaseURL)
	}
	root := strings.TrimRight(o.BaseURL, "/")
	hc := o.HTTPClient
	if hc == nil {
		hc = &http.Client{
			Timeout: 60 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	sleep := o.Sleep
	if sleep == nil {
		sleep = defaultSleep
	}
	ua := o.UserAgent
	if ua == "" {
		ua = "holyarrs-declarative"
	}
	return &Client{root: root, base: root + "/api/v1", key: o.Key, hc: hc, ua: ua, sleep: sleep}, nil
}

func parseError(status int, raw []byte) *Error {
	e := &Error{Status: status}
	var body struct {
		Error string `json:"error"`
		Field string `json:"field"`
	}
	if json.Unmarshal(raw, &body) == nil && body.Error != "" {
		e.Message = body.Error
		if len(e.Message) > 300 {
			e.Message = e.Message[:300] + "…"
		}
		e.Field = body.Field
		return e
	}
	msg := strings.TrimSpace(string(raw))
	if len(msg) > 300 {
		msg = msg[:300] + "…"
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	e.Message = msg
	return e
}

func (c *Client) once(ctx context.Context, method, full string, body json.RawMessage, key string) (int, []byte, http.Header, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, full, rdr)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", "application/json")
	if key != "" {
		req.Header.Set("X-Api-Key", key)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return 0, nil, nil, err
	}
	if len(raw) > maxBody {
		return 0, nil, nil, fmt.Errorf("HolyArrs answered with more than %d MiB", maxBody>>20)
	}
	return resp.StatusCode, raw, resp.Header, nil
}

const maxBody = 16 << 20

func retryable(method string, status int, hdr http.Header) bool {
	switch status {
	case http.StatusBadGateway, http.StatusGatewayTimeout:
		return method == http.MethodGet
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		return method == http.MethodGet || hdr.Get("Retry-After") != ""
	}
	return false
}

func retryAfter(h http.Header, fallback time.Duration) time.Duration {
	if v := h.Get("Retry-After"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 && n <= 30 {
			return time.Duration(n) * time.Second
		}
	}
	return fallback
}

func (c *Client) Do(ctx context.Context, method, path string, body json.RawMessage) (json.RawMessage, error) {
	full := c.base + path
	key := ""
	if c.key != nil {
		k, err := c.key()
		if err != nil {
			return nil, fmt.Errorf("read API key: %w", err)
		}
		key = k
	}
	reloaded := false
	backoff := 500 * time.Millisecond
	for attempt := 0; ; attempt++ {
		status, raw, hdr, err := c.once(ctx, method, full, body, key)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if method == http.MethodGet && attempt < 3 {
				if serr := c.sleep(ctx, backoff); serr != nil {
					return nil, serr
				}
				backoff *= 2
				continue
			}
			return nil, err
		}
		switch {
		case status == http.StatusUnauthorized && !reloaded && c.key != nil:
			reloaded = true
			k, kerr := c.key()
			if kerr != nil {
				return nil, fmt.Errorf("read API key: %w", kerr)
			}
			if k == key {
				return nil, parseError(status, raw)
			}
			key = k
			continue
		case retryable(method, status, hdr) && attempt < 3:
			if serr := c.sleep(ctx, retryAfter(hdr, backoff)); serr != nil {
				return nil, serr
			}
			backoff *= 2
			continue
		case status >= 300:
			return nil, parseError(status, raw)
		}
		return raw, nil
	}
}

func (c *Client) Get(ctx context.Context, path string) (json.RawMessage, error) {
	return c.Do(ctx, http.MethodGet, path, nil)
}

func (c *Client) Post(ctx context.Context, path string, body json.RawMessage) (json.RawMessage, error) {
	return c.Do(ctx, http.MethodPost, path, body)
}

func (c *Client) Put(ctx context.Context, path string, body json.RawMessage) (json.RawMessage, error) {
	return c.Do(ctx, http.MethodPut, path, body)
}

func (c *Client) Delete(ctx context.Context, path string) error {
	_, err := c.Do(ctx, http.MethodDelete, path, nil)
	return err
}

type About struct {
	Version string `json:"version"`
}

func (c *Client) healthz(ctx context.Context) error {
	status, _, _, err := c.once(ctx, http.MethodGet, c.root+"/healthz", nil, "")
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("healthz returned HTTP %d", status)
	}
	return nil
}

func (c *Client) WaitReady(ctx context.Context, timeout time.Duration) (About, error) {
	deadline := time.Now().Add(timeout)
	var last error
	delay := 250 * time.Millisecond
	for {
		if err := c.healthz(ctx); err != nil {
			last = err
		} else {
			raw, err := c.Do(ctx, http.MethodGet, "/app/about", nil)
			if err == nil {
				var a About
				if jerr := json.Unmarshal(raw, &a); jerr != nil {
					return About{}, jerr
				}
				return a, nil
			}
			last = err
		}
		if ctx.Err() != nil {
			return About{}, ctx.Err()
		}
		if time.Now().After(deadline) {
			return About{}, fmt.Errorf("HolyArrs not ready after %s: %w", timeout, last)
		}
		if err := c.sleep(ctx, delay); err != nil {
			return About{}, err
		}
		if delay < 2*time.Second {
			delay *= 2
		}
	}
}

func (c *Client) Spec(ctx context.Context) (json.RawMessage, error) {
	return c.Get(ctx, "/openapi.json")
}

func Object(raw json.RawMessage) (jsonx.Object, error) {
	return jsonx.ParseObject(raw)
}
