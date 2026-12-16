package lsp

import (
	"archive/zip"

	"compress/gzip"
	"context"

	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func (r release) assetNames() []string {
	if r.server == "clangd" {
		osName := map[string]string{"linux": "linux", "windows": "windows", "darwin": "mac"}[runtime.GOOS]
		return []string{"clangd-" + osName + "-" + r.version + ".zip"}
	}
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	target := map[string]string{"linux": "unknown-linux-gnu", "windows": "pc-windows-msvc", "darwin": "apple-darwin"}[runtime.GOOS]
	name := "rust-analyzer-" + arch + "-" + target
	if runtime.GOOS == "windows" {
		return []string{name + ".zip", name + ".exe.gz"}
	}
	return []string{name + ".gz"}
}

// A release API cannot independently authenticate its own binaries. Only
// accept a locally trusted pin tied to the exact version and asset name.
// The environment never supplies a URL or executable path here.
func (r release) pinned() (release, error) {
	if r.server != "rust-analyzer" && r.server != "clangd" {
		return r, nil
	}
	key := executableKey(r.server) + "_SHA256"
	target, sum, _ := strings.Cut(os.Getenv(key), "=")
	for _, name := range r.assetNames() {
		if target == r.version+"/"+name && validSHA256("sha256:"+sum) {
			r.source += "/releases/download/" + target
			r.digest = "sha256:" + strings.ToLower(sum)
			return r, nil
		}
	}
	return r, fmt.Errorf("缺少可信的发行包摘要，请设置 %s=%s/%s=<SHA-256>", key, r.version, r.assetNames()[0])
}

func (r release) installNative(ctx context.Context, dir string) (string, error) {
	if !validSHA256(r.digest) {
		return "", errors.New("missing native release pin")
	}
	path := filepath.Join(dir, "archive")
	if err := r.download(ctx, path); err != nil {
		return "", err
	}
	if err := r.unpackNative(ctx, path, dir, filepath.Base(r.source)); err != nil {
		return "", err
	}
	return r.digest, os.Remove(path)
}

func (r release) unpackNative(ctx context.Context, path, dir, name string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	var remaining int64 = 1 << 30
	write := func(dst string, src io.Reader) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := root.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			return err
		}
		mode := os.FileMode(0600)
		if dst == r.entry() {
			mode = 0700
		}
		f, err := root.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		n, err := io.Copy(f, io.LimitReader(src, remaining+1))
		if e := f.Close(); err == nil {
			err = e
		}
		remaining -= n
		if remaining < 0 {
			return errors.New("expanded release too large")
		}
		return err
	}
	if strings.HasSuffix(name, ".gz") {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		gz, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		defer gz.Close()
		return write(r.entry(), gz)
	}
	z, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer z.Close()
	if len(z.File) > 10000 {
		return errors.New("too many ZIP members")
	}
	found := false
	for _, f := range z.File {
		member := strings.TrimSuffix(f.Name, "/")
		if !fs.ValidPath(member) || !filepath.IsLocal(member) || strings.ContainsAny(member, "\\:") || f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("invalid ZIP member %q", member)
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if !f.Mode().IsRegular() {
			return errors.New("unsupported ZIP entry")
		}
		// Keep clang's resource headers adjacent to bin/clangd.
		dst := strings.TrimPrefix(member, "clangd_"+r.version+"/")
		if r.server == "rust-analyzer" {
			if filepath.Base(member) != r.entry() {
				continue
			}
			dst = r.entry()
		}
		src, err := f.Open()
		if err != nil {
			return err
		}
		err = write(dst, src)
		src.Close()
		if err != nil {
			return err
		}
		found = found || dst == r.entry()
	}
	if !found {
		return fmt.Errorf("missing %s in release", r.entry())
	}
	return nil
}
