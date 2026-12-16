package lsp

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallDecisionScope(t *testing.T) {
	for _, decline := range []bool{true, false} {
		t.Run(fmt.Sprint(decline), func(t *testing.T) {
			m, _, q := installFixture(t)
			prompts, downloads := 0, 0
			m.fetch = func(context.Context, release, string) error { downloads++; return errors.New("offline") }
			ask := func(context.Context, string) bool { prompts++; return !decline }
			for range 3 {
				if _, err := m.QueryWithInstall(t.Context(), q, ask); err == nil {
					t.Fatal("unexpected installation")
				}
			}
			want := 1
			if decline {
				want = 0
			}
			if prompts != 1 || downloads != want {
				t.Fatal(prompts, downloads)
			}
			t.Setenv("AXONCODE_LSP_INSTALL", "allow")
			_, _ = m.QueryWithInstall(t.Context(), q, nil)
			if downloads != want+1 {
				t.Fatal("policy change did not permit retry")
			}
		})
	}
}

func TestCleanupOnlyInterruptedStages(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{".stage-aborted", ".stage-user", ".stage-recorded", "old"} {
		path := filepath.Join(dir, name)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if name != ".stage-user" {
			if err := os.WriteFile(filepath.Join(path, stageMarker), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	cleanupStages(dir, manifest{Versions: map[string]installation{".stage-recorded": {}}})
	if _, err := os.Stat(filepath.Join(dir, ".stage-aborted")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, name := range []string{".stage-user", ".stage-recorded", "old"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReleaseTrust(t *testing.T) {
	r := registry["rust-analyzer"]
	key := executableKey(r.server) + "_SHA256"
	name := r.assetNames()[0]
	digest := strings.Repeat("a", 64)
	for _, bad := range []string{"", "other/" + name + "=" + digest, r.version + "/other=" + digest, r.version + "/" + name + "=bad"} {
		t.Setenv(key, bad)
		if _, err := r.pinned(); err == nil {
			t.Fatal(bad)
		}
	}
	t.Setenv(key, r.version+"/"+name+"="+digest)
	got, err := r.pinned()
	if err != nil || got.digest != "sha256:"+digest || got.source != r.source+"/releases/download/"+r.version+"/"+name {
		t.Fatal(got, err)
	}
	if _, err := downloadRequest(t.Context(), "http://example.invalid/file"); err == nil {
		t.Fatal("accepted plaintext")
	}
}

func TestNativeArchiveStaging(t *testing.T) {
	for _, tc := range []string{"../escape", "/abs", "C:/abs", "a\\bad", "symlink", "too-many", "missing", "duplicate", "valid"} {
		t.Run(tc, func(t *testing.T) {
			m, fixture, _ := installFixture(t)
			r := registry["clangd"]
			dir := t.TempDir()
			archive := filepath.Join(dir, "fixture.zip")
			file, err := os.Create(archive)
			if err != nil {
				t.Fatal(err)
			}
			z := zip.NewWriter(file)
			prefix := "clangd_" + r.version + "/"
			add := func(name string, mode os.FileMode) {
				h := &zip.FileHeader{Name: name}
				h.SetMode(mode)
				w, e := z.CreateHeader(h)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = w.Write([]byte("fixture")); e != nil {
					t.Fatal(e)
				}
			}
			// An error after a valid member must discard even the files already written.
			add(prefix+"lib/header.h", 0600)
			if tc != "missing" {
				add(prefix+r.entry(), 0700)
			}
			switch tc {
			case "symlink":
				add("link", os.ModeSymlink|0777)
			case "too-many":
				for i := range 9999 {
					add(fmt.Sprintf("file%d", i), 0600)
				}
			case "duplicate":
				add(r.entry(), 0700)
			case "valid", "missing":
			default:
				add(tc, 0600)
			}
			if err = z.Close(); err != nil {
				t.Fatal(err)
			}
			if err = file.Close(); err != nil {
				t.Fatal(err)
			}
			if tc == "valid" {
				dst := t.TempDir()
				if err = r.unpackNative(t.Context(), archive, dst, "fixture.zip"); err != nil {
					t.Fatal(err)
				}
				if _, err = os.Stat(filepath.Join(dst, r.entry())); err != nil {
					t.Fatal(err)
				}
				return
			}
			// Use the installer fetch seam so the production staging cleanup runs.
			m.fetch = func(ctx context.Context, _ release, stage string) error {
				err := r.unpackNative(ctx, archive, stage, "fixture.zip")
				if err == nil {
					t.Fatal("accepted invalid archive")
				}
				return err
			}
			if err = m.install(t.Context(), fixture, dir, manifest{}); err == nil {
				t.Fatal("activated invalid archive")
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || entries[0].Name() != "fixture.zip" {
				t.Fatal(entries, err)
			}
		})
	}
}
