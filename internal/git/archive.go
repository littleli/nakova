//go:build (darwin || linux) && (amd64 || arm64)

package git

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

const MaxArchiveBytes = 128 << 20
const MaxArchiveEntries = 10000

// Archive writes a deterministic snapshot of a commit tree using Git's default
// tar/ZIP permission profiles. It preserves executable bits and symlink targets,
// represents gitlinks as empty directories, and
// does not evaluate export-ignore/export-subst or follow submodule contents.
// Callers should spool output before returning a successful HTTP response.
func (r *Repository) Archive(ctx context.Context, rev, format, prefix string, w io.Writer) error {
	if format != "tar.gz" && format != "zip" {
		return errors.New("archive format must be tar.gz or zip")
	}
	if prefix == "" || strings.ContainsAny(prefix, "/\\\x00") || prefix == "." || prefix == ".." {
		return errors.New("invalid archive prefix")
	}
	return r.withRepo(ctx, func(repo uintptr) error {
		a := &r.lib.a
		commit, err := r.resolveCommit(repo, rev)
		if err != nil {
			return err
		}
		defer a.objectFree(commit)
		stamp := time.Unix(r.copyCommit(commit).Committer.UnixSeconds, 0).UTC()
		var root uintptr
		if err := r.lib.check("archive tree", a.commitTree(&root, commit)); err != nil {
			return err
		}
		defer a.objectFree(root)
		var tw *tar.Writer
		var zw *zip.Writer
		var gz *gzip.Writer
		if format == "zip" {
			zw = zip.NewWriter(w)
		} else {
			gz = gzip.NewWriter(w)
			gz.ModTime = stamp
			tw = tar.NewWriter(gz)
		}
		writeEntry := func(name string, mode os.FileMode, data []byte) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if mode.IsDir() {
				name += "/"
			}
			if zw != nil {
				h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: stamp}
				// Git uses DOS attributes for ordinary files/directories and
				// explicit Unix attributes for executables and symlinks.
				if mode&os.ModeSymlink != 0 || (!mode.IsDir() && mode.Perm()&0111 != 0) {
					h.SetMode(mode)
				}
				if mode.IsDir() {
					h.Method = zip.Store
					h.ExternalAttrs = 0x10
				}
				entry, err := zw.CreateHeader(h)
				if err != nil {
					return err
				}
				_, err = entry.Write(data)
				return err
			}
			// Match git archive's default tar.umask=0002 permission profile.
			h := &tar.Header{Name: name, Mode: int64(mode.Perm() | 0020), ModTime: stamp, Typeflag: tar.TypeReg, Size: int64(len(data))}
			if mode.IsDir() {
				h.Typeflag = tar.TypeDir
				h.Size = 0
			}
			if mode&os.ModeSymlink != 0 {
				h.Typeflag = tar.TypeSymlink
				h.Linkname = string(data)
				h.Size = 0
			}
			if err := tw.WriteHeader(h); err != nil {
				return err
			}
			if h.Typeflag == tar.TypeReg {
				_, err := tw.Write(data)
				return err
			}
			return nil
		}
		if err := writeEntry(prefix, os.ModeDir|0755, nil); err != nil {
			return err
		}
		entries, total := 0, 0
		var walk func(uintptr, string, int) error
		walk = func(tree uintptr, dir string, depth int) error {
			if depth > 64 {
				return ErrLimit
			}
			for i, n := uintptr(0), a.treeCount(tree); i < n; i++ {
				if err := ctx.Err(); err != nil {
					return err
				}
				entries++
				if entries > MaxArchiveEntries {
					return ErrLimit
				}
				e := a.treeEntryByIndex(tree, i)
				name := a.treeEntryName(e)
				if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
					return fmt.Errorf("invalid snapshot entry")
				}
				name = dir + "/" + name
				switch a.treeEntryType(e) {
				case 1:
					if err := writeEntry(name, os.ModeDir|0755, nil); err != nil {
						return err
					}
				case 2:
					err := func() error {
						var child uintptr
						if err := r.lib.check("archive subtree", a.treeLookup(&child, repo, a.treeEntryID(e))); err != nil {
							return err
						}
						defer a.objectFree(child)
						if err := writeEntry(name, os.ModeDir|0755, nil); err != nil {
							return err
						}
						return walk(child, name, depth+1)
					}()
					if err != nil {
						return err
					}
				case 3:
					blob, err := r.readBlob(ctx, repo, a.treeEntryID(e))
					if err != nil {
						return err
					}
					total += len(blob.Data)
					if total > MaxArchiveBytes {
						return ErrLimit
					}
					mode := os.FileMode(a.treeEntryMode(e) & 0777)
					if a.treeEntryMode(e) == 0120000 {
						mode = os.ModeSymlink | 0777
					}
					if err := writeEntry(name, mode, blob.Data); err != nil {
						return err
					}
				default:
					return ErrObjectType
				}
			}
			return nil
		}
		if err := walk(root, prefix, 0); err != nil {
			return err
		}
		if zw != nil {
			return zw.Close()
		}
		if err := tw.Close(); err != nil {
			return err
		}
		return gz.Close()
	})
}
