package tools

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"axoncode/internal/lsp"
	"github.com/sourcegraph/jsonrpc2"
)

// Run the test binary as a real stdio server so pipe shutdown and process
// reuse are exercised as well as the caller's deadline.
func TestLSPHelper(t *testing.T) {
	mode := os.Getenv("AXON_TEST_LSP")
	if mode == "" {
		return
	}
	in := bufio.NewReader(os.Stdin)
	codec := jsonrpc2.VSCodeObjectCodec{}
	type obj = map[string]any
	var text string
	var pendingID any
	for {
		var r struct {
			ID     any
			Method string
			Params struct {
				ID           any
				TextDocument struct {
					Text, URI string
					Version   int
				}
				ContentChanges []struct{ Text string }
			}
		}
		if codec.ReadObject(in, &r) != nil {
			os.Exit(0)
		}
		// The next request must not overtake cancellation of the slow call.
		if pendingID != nil {
			if r.Method != "$/cancelRequest" || r.Params.ID != pendingID {
				os.Exit(1)
			}
			pendingID = nil
			continue
		}
		var result any
		switch r.Method {
		case "initialize":
			if mode == "cold" {
				time.Sleep(8 * time.Second)
			}
			if mode == "hang" {
				_, _ = io.Copy(io.Discard, in)
				os.Exit(0)
			}
			result = obj{"capabilities": obj{"diagnosticProvider": obj{}}}
			if mode == "push" {
				result = obj{"capabilities": obj{}}
			}
		case "textDocument/didOpen":
			text = r.Params.TextDocument.Text
			fallthrough
		case "textDocument/didChange":
			if len(r.Params.ContentChanges) != 0 {
				text = r.Params.ContentChanges[0].Text
			}
			if mode == "push" {
				doc := r.Params.TextDocument
				publish := func(version any, items []obj) {
					params := obj{"uri": doc.URI, "diagnostics": items}
					if version != nil {
						params["version"] = version
					}
					_ = codec.WriteObject(os.Stdout, obj{"jsonrpc": "2.0", "method": "textDocument/publishDiagnostics", "params": params})
				}
				old := []obj{{"message": "stale", "severity": 1}}
				if text == "fixed" {
					publish(doc.Version, []obj{})
					publish(doc.Version-1, old)
					publish(nil, old)
				} else {
					publish(nil, old) // first snapshot from a legacy server
				}
			}
			continue
		case "textDocument/diagnostic":
			switch text {
			case "crash":
				os.Exit(1)
			case "slow":
				pendingID = r.ID
				continue
			case "rewrite":
				if err := os.WriteFile("use.go", []byte("fixed"), 0644); err != nil {
					os.Exit(1)
				}
			}
			items := []obj{}
			if text != "fixed" {
				items = append(items, obj{"message": text, "severity": 1})
			}
			result = obj{"kind": "full", "items": items}
		case "exit":
			os.Exit(0)
		case "shutdown":
		default:
			continue
		}
		if codec.WriteObject(os.Stdout, obj{"jsonrpc": "2.0", "id": r.ID, "result": result}) != nil {
			os.Exit(1)
		}
	}
}

func TestLSPDelayedPublications(t *testing.T) {
	write, _ := mockLSP(t, "push")
	write("broken")
	if msg := EditDiagnostics(t.Context(), "use.go"); !strings.Contains(msg, "stale") {
		t.Fatal(msg)
	}
	write("fixed")
	res := CodeGraph(map[string]any{"op": "diagnostics", "path": "use.go"})
	if !res.Success || !strings.Contains(res.Output, "返回 0 条") {
		t.Fatal(res)
	}
}

type mockStarts struct {
	atomic.Int32
	last atomic.Pointer[exec.Cmd]
}

