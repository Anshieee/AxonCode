package lsp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Native archives require an independent pin before any network access.
func (m *Manager) prepareRelease(ctx context.Context, r release, dir string) (string, error) {
	switch {
	case r.npmPackage != "":
		return r.installNPM(ctx, dir)
	case r.server == "rust-analyzer" || r.server == "clangd":
		return r.installNative(ctx, dir)
	case r.server == "csharp-ls":
		return r.installDotnet(ctx, dir)
	case r.digest != "":
		return r.digest, m.fetch(ctx, r, dir)
	default:
		return "", errors.New("no verified installation source")
	}
}

func (r release) validDigest(value string) bool {
	if r.digest != "" {
		return value == r.digest
	}
	return validSHA256(value)
}

func validSHA256(value string) bool {
	hexSum, ok := strings.CutPrefix(value, "sha256:")
	b, err := hex.DecodeString(hexSum)
	return ok && err == nil && len(b) == sha256.Size
}

func secureClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) > 5 {
			return errors.New("unsafe download redirect")
		}
		return nil
	}}
}

func downloadRequest(ctx context.Context, source string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return nil, err
	}
	if req.URL.Scheme != "https" || req.URL.Hostname() == "" || req.URL.User != nil {
		return nil, errors.New("expected HTTPS release URL")
	}
	return req, nil
}

func getPackage(ctx context.Context, url string, limit int64, dst io.Writer) error {
	req, err := downloadRequest(ctx, url)
	if err != nil {
		return err
	}
	resp, err := secureClient(2 * time.Minute).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", url, resp.Status)
	}
	n, err := io.Copy(dst, io.LimitReader(resp.Body, limit+1))
	if n > limit {
		return errors.New("response too large")
	}
	return err
}

// Verify the NuGet signature before exposing the package to tool install.
// Only the verified local feed is visible during restore.
func (r release) installDotnet(ctx context.Context, dir string) (string, error) {
	feed := filepath.Join(dir, "feed")
	if err := os.Mkdir(feed, 0700); err != nil {
		return "", err
	}
	name := r.server + "." + r.version + ".nupkg"
	path := filepath.Join(feed, name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	err = getPackage(ctx, r.source+"/"+r.version+"/"+name, maxDownload, io.MultiWriter(f, h))
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return "", err
	}
	cfg := filepath.Join(dir, "NuGet.Config")
	if err = os.WriteFile(cfg, []byte(`<configuration><packageSources><clear/><add key="verified" value="./feed" /></packageSources></configuration>`), 0600); err != nil {
		return "", err
	}
	run := func(args ...string) error {
		cmd := packageCommand(ctx, dir, "dotnet", args...)
		cmd.Env = append(cmd.Env, "DOTNET_CLI_HOME="+dir, "NUGET_PACKAGES="+filepath.Join(dir, "packages"), "NUGET_FALLBACK_PACKAGES=")
		return cmd.Run()
	}
	if err = run("nuget", "verify", path, "--all", "--configfile", cfg); err != nil {
		return "", fmt.Errorf("NuGet signature verification: %w", err)
	}
	if err = run("tool", "install", r.server, "--version", r.version, "--tool-path", filepath.Join(dir, "tool"), "--configfile", cfg); err != nil {
		return "", fmt.Errorf("dotnet tool install: %w", err)
	}
	removeTempDir(feed)
	return fmt.Sprintf("sha256:%x", h.Sum(nil)), nil
}
