package lsp

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sourcegraph/jsonrpc2"
)

func cleanDiscovery(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("JDTLS_HOME", "")
	for _, lang := range languages {
		t.Setenv(executableKey(lang.server), "")
	}
}

func TestDoctorWithoutServers(t *testing.T) {
	cleanDiscovery(t)
	var out strings.Builder
	Doctor(&out)
	if strings.Count(out.String(), "not found on PATH") != strings.Count(out.String(), "\n")-1 {
		t.Fatal(out.String())
	}
	for _, lang := range languages {
		if !strings.Contains(out.String(), lang.server+" ") || !strings.Contains(out.String(), executableKey(lang.server)) {
			t.Fatal(out.String())
		}
	}
	t.Setenv("AXONCODE_LSP_CSHARP_LS", "./project/tool")
	if _, err := Resolve("csharp-ls"); err == nil {
		t.Fatal("accepted relative override")
	}
}

// This test doubles as a tiny stdio server so the launch/handshake/cleanup
// path is covered on CI without an IDE, JDK or language server installation.
func TestPortableServer(t *testing.T) {
	if os.Getenv("AXONCODE_TEST_STDIO") == "1" {
		codec := jsonrpc2.VSCodeObjectCodec{}
		in := bufio.NewReader(os.Stdin)
		var sequence int
		var opened string
		mode := os.Getenv("AXONCODE_TEST_MATRIX_MODE")
		for {
			var req struct {
				ID     json.RawMessage
				Method string
				Params struct {
					TextDocument     struct{ URI string }
					RootURI          string
					WorkspaceFolders []struct{ URI string }
				}
			}
			if err := codec.ReadObject(in, &req); err != nil {
				os.Exit(1)
			}
			if req.Method == os.Getenv("AXONCODE_TEST_BLOCK_METHOD") && req.Method != "" {
				if os.WriteFile("blocked", nil, 0600) != nil {
					os.Exit(3)
				}
				for {
					if _, err := os.Stat("release"); err == nil {
						break
					}
					time.Sleep(5 * time.Millisecond)
				}
			}
			var result any
			switch req.Method {
			case "initialize":
				if want := os.Getenv("AXONCODE_TEST_ROOT_URI"); want != "" && (req.Params.RootURI != want || len(req.Params.WorkspaceFolders) != 1 || req.Params.WorkspaceFolders[0].URI != want) {
					os.Exit(2)
				}
				result = object{"capabilities": object{"diagnosticProvider": object{}}}
				if mode == "push" {
					result = object{"capabilities": object{}}
				}
			case "textDocument/didOpen":
				opened = req.Params.TextDocument.URI
				if mode == "push" {
					for i, items := range [][]object{{}, {{"severity": 1, "message": "late"}}} {
						if i > 0 {
							time.Sleep(500 * time.Millisecond)
						}
						params := object{"uri": opened, "diagnostics": items}
						if codec.WriteObject(os.Stdout, object{"jsonrpc": "2.0", "method": "textDocument/publishDiagnostics", "params": params}) != nil {
							os.Exit(5)
						}
					}
				}
				continue
			case "textDocument/didChange":
				if mode != "" {
					os.Exit(6)
				}
				continue
			case "textDocument/definition":
				// Return the order observed on the wire, independent of caller scheduling.
				result = object{"uri": req.Params.TextDocument.URI, "range": object{"start": position{Line: sequence}}}
				sequence++
			case "textDocument/diagnostic":
				if want := os.Getenv("AXONCODE_TEST_OPEN_URI"); want != "" {
					if _, err := os.Stat("Example.java"); err != nil || opened != want || req.Params.TextDocument.URI != want {
						os.Exit(4)
					}
				}
				result = object{"kind": "full", "items": []object{{"message": "fixture diagnostic", "severity": 1}}}
				if mode == "pull" && sequence == 0 {
					result = object{"kind": "full", "items": nil}
					sequence++
				}
			case "shutdown":
			case "exit":
				os.Exit(0)
			default:
				continue
			}
			if err := codec.WriteObject(os.Stdout, object{"jsonrpc": "2.0", "id": req.ID, "result": result}); err != nil {
				os.Exit(1)
			}
		}
	}
	cleanDiscovery(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AXONCODE_LSP_JDTLS", exe)
	t.Setenv("JDTLS_HOME", t.TempDir())
	var out strings.Builder
	Doctor(&out)
	if !strings.Contains(out.String(), "found "+exe) {
		t.Fatal(out.String())
	}
	root := filepath.Join(t.TempDir(), "sample project #1")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fileURI(root), "sample%20project%20%231") {
		t.Fatal(fileURI(root))
	}
	if err := os.WriteFile(filepath.Join(root, "Example.java"), []byte("class Example {}"), 0644); err != nil {
		t.Fatal(err)
	}
	var data string
	m := New(root, func(dir, path string, args ...string) *exec.Cmd {
		if path != exe || dir != root || len(args) != 2 || args[0] != "-data" {
			t.Fatalf("unexpected launch %s %s %v", dir, path, args)
		}
		data = args[1]
		cmd := exec.Command(path, "-test.run=^TestPortableServer$")
		cmd.Dir = dir
		cmd.Env = append(cmd.Environ(), "AXONCODE_TEST_STDIO=1",
			"AXONCODE_TEST_ROOT_URI="+fileURI(root),
			"AXONCODE_TEST_OPEN_URI="+fileURI(filepath.Join(root, "Example.java")))
		return cmd
	})
	defer m.Close()
	hits, err := m.Query(t.Context(), Query{Op: "diagnostics", Path: "Example.java"})
	if err != nil || len(hits) != 1 || hits[0].Message != "fixture diagnostic" {
		t.Fatal(hits, err)
	}
	m.Close()
	if _, err := os.Stat(data); data == "" || !os.IsNotExist(err) {
		t.Fatalf("temporary data directory not removed: %s", data)
	}
}
