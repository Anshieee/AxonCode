package lsp

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

type release struct {
	server, version, source, digest, requirement string
	launcher                                     string
	npmPackage                                   string
}

const npmRegistry = "https://registry.npmjs.org/"
const typescriptVersion = "5.8.3"

func npmRelease(server, pkg, version string) release {
	return release{server: server, version: version, source: npmRegistry + pkg, requirement: "Node.js >= 20 + npm >= 9", npmPackage: pkg, launcher: "node_modules/" + pkg + "/package.json"}
}

var registry = map[string]release{
	"pyright-langserver":          npmRelease("pyright-langserver", "pyright", "1.1.405"),
	"typescript-language-server":  npmRelease("typescript-language-server", "typescript-language-server", "4.3.4"),
	"vscode-html-language-server": npmRelease("vscode-html-language-server", "vscode-langservers-extracted", "4.10.0"),
	"vscode-css-language-server":  npmRelease("vscode-css-language-server", "vscode-langservers-extracted", "4.10.0"),
	"intelephense":                npmRelease("intelephense", "intelephense", "1.14.4"),
	"rust-analyzer":               {server: "rust-analyzer", version: "2025-12-15", source: "https://github.com/rust-lang/rust-analyzer", requirement: "Rust + Cargo", launcher: "rust-analyzer"},
	"clangd":                      {server: "clangd", version: "21.1.8", source: "https://github.com/clangd/clangd", requirement: "原生二进制", launcher: "bin/clangd"},
	"csharp-ls":                   {server: "csharp-ls", version: "0.16.0", source: "https://api.nuget.org/v3-flatcontainer/csharp-ls", requirement: ".NET SDK 8+ and .NET 8 runtime", launcher: "tool/csharp-ls"},
	"gopls": {
		server: "gopls", version: "v0.21.1", requirement: "Go >= 1.25",
		source:   "golang.org/x/tools/gopls",
		digest:   "h1:1/o9z5Brdero4jFm9Jr46Uwj8GU9lQdoSXHMlwRHb/w=",
		launcher: "gopls",
	},
	"jdtls": {
		server: "jdtls", version: "1.54.0", requirement: "JDK >= 21",
		source:   "https://download.eclipse.org/jdtls/milestones/1.54.0/jdt-language-server-1.54.0-202511261751.tar.gz",
		digest:   "sha256:1a291a269bd88b3c4048219122961a52ec80872afbc7a3f34270b2ce77f7a14c",
		launcher: "plugins/org.eclipse.equinox.launcher_1.7.100.v20251111-0406.jar",
	},
}

const platform = runtime.GOOS + "-" + runtime.GOARCH

func (r release) supported() bool {
	if r.server == "clangd" && runtime.GOARCH == "arm64" && runtime.GOOS != "darwin" {
		return false
	}
	switch platform {
	case "windows-amd64", "linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64":
		return true
	case "windows-arm64":
		return r.server != "jdtls"
	}
	return false
}

func (r release) entry() string {
	if runtime.GOOS == "windows" && r.npmPackage == "" && r.server != "jdtls" {
		return r.launcher + ".exe"
	}
	return r.launcher
}

func configName() string {
	name := map[string]string{"windows": "config_win", "linux": "config_linux", "darwin": "config_mac"}[runtime.GOOS]
	if runtime.GOARCH == "arm64" && name != "" && runtime.GOOS != "windows" {
		name += "_arm"
	}
	return name
}

func (r release) directory() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return "", fmt.Errorf("无法确定用户主目录")
	}
	return filepath.Join(home, ".axoncode", "lsp", r.server, platform), nil
}

func explicit(server string) bool {
	return os.Getenv(executableKey(server)) != "" || server == "jdtls" && os.Getenv("JDTLS_HOME") != ""
}

func manual(server string) string {
	if server == "jdtls" {
		return "请检查 JDTLS_HOME 下的 bin/jdtls，或设置 AXONCODE_LSP_JDTLS 为可执行文件绝对路径"
	}
	return fmt.Sprintf("请手动安装 %s 到 PATH 或设置 %s 为可执行文件绝对路径", server, executableKey(server))
}
