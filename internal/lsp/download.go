package lsp

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func fetchRelease(ctx context.Context, r release, dir string) error {
	if r.server == "gopls" {
		// The Go command verifies module contents and dependencies against the
		// checksum database. Pin the main module independently before compiling.
		out, err := goCommand(ctx, dir, "mod", "download", "-json", r.source+"@"+r.version).Output()
		if err != nil {
			return fmt.Errorf("go mod download %s@%s: %w (检查 GOPROXY 和网络)", r.source, r.version, err)
		}
		var mod struct{ Sum, Dir string }
		if json.Unmarshal(out, &mod) != nil || mod.Sum != r.digest || !filepath.IsAbs(mod.Dir) {
			return errors.New("gopls checksum mismatch")
		}
		return goCommand(ctx, mod.Dir, "build", "-mod=readonly", "-trimpath", "-o", filepath.Join(dir, r.entry()), ".").Run()
	}
	archive := filepath.Join(dir, "server.tar.gz")
	if err := r.download(ctx, archive); err != nil {
		return err
	}
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	err = extract(ctx, dir, f)
	f.Close()
	if err != nil {
		return err
	}
	return os.Remove(archive)
}

const maxDownload = 256 << 20

func (r release) download(ctx context.Context, path string) error {
	return r.downloadWith(ctx, path, secureClient(6*time.Minute))
}

func (r release) downloadWith(ctx context.Context, path string, client *http.Client) error {
	req, err := downloadRequest(ctx, r.source)
	if err != nil {
		return err
	}
	// Resume only within this installation. A server may ignore Range and
	// return the entire file. Both paths verify the full pinned digest.
	var offset int64
	h := sha256.New()
	var last error
	for attempt := range 3 {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}
		request := req.Clone(ctx)
		if offset > 0 {
			request.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		}
		resp, err := client.Do(request)
		if err != nil {
			last = err
			continue
		}
		flags := os.O_CREATE | os.O_WRONLY
		switch resp.StatusCode {
		case http.StatusOK:
			flags |= os.O_TRUNC
			offset = 0
			h.Reset()
		case http.StatusPartialContent:
			if offset == 0 || !strings.HasPrefix(resp.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-", offset)) {
				resp.Body.Close()
				return errors.New("unexpected download range")
			}
			flags |= os.O_APPEND
		default:
			resp.Body.Close()
			last = fmt.Errorf("download: %s", resp.Status)
			if resp.StatusCode < 500 && resp.StatusCode != 429 {
				return last
			}
			continue
		}
		f, err := os.OpenFile(path, flags, 0600)
		if err != nil {
			resp.Body.Close()
			return err
		}
		n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxDownload-offset+1))
		offset += n
		resp.Body.Close()
		if e := f.Close(); e != nil {
			return e
		}
		if offset > maxDownload {
			return errors.New("download exceeds size limit")
		}
		if err != nil {
			last = err
			continue
		}
		if fmt.Sprintf("sha256:%x", h.Sum(nil)) != r.digest {
			return errors.New("download size or SHA-256 mismatch")
		}
		return nil
	}
	return last
}

func extract(ctx context.Context, dir string, in io.Reader) error {
	gz, err := gzip.NewReader(in)
	if err != nil {
		return err
	}
	defer gz.Close()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	tr := tar.NewReader(gz)
	var total int64
	for count := 0; count < 10000; count++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(hdr.Name, "/")
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:") || !filepath.IsLocal(name) {
			return fmt.Errorf("unsafe archive path %q", name)
		}
		if hdr.Typeflag == tar.TypeDir {
			if err = root.MkdirAll(name, 0700); err != nil {
				return err
			}
			continue
		}
		total += hdr.Size
		if hdr.Typeflag != tar.TypeReg || total > 1<<30 {
			return errors.New("unsupported archive member or size")
		}
		if err = root.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return err
		}
		f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, tr)
		if e := f.Close(); err == nil {
			err = e
		}
		if err != nil {
			return err
		}
	}
	return errors.New("too many archive members")
}
