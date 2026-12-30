package web

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/littleli/nakova/internal/git"
)

var errHistoryStateChanged = errors.New("repository ancestry changed during cache load")

// Scope keys to one configured repository in one server generation. Cache
// values deliberately exclude rendered views, themes and mutable ref lists.
func cacheKey(repo Repository, operation string, args ...any) string {
	data, _ := json.Marshal(args)
	return repo.Name + "\x00" + operation + "\x00" + string(data)
}

func (s *Server) referenceInfo(ctx context.Context, repo Repository, ref git.Reference) (git.ReferenceInfo, error) {
	return memoized(ctx, s.cache, cacheKey(repo, "reference-v1", ref.Name, ref.Target), func() (git.ReferenceInfo, error) { return repo.Source.DescribeReference(ctx, ref) })
}

func (s *Server) historyPage(ctx context.Context, repo Repository, q git.HistoryQuery) (git.HistoryPage, error) {
	if s.cache == nil {
		return repo.Source.History(ctx, q)
	}
	for {
		pinned, err := repo.Source.PinHistory(ctx, q)
		if err != nil {
			return git.HistoryPage{}, err
		}
		state, err := repo.Source.HistoryState(ctx)
		if err != nil {
			return git.HistoryPage{}, err
		}
		page, err := memoized(ctx, s.cache, cacheKey(repo, "history-v1", state, pinned), func() (git.HistoryPage, error) {
			page, loadErr := repo.Source.History(ctx, pinned)
			after, stateErr := repo.Source.HistoryState(ctx)
			if stateErr != nil {
				return git.HistoryPage{}, stateErr
			}
			if after != state {
				return git.HistoryPage{}, errHistoryStateChanged
			}
			return page, loadErr
		})
		if errors.Is(err, errHistoryStateChanged) && ctx.Err() == nil {
			continue
		}
		return page, err
	}
}

func (s *Server) blamedFile(ctx context.Context, repo Repository, id, path string) (git.BlameResult, error) {
	if s.cache == nil {
		return repo.Source.Blame(ctx, id, path)
	}
	for {
		state, err := repo.Source.HistoryState(ctx)
		if err != nil {
			return git.BlameResult{}, err
		}
		result, err := memoized(ctx, s.cache, cacheKey(repo, "blame-myers-v1", state, id, path), func() (git.BlameResult, error) {
			result, loadErr := repo.Source.Blame(ctx, id, path)
			after, stateErr := repo.Source.HistoryState(ctx)
			if stateErr != nil {
				return git.BlameResult{}, stateErr
			}
			if after != state {
				return git.BlameResult{}, errHistoryStateChanged
			}
			return result, loadErr
		})
		if errors.Is(err, errHistoryStateChanged) && ctx.Err() == nil {
			continue
		}
		return result, err
	}
}
