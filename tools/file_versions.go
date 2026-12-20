package tools

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// FileVersions belongs to one agent. Only immutable fingerprints survive a call.
type FileVersions struct {
	reviewOwner *FileVersions // only publish an approved, successful commit
	mu          sync.Mutex
	files       map[string]fileVersion
	aliases     map[string]string
}

type fileVersion struct {
	info   os.FileInfo // nil means observed absent
	digest [sha256.Size]byte
}

type versionsKey struct{}

var standalone FileVersions

func WithFileVersions(ctx context.Context, v *FileVersions) context.Context {
	return context.WithValue(ctx, versionsKey{}, v)
}

// EnsureFileVersions gives standalone streams their own scope across tool calls.
func EnsureFileVersions(ctx context.Context) context.Context {
	if versions(ctx) == &standalone {
		return WithFileVersions(ctx, new(FileVersions))
	}
	return ctx
}

func versions(ctx context.Context) *FileVersions {
	if v, _ := ctx.Value(versionsKey{}).(*FileVersions); v != nil {
		return v
	}
	return &standalone
}

func (v *FileVersions) record(path, target string, info os.FileInfo, data []byte) {
	abs, _ := filepath.Abs(path)
	version := fileVersion{info, sha256.Sum256(data)}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.files == nil {
		v.files = make(map[string]fileVersion)
		v.aliases = make(map[string]string)
	}
	v.files[target] = version
	v.aliases[abs] = target
}

func sameFileVersion(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Mode() == b.Mode() && a.ModTime().Equal(b.ModTime())
}

func conflict(path string) error {
	return fmt.Errorf("文件版本冲突 (%s)，未写入。请重新 Read，核对最新内容后再提交", path)
}

// A successful explicit preview may replace an old baseline. Rendering the UI
// or starting a review must never silently rebase an outstanding edit.
func (v *FileVersions) snapshot(path, target string, overwrite bool) (os.FileInfo, []byte, error) {
	// On Windows an open read handle can prevent another agent's rename.
	defer lockUpdate(target)()
	abs, _ := filepath.Abs(path)
	v.mu.Lock()
	prior, known := v.files[target]
	previous := v.aliases[abs]
	v.mu.Unlock()
	if previous != "" && previous != target {
		return nil, nil, conflict(path)
	}
	if overwrite && (!known || prior.info == nil) {
		// A blind Write is create-only. Do not load an unbounded existing file just to reject it.
		if _, err := os.Lstat(target); os.IsNotExist(err) {
			return nil, nil, nil
		} else if err != nil {
			return nil, nil, err
		}
		return nil, nil, fmt.Errorf("%w；覆盖已有文件前必须先读取", conflict(path))
	}
	info, data, err := batchSnapshot(target)
	if known && (err != nil || !sameFileVersion(prior.info, info) ||
		prior.digest != sha256.Sum256(data)) {
		return nil, nil, conflict(path)
	}

	return info, data, err
}

// PinFileReview runs before sending the approval request, including when
// Update has no prior Read. Never refresh a stale version on approval.
func PinFileReview(ctx context.Context, path string, overwrite bool) (context.Context, error) {
	target, err := confineToWorkspace(path)
	if err != nil {
		return ctx, err
	}
	v := versions(ctx)
	info, data, err := v.snapshot(path, target, overwrite)
	if err != nil {
		return ctx, err
	}
	review := &FileVersions{reviewOwner: v}
	review.record(path, target, info, data)
	return WithFileVersions(ctx, review), nil
}

func (v *FileVersions) commit(path, target string, info os.FileInfo, original []byte, updated string) error {
	defer lockUpdate(target)()
	current, err := confineToWorkspace(path)
	if err != nil {
		return err
	}
	if current != target {
		return conflict(path)
	}
	var written os.FileInfo
	if info == nil {
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if os.IsExist(err) {
			return conflict(path)
		}
		if err != nil {
			return err
		}
		_, err = f.WriteString(updated)
		if err == nil {
			written, err = f.Stat()
		}
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	} else {
		written, err = replaceFile(target, info, original, updated)
		if err != nil {
			if os.IsNotExist(err) {
				return conflict(path)
			}
			return err
		}
	}
	// Use the committed handle, never adopt an external change by rereading.
	if v.reviewOwner != nil {
		v = v.reviewOwner
	}
	v.record(path, target, written, []byte(updated))
	CodeGraphInvalidate()
	return nil
}
