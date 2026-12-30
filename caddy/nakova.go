// Package caddynakova embeds Nakova as Caddy's http.handlers.nakova module.
package caddynakova

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/caddyconfig/caddyfile"
	"github.com/caddyserver/caddy/v2/caddyconfig/httpcaddyfile"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
	"go.uber.org/zap"

	"github.com/littleli/nakova/internal/git"
	"github.com/littleli/nakova/internal/web"
)

func init() {
	caddy.RegisterModule(Handler{})
	httpcaddyfile.RegisterHandlerDirective("nakova", parseCaddyfile)
}

type Repository struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	Description string `json:"description,omitempty"`
	CloneURL    string `json:"clone_url,omitempty"`
}
type Handler struct {
	Repositories   []Repository   `json:"repositories"`
	Title          string         `json:"title,omitempty"`
	Theme          string         `json:"theme,omitempty"`
	BaseURL        string         `json:"base_url,omitempty"`
	Highlight      bool           `json:"highlight,omitempty"`
	CacheBytes     *int64         `json:"cache_bytes,omitempty"`
	CacheEntries   *int           `json:"cache_entries,omitempty"`
	MaxConcurrent  int            `json:"max_concurrent,omitempty"`
	RequestTimeout caddy.Duration `json:"request_timeout,omitempty"`
	server         *web.Server
}

func (Handler) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{ID: "http.handlers.nakova", New: func() caddy.Module { return new(Handler) }}
}

// Keep one initialized native library resident across overlapping Caddy config
// reloads. Individual handlers own no native repository handles. Deliberately
// do not dlclose on Cleanup: old requests can outlive a configuration instance.
var nativeRuntime struct {
	sync.Mutex
	lib *git.Library
}

func library() (*git.Library, error) {
	nativeRuntime.Lock()
	defer nativeRuntime.Unlock()
	if nativeRuntime.lib == nil {
		l, err := git.Load()
		if err != nil {
			return nil, err
		}
		nativeRuntime.lib = l
	}
	return nativeRuntime.lib, nil
}

func (h *Handler) Provision(ctx caddy.Context) error {
	l, err := library()
	if err != nil {
		return err
	}
	var repos []web.Repository
	for _, spec := range h.Repositories {
		repo, err := l.Open(ctx, spec.Path)
		if err != nil {
			return fmt.Errorf("repository %q: %w", spec.Name, err)
		}
		repos = append(repos, web.Repository{Name: spec.Name, Description: spec.Description, CloneURL: spec.CloneURL, Source: repo})
	}
	cfg := web.Config{Title: h.Title, ThemeDir: h.Theme, BaseURL: h.BaseURL, Highlight: h.Highlight, Repositories: repos, MaxConcurrent: h.MaxConcurrent, RequestTimeout: time.Duration(h.RequestTimeout), Logger: slog.New(&caddyLogger{logger: ctx.Logger()})}
	if h.CacheBytes != nil {
		cfg.CacheBytes = *h.CacheBytes
		cfg.DisableCache = cfg.CacheBytes == 0
	}
	if h.CacheEntries != nil {
		cfg.CacheEntries = *h.CacheEntries
		cfg.DisableCache = cfg.DisableCache || cfg.CacheEntries == 0
	}
	h.server, err = web.New(cfg)
	return err
}
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request, _ caddyhttp.Handler) error {
	if h.server == nil {
		return caddyhttp.Error(500, fmt.Errorf("nakova is not provisioned"))
	}
	h.server.ServeHTTP(w, r)
	return nil
}

