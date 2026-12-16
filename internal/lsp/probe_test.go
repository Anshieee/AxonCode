package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/sourcegraph/jsonrpc2"
)

func TestProbeServer(t *testing.T) {
	mode := os.Getenv("AXONCODE_TEST_PROBE")
	if mode == "" {
		return
	}
	fmt.Fprintln(os.Stderr, "secret-token")
	codec := jsonrpc2.VSCodeObjectCodec{}
	in := bufio.NewReader(os.Stdin)
	root, _ := os.Getwd()
	for _, method := range []string{"initialize", "initialized", "shutdown", "exit"} {
		var req struct {
			ID     json.RawMessage
			Method string
			Params struct {
				RootURI          string
				WorkspaceFolders []struct{ URI string }
			}
		}
		if codec.ReadObject(in, &req) != nil || req.Method != method {
			os.Exit(40)
		}
		var result any
		switch method {
		case "initialize":
			folders := req.Params.WorkspaceFolders
			if req.Params.RootURI != fileURI(root) || len(folders) != 1 || folders[0].URI != fileURI(root) {
				os.Exit(41)
			}
			switch mode {
			case "missing":
				fmt.Fprintln(os.Stderr, "error: Unknown binary 'rust-analyzer' in official toolchain")
				os.Exit(1)
			case "crash":
				os.Exit(33)
			case "hang":
				time.Sleep(time.Minute)
			case "invalid":
				fmt.Fprint(os.Stdout, "Content-Length: 12\r\n\r\nsecret-token")
				os.Exit(1)
			case "banner":
				fmt.Fprintln(os.Stdout, "secret-token")
				os.Exit(0)
			case "empty":
				result = object{}
			default:
				result = object{"capabilities": object{}}
			}
		case "initialized":
			continue
		case "shutdown":
			if mode == "bad-shutdown" {
				result = true
			}
		case "exit":
			if mode == "late-crash" {
				os.Exit(17)
			}
			if mode == "late-hang" {
				time.Sleep(time.Minute)
			}
			os.Exit(0)
		}
		if codec.WriteObject(os.Stdout, object{"jsonrpc": "2.0", "id": req.ID, "result": result}) != nil {
			os.Exit(42)
		}
	}
}

func TestProbe(t *testing.T) {
	cleanDiscovery(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if code := Probe(&out, "rust-analyzer", nil, nil); code != 1 || !strings.Contains(out.String(), "not-found") {
		t.Fatal(code, out.String())
	}
	if code := Probe(&out, "unknown", nil, nil); code != 2 {
		t.Fatal(code)
	}
	t.Setenv("AXONCODE_LSP_RUST_ANALYZER", exe)
	for _, tc := range []struct {
		mode, status string
		code         int
	}{
		{"missing", "missing-runtime", 1}, {"crash", "startup-failed", 1}, {"hang", "timeout", 1},
		{"invalid", "protocol-error", 1}, {"banner", "protocol-error", 1},
		{"empty", "protocol-error", 1}, {"bad-shutdown", "protocol-error", 1},
		{"late-crash", "startup-failed", 1}, {"late-hang", "timeout", 1}, {"ok", "available", 0},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			var child *exec.Cmd
			launch := func(root, path string, args ...string) *exec.Cmd {
				if path != exe || len(args) != 0 || child != nil {
					t.Fatal(path, args)
				}
				if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
					t.Fatal(root, err)
				}
				child = exec.Command(path, "-test.run=^TestProbeServer$")
				child.Env = append(os.Environ(), "AXONCODE_TEST_PROBE="+tc.mode, "GORACE=atexit_sleep_ms=0")
				return child
			}
			limit := 5 * time.Second
			if tc.status == "timeout" {
				limit = time.Second
			}
			ctx, cancel := context.WithTimeout(t.Context(), limit)
			defer cancel()
			var output strings.Builder
			code := probe(ctx, &output, "rust-analyzer", launch, func(cmd *exec.Cmd) error { return cmd.Process.Kill() })
			msg := output.String()
			if code != tc.code || !strings.HasPrefix(msg, "rust-analyzer: "+tc.status) || strings.Contains(msg, "secret-token") {
				t.Fatal(code, msg)
			}
			if child.ProcessState == nil {
				t.Fatal("child not reaped")
			}
			if _, err := os.Stat(child.Dir); !os.IsNotExist(err) {
				t.Fatal("temporary directory remains", err)
			}
		})
	}
}
