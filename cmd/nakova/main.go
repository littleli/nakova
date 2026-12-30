// nakova is a small self-hosted HTTP Git browser.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/littleli/nakova/internal/git"
	"github.com/littleli/nakova/internal/web"
)

func main() {
	if err := run(); err != nil {
		slog.Error("nakova stopped", "error", err)
		os.Exit(1)
	}
}

var version = "dev"

func buildVersion() string {
	if version != "dev" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return version
}

func run() error {
	showVersion := flag.Bool("version", false, "print build version and exit")
	listen := flag.String("listen", "127.0.0.1:8080", "HTTP listen address")
	title := flag.String("title", "nakova", "site title")
	theme := flag.String("theme", "", "directory of template overrides and optional style.css")
	baseURL := flag.String("base-url", "", "canonical HTTP(S) origin for absolute feed URLs")
	highlight := flag.Bool("highlight", false, "enable optional source highlighting (requires -tags=highlight build)")
	cacheBytes := flag.Int64("cache-bytes", web.DefaultCacheBytes, "maximum retained cache bytes; 0 disables caching")
	cacheEntries := flag.Int("cache-entries", web.DefaultCacheEntries, "maximum retained cache entries; 0 disables caching")
	concurrent := flag.Int("max-concurrent", 8, "maximum active browsing requests (1..256)")
	timeout := flag.Duration("request-timeout", 10*time.Second, "cooperative deadline per browsing request")
	var specs []string
	clones := make(map[string]string)
	descriptions := make(map[string]string)
	flag.Func("repo", "repository path or name=path; repeat to publish multiple repositories", func(value string) error { specs = append(specs, value); return nil })
	flag.Func("clone-url", "external clone URL as name=url; repeat per repository", repositoryOption("clone URL", clones))
	flag.Func("description", "repository description as name=text; repeat per repository", repositoryOption("description", descriptions))
	flag.Parse()
	if *showVersion {
		fmt.Fprintln(os.Stdout, buildVersion())
		return nil
	}
	if len(specs) == 0 || flag.NArg() != 0 {
		return errors.New("usage: nakova -repo [name=]path [-repo name=path] [-listen 127.0.0.1:8080] [-theme directory]")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	l, err := git.Load()
	if err != nil {
		return err
	}
	defer l.Close()
	var repos []web.Repository
	for _, spec := range specs {
		name, p, err := repoSpec(spec)
		if err != nil {
			return err
		}
		repo, err := l.Open(ctx, p)
		if err != nil {
			return fmt.Errorf("repository %q: %w", name, err)
		}
		repos = append(repos, web.Repository{Name: name, Source: repo, CloneURL: clones[name], Description: descriptions[name]})
		delete(clones, name)
		delete(descriptions, name)
	}
	if len(clones) > 0 {
		return errors.New("clone URL refers to an unconfigured repository")
	}
	if len(descriptions) > 0 {
		return errors.New("description refers to an unconfigured repository")
	}
	handler, err := web.New(web.Config{Title: *title, ThemeDir: *theme, BaseURL: *baseURL, Highlight: *highlight, CacheBytes: *cacheBytes, CacheEntries: *cacheEntries, DisableCache: *cacheBytes == 0 || *cacheEntries == 0, Repositories: repos, MaxConcurrent: *concurrent, RequestTimeout: *timeout})
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    32 << 10,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()
	slog.Info("nakova listening", "address", listener.Addr().String(), "repositories", len(repos), "libgit2", l.Version)
	select {
	case err := <-failed:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return err
		}
		err := <-failed
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}

func repositoryOption(label string, values map[string]string) func(string) error {
	return func(value string) error {
		name, raw, ok := strings.Cut(value, "=")
		if !ok || name == "" || raw == "" {
			return fmt.Errorf("%s must be name=value", label)
		}
		if _, ok := values[name]; ok {
			return fmt.Errorf("duplicate %s", label)
		}
		values[name] = raw
		return nil
	}
}

func repoSpec(spec string) (string, string, error) {
	name, p, explicit := strings.Cut(spec, "=")
	if !explicit {
		p = spec
		absolute, err := filepath.Abs(p)
		if err != nil {
			return "", "", err
		}
		name = strings.TrimSuffix(filepath.Base(absolute), ".git")
	}
	if name == "" || p == "" {
		return "", "", errors.New("repository must be a path or name=path")
	}
	return name, p, nil
}
