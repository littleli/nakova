package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mime"
	"net/http"
	"os"
	"time"

	"github.com/littleli/nakova/internal/git"
)

type limitedWriter struct {
	w    io.Writer
	left int64
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.left {
		return 0, git.ErrLimit
	}
	n, err := w.w.Write(p)
	w.left -= int64(n)
	return n, err
}

func (s *Server) snapshot(w http.ResponseWriter, r *http.Request) {
	repo, v, ok := s.selection(w, r, "format")
	if !ok {
		return
	}
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "tar.gz"
	}
	if v.Path != "" || (format != "tar.gz" && format != "zip") {
		s.fail(w, r, 400, "Choose tar.gz or zip for a complete repository snapshot")
		return
	}
	name := repo.Name + "-" + v.Commit[:12]
	var prepared *os.File
	var etag string
	defer func() {
		if prepared != nil {
			prepared.Close()
			os.Remove(prepared.Name())
		}
	}()
	key := cacheKey(repo, "snapshot-v1", v.Commit, format, name)
	produce := func() ([]byte, error) {
		var err error
		prepared, etag, err = prepareSnapshot(r.Context(), repo, v.Commit, format, name)
		if err != nil {
			return nil, err
		}
		if s.cache == nil {
			return nil, nil
		}
		stat, err := prepared.Stat()
		if err != nil {
			return nil, err
		}
		if stat.Size()+int64(len(key)+cacheEntryOverhead) > int64(s.cache.maxEntry) {
			return nil, nil
		}
		data, err := io.ReadAll(io.LimitReader(prepared, int64(s.cache.maxEntry)+1))
		if err != nil {
			return nil, err
		}
		prepared.Close()
		os.Remove(prepared.Name())
		prepared = nil
		return data, nil
	}
	var data []byte
	var err error
	if s.cache == nil {
		data, err = produce()
	} else {
		data, err = s.cache.load(r.Context(), key, produce)
	}
	if err != nil {
		s.gitError(w, r, err)
		return
	}
	if data == nil && prepared == nil {
		prepared, etag, err = prepareSnapshot(r.Context(), repo, v.Commit, format, name)
		if err != nil {
			s.gitError(w, r, err)
			return
		}
	}
	contentType := "application/gzip"
	if format == "zip" {
		contentType = "application/zip"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name + "." + format}))
	// Validators describe the actual bytes, including modes and encoding. A
	// generator fix must not return 304 for an older archive of the same commit.
	if data != nil {
		sum := sha256.Sum256(data)
		etag = `"` + hex.EncodeToString(sum[:]) + `"`
	}
	w.Header().Set("ETag", etag)
	if data != nil {
		http.ServeContent(w, r, name+"."+format, time.Time{}, bytes.NewReader(data))
	} else {
		http.ServeContent(w, r, name+"."+format, time.Time{}, prepared)
	}
}

// Archive spooling remains bounded and completes before success headers. Large
// archives bypass memory admission and retain the original disk-serving path.
func prepareSnapshot(ctx context.Context, repo Repository, id, format, name string) (f *os.File, etag string, err error) {
	f, err = os.CreateTemp("", "nakova-snapshot-*")
	if err != nil {
		return nil, "", err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(f.Name())
			f = nil
		}
	}()
	digest := sha256.New()
	err = repo.Source.Archive(ctx, id, format, name, io.MultiWriter(&limitedWriter{f, git.MaxArchiveBytes + (8 << 20)}, digest))
	if err != nil {
		return
	}
	_, err = f.Seek(0, io.SeekStart)
	if err != nil {
		return
	}
	etag = `"` + hex.EncodeToString(digest.Sum(nil)) + `"`
	return
}
