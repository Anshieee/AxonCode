package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/sourcegraph/jsonrpc2"
)

// One executable doubles as docker and gopls (started without arguments).
func main() {
	f, err := os.OpenFile(os.Getenv("SANDBOX_TEST_LOG"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		panic(err)
	}
	if len(os.Args) == 1 {
		fmt.Fprintln(f, "gopls")
		defer f.Close()
		serveLSP(f)
		return
	}
	fmt.Fprintln(f, strings.Join(os.Args[1:], " "))
	f.Close()
	switch os.Args[1] {
	case "info":
		if os.Getenv("SANDBOX_TEST_DOWN") != "" {
			os.Exit(1)
		}
	case "inspect":
		name := os.Args[len(os.Args)-1]
		workspace := strings.Split(name, "-")[2]
		if data, err := os.ReadFile(name); err == nil {
			fmt.Print(string(data))
			return
		}
		switch os.Getenv("SANDBOX_TEST_CONTAINER") {
		case "running":
			fmt.Println("existing-id true custom:7 1", workspace)
		case "stopped":
			fmt.Println("existing-id false custom:7 1", workspace)
		case "mismatch":
			fmt.Println("existing-id true wrong:1 1", workspace)
		case "foreign":
			fmt.Println("existing-id true custom:7 1 wrong-workspace")
		default:
			os.Exit(1)
		}
	case "run":
		name := os.Args[4]
		image := os.Args[len(os.Args)-3]
		id := "test-container-id-" + image
		workspace := strings.TrimPrefix(os.Args[8], "axoncode-workspace=")
		if err := os.WriteFile(name, []byte(id+" true "+image+" 1 "+workspace), 0600); err != nil {
			panic(err)
		}
		fmt.Println(id)
	case "exec":
		fmt.Println("sandbox-command-output")
	case "rm", "start", "stop":
	default:
		os.Exit(1)
	}
}

func serveLSP(log *os.File) {
	codec := jsonrpc2.VSCodeObjectCodec{}
	in := bufio.NewReader(os.Stdin)
	for {
		var req struct {
			ID     json.RawMessage
			Method string
		}
		if codec.ReadObject(in, &req) != nil {
			return
		}
		var result any
		switch req.Method {
		case "initialize":
			result = json.RawMessage(`{"capabilities":{"diagnosticProvider":{}}}`)
		case "textDocument/diagnostic":
			result = json.RawMessage(`{"kind":"full","items":[]}`)
		case "shutdown":
			fmt.Fprintln(log, "shutdown")
		case "exit":
			return
		default:
			continue
		}
		if codec.WriteObject(os.Stdout, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}) != nil {
			return
		}
	}
}
