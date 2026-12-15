package main

import (
	"fmt"
	"os"
	"strings"
)

// One executable doubles as docker and gopls (started without arguments).
func main() {
	f, err := os.OpenFile(os.Getenv("SANDBOX_TEST_LOG"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		panic(err)
	}
	if len(os.Args) == 1 {
		fmt.Fprintln(f, "gopls")
		f.Close()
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
		switch os.Getenv("SANDBOX_TEST_CONTAINER") {
		case "running":
			fmt.Println("existing-id true custom:7")
		case "stopped":
			fmt.Println("existing-id false custom:7")
		case "mismatch":
			fmt.Println("existing-id true wrong:1")
		default:
			os.Exit(1)
		}
	case "run":
		fmt.Println("test-container-id")
	case "rm", "start", "stop":
	default:
		os.Exit(1)
	}
}
