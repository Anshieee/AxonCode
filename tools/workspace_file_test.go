package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceRequired(t *testing.T) {
	defer SetSandboxMode(CurrentSandboxMode())
	path := batchFixture(t, "old")
	missing := filepath.Join(filepath.Dir(path), "nested", "new")
	useWorkspace(t, "")
	for _, mode := range []SandboxMode{SandboxNative, SandboxDocker} {
		SetSandboxMode(mode)
		for _, r := range []ToolResult{
			WriteFile(map[string]any{"path": missing, "content": "new"}),
			EditFile(map[string]any{"path": path, "old_string": "old", "new_string": "new"}),
			EditFile(map[string]any{"path": path, "edits": []any{batchPair("old", "new")}}),
			EditFile(map[string]any{"path": path, "edits": []any{batchPair("old", "new")}, "dry_run": true}),
		} {
			if r.Success || !strings.Contains(r.Output, "workspace 未初始化") {
				t.Fatalf("%s: %+v", mode, r)
			}
		}
		if _, ok := PreviewEditFile(path, "old", false); ok {
			t.Fatal("preview without a workspace")
		}
		if _, err := PinFileReview(t.Context(), path, false); err == nil {
			t.Fatal("review without a workspace")
		}
		checkBatchFile(t, path, "old")
	}
}

func TestWorkspaceFileOperations(t *testing.T) {
	defer SetSandboxMode(CurrentSandboxMode())
	for _, mode := range []SandboxMode{SandboxNative, SandboxDocker, SandboxOff} {
		t.Run(string(mode), func(t *testing.T) {
			SetSandboxMode(mode)
			dir := t.TempDir()
			if mode == SandboxOff {
				useWorkspace(t, "")
			} else {
				useWorkspace(t, dir)
			}
			path := filepath.Join(dir, "sub", "nested", "file")
			var v FileVersions
			for _, content := range []string{"first", "second"} {
				if r := v.WriteFile(map[string]any{"path": path, "content": content}); !r.Success {
					t.Fatal(r.Output)
				}
				checkBatchFile(t, path, content)
			}
			if r := v.EditFile(map[string]any{"path": path, "old_string": "second", "new_string": "third"}); !r.Success {
				t.Fatal(r.Output)
			}
			checkBatchFile(t, path, "third")
		})
	}
}

func TestWorkspaceRejectsRedirectedRoot(t *testing.T) {
	outside := batchFixture(t, "old")
	alias := filepath.Join(t.TempDir(), "workspace")
	batchDirectoryLink(t, t.TempDir(), alias)
	useWorkspace(t, alias)
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	batchDirectoryLink(t, filepath.Dir(outside), alias)
	path := filepath.Join(alias, filepath.Base(outside))
	for _, r := range []ToolResult{
		WriteFile(map[string]any{"path": filepath.Join(alias, "nested", "new"), "content": "bad"}),
		EditFile(map[string]any{"path": path, "old_string": "old", "new_string": "bad"}),
	} {
		if r.Success || !strings.Contains(r.Output, "workspace 已变更") {
			t.Fatal(r)
		}
	}
	checkBatchFile(t, outside, "old")
}

func TestWorkspaceParentRedirectAfterAuthorization(t *testing.T) {
	outside := batchFixture(t, "old")
	dir := t.TempDir()
	useWorkspace(t, dir)
	parent := filepath.Join(dir, "sub")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(parent, filepath.Base(outside))
	if err := os.WriteFile(path, []byte("inside"), 0600); err != nil {
		t.Fatal(err)
	}
	existing := testTarget(t, path)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	fresh := testTarget(t, filepath.Join(parent, "new"))
	create := testTarget(t, filepath.Join(parent, "nested", "new"))
	// Swap the parent after path resolution. Exercise the actual I/O boundary
	// directly so a second path check cannot mask an unconfined open.
	if err := os.Remove(parent); err != nil {
		t.Fatal(err)
	}
	batchDirectoryLink(t, filepath.Dir(outside), parent)
	if _, _, err := existing.snapshot(-1); err == nil {
		t.Fatal("read redirected file")
	}
	if f, err := fresh.open(os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600); err == nil {
		f.Close()
		t.Fatal("created redirected file")
	}
	if err := create.mkdirParents(); err == nil {
		t.Fatal("created redirected directory")
	}
	if f, _, err := existing.temp(); err == nil {
		f.Close()
		t.Fatal("created redirected temporary file")
	}
	if f, err := existing.open(os.O_RDWR, 0); err == nil {
		f.Close()
		t.Fatal("opened redirected file")
	}
	if r := WriteFile(map[string]any{"path": filepath.Join(parent, "new"), "content": "bad"}); r.Success {
		t.Fatal(r)
	}
	checkBatchFile(t, outside, "old")
}