func mockLSP(t *testing.T, mode string) (func(string), *mockStarts) {
	root := graphFixture(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AXONCODE_LSP_GOPLS", exe)
	t.Setenv("AXONCODE_LSP", "on")
	var starts mockStarts
	semantic.manager = lsp.New(root, func(root, exe string, args ...string) *exec.Cmd {
		starts.Add(1)
		cmd := exec.Command(exe, "-test.run=^TestLSPHelper$")
		starts.last.Store(cmd)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "AXON_TEST_LSP="+mode)
		return cmd
	})
	return func(src string) {
		if err := os.WriteFile(filepath.Join(root, "use.go"), []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
	}, &starts
}

func TestLSPColdEdits(t *testing.T) {
	if testing.Short() {
		t.Skip("8 second startup")
	}
	write, starts := mockLSP(t, "cold")
	for _, src := range []string{"first", "second", "third"} {
		write(src)
		msg := EditDiagnostics(t.Context(), "use.go")
		if src == "third" && strings.Contains(msg, "[error] third") {
			continue
		}
		if !strings.Contains(msg, "诊断准备中") {
			t.Fatalf("%s: %q", src, msg)
		}
	}
	// A slow process launch can consume the third edit's remaining budget.
	// Check the latest snapshot independently with the explicit query budget.
	q := map[string]any{"op": "diagnostics", "path": "use.go"}
	if res := CodeGraph(q); !res.Success || !strings.Contains(res.Output, "[error] third") {
		t.Fatal(res)
	}
	write("fixed")
	res := CodeGraph(q)
	if !res.Success || !strings.Contains(res.Output, "返回 0 条") || starts.Load() != 1 {
		t.Fatal(res, starts.Load())
	}
}

func TestLSPRequestTimeoutAndCrash(t *testing.T) {
	write, starts := mockLSP(t, "warm")
	edit := func(src string) string { write(src); return EditDiagnostics(t.Context(), "use.go") }
	if msg := edit("before"); !strings.Contains(msg, "before") {
		t.Fatal(msg)
	}
	write("slow")
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if msg := EditDiagnostics(ctx, "use.go"); !strings.Contains(msg, "诊断准备中") {
		t.Fatal(msg)
	}
	if msg := edit("after"); !strings.Contains(msg, "after") || starts.Load() != 1 {
		t.Fatal(msg, starts.Load())
	}
	if msg := edit("rewrite"); !strings.Contains(msg, "诊断准备中") || strings.Contains(msg, "rewrite") {
		t.Fatal(msg)
	}
	edit("crash")
	// The request can return before the worker observes the pipe closing.
	// Wait for retirement before checking the public report and retry behavior.
	deadline := time.Now().Add(2 * time.Second)
	for {
		status := semantic.manager.Status()
		if len(status) == 1 && status[0].Phase == "backoff" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected backoff after crash, got %+v (starts=%d)", status, starts.Load())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if report := lspProjects(t.Context(), "", 10); !strings.Contains(report.Output, "backoff queued=0 retry=") || starts.Load() != 1 {
		t.Fatal(report)
	}
	if msg := edit("retry"); msg != "" || starts.Load() != 1 {
		t.Fatal(msg, starts.Load())
	}
}

func TestLSPSandboxStopsStartup(t *testing.T) {
	write, starts := mockLSP(t, "hang")
	write("first")
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	EditDiagnostics(ctx, "use.go")
	prev := CurrentSandboxMode()
	defer SetSandboxMode(prev)
	before := time.Now()
	SetSandboxMode(SandboxDocker)
	if time.Since(before) > 3*time.Second || starts.Load() != 1 || semantic.manager != nil {
		t.Fatal("startup survived sandbox switch")
	}
}

func TestLSPRepeatedSandboxSwitch(t *testing.T) {
	prev := CurrentSandboxMode()
	defer SetSandboxMode(prev)
	for range 3 {
		SetSandboxMode(SandboxOff)
		write, starts := mockLSP(t, "warm")
		write("live")
		if msg := EditDiagnostics(t.Context(), "use.go"); !strings.Contains(msg, "live") {
			t.Fatal(msg)
		}
		manager := semantic.manager
		if report := CodeGraph(map[string]any{"op": "projects"}); !strings.Contains(report.Output, "idle queued=0") || starts.Load() != 1 {
			t.Fatal(report)
		}
		SetSandboxMode(SandboxDocker)
		if len(manager.Status()) != 0 || semantic.manager != nil {
			t.Fatal("server survived sandbox switch")
		}
		if cmd := starts.last.Load(); cmd == nil || cmd.ProcessState == nil {
			t.Fatal("sandbox switch returned before reaping the server")
		}
		CloseLSP()
	}
}
