// gitprobe exercises the experimental backend against a local repository.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"time"

	"github.com/littleli/nakova/internal/git"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	path := flag.String("repo", ".", "local working or bare repository")
	rev := flag.String("rev", "HEAD", "commit-ish to inspect")
	file := flag.String("file", "", "optional repository-relative blob path")
	workers := flag.Int("workers", 8, "parallel readers")
	iterations := flag.Int("iterations", 10, "operation groups per reader")
	retain := flag.Bool("retain-library", false, "diagnostic: leave libgit2 loaded at exit for native leak-check comparison")
	flag.Parse()
	if *workers < 1 || *workers > 256 || *iterations < 1 || *iterations > 10000 {
		return fmt.Errorf("workers must be 1..256; iterations 1..10000")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	l, err := git.Load()
	if err != nil {
		return err
	}
	if !*retain {
		defer l.Close()
	}
	r, err := l.Open(ctx, *path)
	if err != nil {
		return err
	}
	// Resolve once so concurrent groups all inspect the same immutable commit.
	id, err := r.Resolve(ctx, *rev)
	if err != nil {
		return err
	}
	commit, err := r.Commit(ctx, id)
	if err != nil {
		return err
	}
	refs, err := r.Refs(ctx)
	if err != nil {
		return err
	}
	entries, err := r.Tree(ctx, id, "")
	if err != nil {
		return err
	}
	old := ""
	if len(commit.Parents) != 0 {
		old = commit.Parents[0]
	}
	// Do not pretend a shallow boundary is a root, or request missing parents.
	// Use an explicit same-commit comparison and report that choice below.
	if commit.Shallow {
		old = id
	}
	changes, err := r.Diff(ctx, old, id)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	start := time.Now()
	var wg sync.WaitGroup
	var completed atomic.Int64
	failures := make(chan error, *workers)
	for range *workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range *iterations {
				if _, e := r.Refs(ctx); e != nil {
					failures <- e
					cancel()
					return
				}
				if _, e := r.Log(ctx, id, 20); e != nil {
					failures <- e
					cancel()
					return
				}
				if _, e := r.Tree(ctx, id, ""); e != nil {
					failures <- e
					cancel()
					return
				}
				if _, e := r.Diff(ctx, old, id); e != nil {
					failures <- e
					cancel()
					return
				}
				if *file != "" {
					if _, e := r.Blob(ctx, id, *file); e != nil {
						failures <- e
						cancel()
						return
					}
				}
				completed.Add(1)
			}
		}()
	}
	wg.Wait()
	close(failures)
	for e := range failures {
		return e
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		Library, Version, Commit, Author         string
		Refs, RootEntries, ChangedFiles, Workers int
		CompletedGroups                          int64
		Elapsed                                  string
		ComparisonBase                           string
		Shallow                                  bool
	}{l.Path, l.Version, id, commit.Author.Name, len(refs), len(entries), len(changes), *workers, completed.Load(), time.Since(start).String(), old, commit.Shallow})
}
