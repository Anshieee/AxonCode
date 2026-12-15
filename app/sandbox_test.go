package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"axoncode/agent"
	"axoncode/tools"
)

func TestSandboxEntrypoints(t *testing.T) {
	bin := t.TempDir()
	exe := filepath.Join(bin, "docker")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", exe, "./testdata/sandbox").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("AXONCODE_LSP", "on")
	t.Setenv("AXONCODE_LSP_GOPLS", exe)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	oldLoaded, oldState := metaLoaded, metaState
	metaLoaded = false
	t.Cleanup(func() {
		metaLoaded, metaState = oldLoaded, oldState
		tools.SetSandboxMode(tools.SandboxNative)
		tools.SetSandboxDockerImage("")
	})
	url, _ := goalServer(t, "ok")
	models := agent.ModelConfig{Flash: agent.ModelEntry{BaseURL: url, Model: "mock"}}
	diagnostics := func() tools.ToolResult {
		return tools.CodeGraph(map[string]any{"op": "diagnostics", "path": "sample.go"})
	}
	for _, entry := range []string{"exec", "open"} {
		cases := []string{"missing", "docker", "off", "native", "running", "stopped", "mismatch", "down"}
		if entry == "exec" {
			cases = append(cases, "cancel", "error")
		}
		for _, mode := range cases {
			t.Run(entry+"/"+mode, func(t *testing.T) {
				dir := t.TempDir()
				t.Chdir(dir)
				dir, err := os.Getwd()
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile("sample.go", []byte("package sample\n"), 0600); err != nil {
					t.Fatal(err)
				}
				log := filepath.Join(dir, "calls")
				t.Setenv("SANDBOX_TEST_LOG", log)
				want := tools.SandboxMode(mode)
				image := "ubuntu:24.04"
				switch mode {
				case "missing":
					if err := os.Remove(metaPath()); err != nil && !os.IsNotExist(err) {
						t.Fatal(err)
					}
					want = tools.SandboxNative
				case "docker", "running", "stopped", "mismatch", "down", "cancel":
					want = tools.SandboxDocker
					image = "custom:7"
				case "error":
					want = tools.SandboxOff
				}
				if mode == "down" {
					t.Setenv("SANDBOX_TEST_DOWN", "1")
				}
				t.Setenv("SANDBOX_TEST_CONTAINER", mode)
				if mode != "missing" {
					UpdateSettings(func(p *Preferences) {
						p.Sandbox = string(want)
						p.SandboxDockerImage = ""
						if want == tools.SandboxDocker {
							p.SandboxDockerImage = image
						}
					})
				}
				metaLoaded = false // read the persisted settings like a new process
				tools.SetSandboxMode(tools.SandboxOff)
				if want == tools.SandboxOff || want == tools.SandboxDocker {
					tools.SetSandboxMode(tools.SandboxNative)
				}
				tools.SetSandboxDockerImage("stale")
				checked := false
				check := func() {
					if checked {
						return
					}
					checked = true
					if tools.CurrentSandboxMode() != want || tools.SandboxDockerImage() != image {
						t.Errorf("got %s %s", tools.CurrentSandboxMode(), tools.SandboxDockerImage())
					}
					if want == tools.SandboxDocker {
						if r := diagnostics(); r.Success || !strings.Contains(r.Output, "Docker") {
							t.Errorf("diagnostics: %+v", r)
						}
						if _, err := tools.EnsureDockerContainer(); (err != nil) != (mode == "mismatch") {
							t.Errorf("unexpected container result: %v", err)
						}
					} else if want == tools.SandboxOff {
						diagnostics()
					}
				}
				if entry == "open" {
					var w *Workspace
					w, err = Open(models)
					if err == nil {
						check()
						w.Close()
					}
				} else {
					ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
					defer cancel()
					cfg := models
					prompt := "hello"
					if mode == "cancel" {
						srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
							w.Header().Set("Content-Type", "text/event-stream")
							fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"pending\"}}]}\n\n")
							w.(http.Flusher).Flush()
							<-ctx.Done()
						}))
						t.Cleanup(srv.Close)
						cfg.Flash.BaseURL = srv.URL
					}
					if mode == "error" {
						prompt = ""
					}
					err = Execute(ctx, cfg, prompt, func(string) {
						check()
						if mode == "cancel" {
							cancel()
						}
					})
				}
				switch mode {
				case "down":
					if err == nil || !strings.Contains(err.Error(), "Docker") || checked || tools.CurrentSandboxMode() != tools.SandboxDocker {
						t.Fatalf("docker unavailable: %v", err)
					}
				case "cancel":
					if !errors.Is(err, context.Canceled) {
						t.Fatal(err)
					}
				case "error":
					if err == nil {
						t.Fatal("expected empty input error")
					}
				default:
					if err != nil || !checked {
						t.Fatalf("checked=%v err=%v", checked, err)
					}
				}
				// Removing the Docker guard must not revive a closed workspace.
				tools.SetSandboxMode(tools.SandboxOff)
				diagnostics()
				data, err := os.ReadFile(log)
				if err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
				calls := string(data)
				wantStarts := 0
				if mode == "off" {
					wantStarts = 1
				}
				if strings.Count(calls, "gopls\n") != wantStarts {
					t.Fatalf("unexpected host starts: %q", calls)
				}
				if mode == "docker" || mode == "cancel" {
					if !strings.Contains(calls, "-v "+dir+":/workspace -w /workspace custom:7 ") || !strings.Contains(calls, "rm -f test-container-id") {
						t.Fatal(calls)
					}
				} else if strings.Contains(calls, "rm -f") {
					t.Fatalf("removed unrelated container: %s", calls)
				}
				if strings.Contains(calls, "stop existing-id") != (mode == "stopped") {
					t.Fatalf("unexpected container stop: %s", calls)
				}
			})
		}
	}
}
