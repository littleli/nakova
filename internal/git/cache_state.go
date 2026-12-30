package git

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// HistoryState is read live for cached ancestry-dependent results. Ref names
// are resolved separately; fetch/unshallow or graft changes must also miss even
// when the requested tip's object ID did not change. No native handle escapes.
func (r *Repository) HistoryState(ctx context.Context) (string, error) {
	var state string
	err := r.withRepo(ctx, func(repo uintptr) error {
		dir := r.lib.a.repoCommonDir(repo)
		hash := sha256.New()
		hash.Write([]byte(dir))
		hash.Write([]byte{0})
		for _, name := range []string{"shallow", "info/grafts"} {
			if err := ctx.Err(); err != nil {
				return err
			}
			hash.Write([]byte(name))
			hash.Write([]byte{0})
			f, err := os.Open(filepath.Join(dir, name))
			if errors.Is(err, os.ErrNotExist) {
				hash.Write([]byte{0})
				continue
			}
			if err != nil {
				return err
			}
			n, err := io.Copy(hash, io.LimitReader(f, (1<<20)+1))
			f.Close()
			if err != nil {
				return err
			}
			if n > 1<<20 {
				return ErrLimit
			}
			hash.Write([]byte{0xff})
		}
		state = hex.EncodeToString(hash.Sum(nil))
		return nil
	})
	return state, err
}

// PinHistory resolves live revision/range names before cache lookup. A cached
// page never substitutes for resolving HEAD, branches or tags on a new request.
func (r *Repository) PinHistory(ctx context.Context, q HistoryQuery) (HistoryQuery, error) {
	if err := q.Validate(); err != nil {
		return q, err
	}
	err := r.withRepo(ctx, func(repo uintptr) error {
		tips, _, canonical, err := r.historyScope(repo, q)
		if err != nil {
			return err
		}
		q.Revision = oidString(&tips[len(tips)-1])
		q.Range = canonical
		return nil
	})
	return q, err
}