// UnmarshalCaddyfile supports:
//
//	nakova {
//	  repo NAME PATH
//	  clone_url NAME URL
//	  description NAME TEXT
//	  title TEXT
//	  theme DIRECTORY
//	  base_url ORIGIN
//	  highlight true|false
//	  cache_bytes NUMBER
//	  cache_entries NUMBER
//	  max_concurrent NUMBER
//	  request_timeout DURATION
//	}
//
// Use inside a route block because this terminal handler has no global order.
func (h *Handler) UnmarshalCaddyfile(d *caddyfile.Dispenser) error {
	for d.Next() {
		if d.NextArg() {
			return d.ArgErr()
		}
		for d.NextBlock(0) {
			switch d.Val() {
			case "repo":
				var name, path string
				if !d.AllArgs(&name, &path) {
					return d.ArgErr()
				}
				h.Repositories = append(h.Repositories, Repository{Name: name, Path: path})
			case "clone_url", "description":
				option := d.Val()
				var name, url string
				if !d.AllArgs(&name, &url) {
					return d.ArgErr()
				}
				found := false
				for i := range h.Repositories {
					if h.Repositories[i].Name == name {
						if option == "clone_url" {
							h.Repositories[i].CloneURL = url
						} else {
							h.Repositories[i].Description = url
						}
						found = true
					}
				}
				if !found {
					return d.Errf("%s needs a preceding repo %q", option, name)
				}
			case "title":
				if !d.AllArgs(&h.Title) {
					return d.ArgErr()
				}
			case "theme":
				if !d.AllArgs(&h.Theme) {
					return d.ArgErr()
				}
			case "base_url":
				if !d.AllArgs(&h.BaseURL) {
					return d.ArgErr()
				}
			case "highlight":
				var value string
				if !d.AllArgs(&value) {
					return d.ArgErr()
				}
				if value != "true" && value != "false" {
					return d.Err("highlight must be true or false")
				}
				h.Highlight = value == "true"
			case "cache_bytes":
				var raw string
				if !d.AllArgs(&raw) {
					return d.ArgErr()
				}
				n, err := strconv.ParseInt(raw, 10, 64)
				if err != nil || n < 0 || n > 1<<30 {
					return d.Err("cache_bytes must be 0..1073741824")
				}
				h.CacheBytes = &n
			case "cache_entries":
				var raw string
				if !d.AllArgs(&raw) {
					return d.ArgErr()
				}
				n, err := strconv.Atoi(raw)
				if err != nil || n < 0 || n > 65536 {
					return d.Err("cache_entries must be 0..65536")
				}
				h.CacheEntries = &n
			case "max_concurrent":
				var raw string
				if !d.AllArgs(&raw) {
					return d.ArgErr()
				}
				value, err := strconv.Atoi(raw)
				if err != nil || value < 1 || value > 256 {
					return d.Err("max_concurrent must be 1..256")
				}
				h.MaxConcurrent = value
			case "request_timeout":
				var raw string
				if !d.AllArgs(&raw) {
					return d.ArgErr()
				}
				value, err := caddy.ParseDuration(raw)
				if err != nil || value <= 0 {
					return d.Err("request_timeout must be positive")
				}
				h.RequestTimeout = caddy.Duration(value)
			default:
				return d.Errf("unknown nakova option %q", d.Val())
			}
		}
	}
	return nil
}
func parseCaddyfile(h httpcaddyfile.Helper) (caddyhttp.MiddlewareHandler, error) {
	var m Handler
	err := m.UnmarshalCaddyfile(h.Dispenser)
	return &m, err
}

type caddyLogger struct {
	logger *zap.Logger
	prefix string
}

func (l *caddyLogger) Enabled(context.Context, slog.Level) bool { return true }
func (l *caddyLogger) Handle(_ context.Context, r slog.Record) error {
	var fields []zap.Field
	r.Attrs(func(a slog.Attr) bool { fields = append(fields, zap.Any(l.prefix+a.Key, a.Value.Any())); return true })
	switch {
	case r.Level >= slog.LevelError:
		l.logger.Error(r.Message, fields...)
	case r.Level >= slog.LevelWarn:
		l.logger.Warn(r.Message, fields...)
	default:
		l.logger.Info(r.Message, fields...)
	}
	return nil
}
func (l *caddyLogger) WithAttrs(attrs []slog.Attr) slog.Handler {
	var fields []zap.Field
	for _, a := range attrs {
		fields = append(fields, zap.Any(l.prefix+a.Key, a.Value.Any()))
	}
	return &caddyLogger{l.logger.With(fields...), l.prefix}
}
func (l *caddyLogger) WithGroup(name string) slog.Handler {
	if name == "" {
		return l
	}
	return &caddyLogger{l.logger, l.prefix + name + "."}
}

var _ caddy.Module = (*Handler)(nil)
var _ caddy.Provisioner = (*Handler)(nil)
var _ caddyfile.Unmarshaler = (*Handler)(nil)
var _ caddyhttp.MiddlewareHandler = (*Handler)(nil)
