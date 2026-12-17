package lsp

import (
	"context"
	"fmt"
	"go/version"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func javaTool(name string) (string, error) {
	if home := os.Getenv("JAVA_HOME"); home != "" {
		if !filepath.IsAbs(home) {
			return "", fmt.Errorf("JAVA_HOME must be absolute")
		}
		name = filepath.Join(home, "bin", name)
	}
	return exec.LookPath(name)
}

// Run outside the project, with workspace selection and automatic toolchain
// downloads disabled even for the preflight version check.
func goCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(),
		"GOFLAGS=", "GOWORK=off", "GO111MODULE=on", "GOTOOLCHAIN=local",
		"GOSUMDB=sum.golang.org", "GOPRIVATE=", "GONOSUMDB=", "GOVCS=*:off",
		"CGO_ENABLED=0", "GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH)
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func (r release) checkRuntime(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	switch {
	case r.npmPackage != "":
		if !majorAtLeast(ctx, "node", 20) || !majorAtLeast(ctx, "npm", 9) {
			return fmt.Errorf("%s 需要 %s", r.server, r.requirement)
		}
		return nil
	case r.server == "rust-analyzer":
		for _, tool := range []string{"cargo", "rustc"} {
			if _, err := exec.LookPath(tool); err != nil {
				return fmt.Errorf("需要 Rust 工具链: %w", err)
			}
		}
		return nil
	case r.server == "clangd":
		return nil
	case r.server == "csharp-ls":
		if !majorAtLeast(ctx, "dotnet", 8) {
			return fmt.Errorf("需要 %s", r.requirement)
		}
		cmd := exec.CommandContext(ctx, "dotnet", "--list-runtimes")
		cmd.Dir = os.TempDir()
		out, err := cmd.Output()
		if err != nil || !strings.Contains(string(out), "Microsoft.NETCore.App 8.") {
			return fmt.Errorf("需要 %s", r.requirement)
		}
		return nil
	case r.server == "gopls":
		out, err := goCommand(ctx, os.TempDir(), "env", "GOVERSION").Output()
		minimum := "go" + strings.TrimPrefix(r.requirement, "Go >= ")
		if err == nil && version.Compare(strings.TrimSpace(string(out)), minimum) >= 0 {
			return nil
		}
		return fmt.Errorf("%s 需要 %s，请检查 PATH", r.server, r.requirement)
	case r.server == "jdtls":
		javac, err := javaTool("javac")
		if err == nil {
			cmd := exec.CommandContext(ctx, javac, "-version")
			cmd.Dir = os.TempDir()
			out, err := cmd.Output()
			major, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(string(out)), "javac "), ".")
			n, _ := strconv.Atoi(major)
			if _, e := javaTool("java"); err == nil && e == nil && n >= 21 {
				return nil
			}
		}
	}
	return fmt.Errorf("%s 需要 %s，请检查 PATH 或 JAVA_HOME", r.server, r.requirement)
}

// A process may start from a generation superseded after Resolve.
func launchRelease(server, exe string) release {
	r := registry[server]
	dir, err := r.directory()
	if err != nil {
		return r
	}
	rel, err := filepath.Rel(dir, exe)
	if err != nil || !filepath.IsLocal(rel) {
		return r
	}
	id, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
	if version, ok := generationVersion(id); ok {
		if candidate, err := r.forVersion(version); err == nil {
			return candidate
		}
	}
	return r
}

// Managed Eclipse distributions are launched directly, without shell scripts
// or Python. Keep writable configuration and indexes private to this process.
func launchArgs(r release, exe, data string, args []string) (string, []string, error) {
	server := r.server
	if r.npmPackage != "" && filepath.Base(exe) == "package.json" {
		return r.nodeArgs(exe, args)
	}
	if server != "jdtls" {
		return exe, args, nil
	}
	if filepath.Ext(exe) != ".jar" {
		return exe, []string{"-data", data}, nil
	}
	java, err := javaTool("java")
	shared := filepath.Join(filepath.Dir(filepath.Dir(exe)), configName())
	return java, []string{
		"-Declipse.application=org.eclipse.jdt.ls.core.id1", "-Dosgi.bundles.defaultStartLevel=4",
		"-Declipse.product=org.eclipse.jdt.ls.core.product", "-Dosgi.checkConfiguration=true",
		"-Dosgi.sharedConfiguration.area=" + shared, "-Dosgi.sharedConfiguration.area.readOnly=true", "-Dosgi.configuration.cascaded=true",
		"--add-modules=ALL-SYSTEM", "--add-opens", "java.base/java.util=ALL-UNNAMED", "--add-opens", "java.base/java.lang=ALL-UNNAMED",
		"-jar", exe, "-configuration", filepath.Join(data, "config"), "-data", data}, err
}
