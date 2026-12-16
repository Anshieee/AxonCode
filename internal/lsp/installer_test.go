package lsp

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

func installFixture(t *testing.T) (*Manager, release, Query) {
	t.Helper()
	cleanDiscovery(t)
	t.Setenv("PATH", filepath.Join(runtime.GOROOT(), "bin"))
	t.Setenv("AXONCODE_LSP_INSTALL", "ask")
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "x.go"), []byte("package x"), 0600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	m := New(root, func(dir, path string, args ...string) *exec.Cmd {
		cmd := exec.Command(exe, "-test.run=^TestPortableServer$")
		cmd.Dir = dir
		cmd.Env = append(cmd.Environ(), "AXONCODE_TEST_STDIO=1")
		return cmd
	})
	t.Cleanup(m.Close)
	return m, registry["gopls"], Query{Op: "diagnostics", Path: "x.go"}
}

func TestInstallOnceAndResume(t *testing.T) {
	m, r, q := installFixture(t)
	dir, _ := r.directory()
	var prompts, fetches atomic.Int32
	m.fetch = func(ctx context.Context, r release, stage string) error {
		fetches.Add(1)
		return os.WriteFile(filepath.Join(stage, r.entry()), []byte("fixture"), 0700)
	}
	confirm := func(ctx context.Context, prompt string) bool {
		prompts.Add(1)
		return strings.Contains(prompt, r.version) && strings.Contains(prompt, r.source) && strings.Contains(prompt, dir)
	}
	done := make(chan error, 6)
	for range cap(done) {
		go func() {
			hits, err := m.QueryWithInstall(t.Context(), q, confirm)
			if err == nil && (len(hits) != 1 || hits[0].Message != "fixture diagnostic") {
				err = fmt.Errorf("query not resumed: %v", hits)
			}
			done <- err
		}()
	}
	for range cap(done) {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	current, err := r.read(dir)
	if err != nil || prompts.Load() != 1 || fetches.Load() != 1 || len(current.Versions) != 1 || current.Versions[current.Active].Digest != r.digest {
		t.Fatal(current, prompts.Load(), fetches.Load(), err)
	}
	if path, err := Resolve(r.server); err != nil || path != r.managed() {
		t.Fatal(path, err)
	}
	t.Setenv(executableKey(r.server), filepath.Join(t.TempDir(), "invalid"))
	if _, err := Resolve(r.server); err == nil {
		t.Fatal("ignored explicit path")
	}
}

func TestInstallPolicy(t *testing.T) {
	m, r, q := installFixture(t)
	m.fetch = func(context.Context, release, string) error { t.Fatal("unexpected download"); return nil }
	if _, err := m.QueryWithInstall(t.Context(), q, nil); err == nil {
		t.Fatal("missing server")
	}
	dir, _ := r.directory()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("noninteractive request wrote to home")
	}
	if _, err := m.QueryWithInstall(t.Context(), q, func(context.Context, string) bool { return false }); err == nil {
		t.Fatal("declined installation")
	}
	t.Setenv("AXONCODE_LSP_INSTALL", "off")
	if _, err := m.QueryWithInstall(t.Context(), q, func(context.Context, string) bool { t.Fatal("unexpected prompt"); return true }); err == nil {
		t.Fatal("disabled installation")
	}
}

func TestInstallFailuresKeepActive(t *testing.T) {
	for _, reason := range []string{"offline", "cancel", "handshake", "checksum"} {
		t.Run(reason, func(t *testing.T) {
			m, r, _ := installFixture(t)
			dir, _ := r.directory()
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			current, _ := r.read(dir)
			current.Active = "old"
			current.Versions["old"] = installation{Version: "old"}
			if err := current.save(dir); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			m.command = func(dir, path string, args ...string) *exec.Cmd { return exec.Command(filepath.Join(dir, "missing")) }
			m.fetch = func(ctx context.Context, r release, stage string) error {
				if err := os.WriteFile(filepath.Join(stage, r.entry()), nil, 0700); err != nil {
					return err
				}
				switch reason {
				case "offline":
					return errors.New("offline")
				case "cancel":
					cancel()
				case "checksum":
					server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "tampered") }))
					defer server.Close()
					r.source = server.URL
					err := r.downloadWith(ctx, filepath.Join(stage, "archive"), server.Client())
					if err == nil || !strings.Contains(err.Error(), "SHA-256") {
						t.Fatalf("checksum: %v", err)
					}
					return err
				}
				return nil
			}
			if err := m.install(ctx, r, dir, current); err == nil {
				t.Fatal("activated invalid installation")
			}
			files, err := os.ReadDir(dir)
			if err != nil || len(files) != 1 || files[0].Name() != "manifest.json" {
				t.Fatal(files, err)
			}
			if after, err := r.read(dir); err != nil || after.Active != "old" {
				t.Fatal(after, err)
			}
		})
	}
}

func TestUnsafeArchive(t *testing.T) {
	for _, name := range []string{"../bad", "/abs", "a/../../b", "C:/bad", "a\\..\\bad", "symlink", "hardlink", "plugin.jar"} {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		if err := tw.WriteHeader(&tar.Header{Name: "first.txt", Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		h := tar.Header{Name: name, Typeflag: tar.TypeReg}
		switch name {
		case "symlink":
			h.Typeflag = tar.TypeSymlink
			h.Linkname = "../target"
		case "hardlink":
			h.Typeflag = tar.TypeLink
			h.Linkname = "target"
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		tw.Close()
		gz.Close()
		if err := extract(t.Context(), t.TempDir(), &buf); (err == nil) != (name == "plugin.jar") {
			t.Errorf("%q: %v", name, err)
		}
	}
}

func TestResumeVerifiedDownload(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Content-Length", "6")
			fmt.Fprint(w, "abc")
			return
		}
		if req.Header.Get("Range") != "bytes=3-" {
			t.Error(req.Header)
		}
		w.Header().Set("Content-Range", "bytes 3-5/6")
		w.WriteHeader(http.StatusPartialContent)
		fmt.Fprint(w, "def")
	}))
	defer server.Close()
	r := release{source: server.URL, digest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("abcdef")))}
	path := filepath.Join(t.TempDir(), "archive")
	if err := r.downloadWith(t.Context(), path, server.Client()); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "abcdef" {
		t.Fatal(string(data), err)
	}
}

func TestManagerCloseCancelsInstall(t *testing.T) {
	m, r, q := installFixture(t)
	t.Setenv("AXONCODE_LSP_INSTALL", "allow")
	started := make(chan struct{})
	m.fetch = func(ctx context.Context, r release, stage string) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}
	done := make(chan error, 1)
	go func() { _, err := m.QueryWithInstall(t.Context(), q, nil); done <- err }()
	select {
	case <-started:
	case err := <-done:
		t.Fatal(err)
	}
	m.Close()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	dir, _ := r.directory()
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 || files[0].Name() != "install.lock" {
		t.Fatal(files, err)
	}
}
