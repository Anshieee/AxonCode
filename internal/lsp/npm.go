package lsp

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"

	"strconv"
	"strings"
	"time"
)

func packageCommand(ctx context.Context, dir, tool string, args ...string) *exec.Cmd {
	var cmd *exec.Cmd
	if tool == "npm" {
		cmd = npmCommand(ctx, args...)
	} else {
		cmd = exec.CommandContext(ctx, tool, args...)
	}
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "NPM_CONFIG_UPDATE_NOTIFIER=false", "DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE=true")
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func majorAtLeast(ctx context.Context, tool string, min int) bool {
	out, err := packageCommand(ctx, os.TempDir(), tool, "--version").Output()
	major, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(string(out)), "v"), ".")
	n, e := strconv.Atoi(major)
	return err == nil && e == nil && n >= min
}

// Resolve into a fresh lock, validate every dependency before extraction,
// then let npm ci enforce the registry's SRI hashes with scripts disabled.
func (r release) installNPM(ctx context.Context, dir string) (string, error) {
	deps := map[string]string{r.npmPackage: r.version}
	if r.server == "typescript-language-server" {
		deps["typescript"] = typescriptVersion
	}
	spec, err := json.Marshal(map[string]any{"private": true, "dependencies": deps})
	if err != nil {
		return "", err
	}
	if err = os.WriteFile(filepath.Join(dir, "package.json"), spec, 0600); err != nil {
		return "", err
	}
	run := func(args ...string) error {
		args = append(args, "--prefix", dir, "--registry="+npmRegistry,
			"--ignore-scripts", "--no-bin-links", "--no-audit", "--no-fund",
			"--no-global", "--workspaces=false", "--lockfile-version=3",
			"--cache="+filepath.Join(dir, ".npm-cache"))
		if err := packageCommand(ctx, dir, "npm", args...).Run(); err != nil {
			return fmt.Errorf("npm %s: %w", args[0], err)
		}
		return nil
	}
	if err = run("install", "--package-lock-only"); err != nil {
		return "", err
	}
	data, err := os.ReadFile(filepath.Join(dir, "package-lock.json"))
	if err != nil {
		return "", err
	}
	var lock struct {
		Packages map[string]struct{ Version, Resolved, Integrity string }
	}
	if err = json.Unmarshal(data, &lock); err != nil {
		return "", err
	}
	for name, version := range deps {
		if lock.Packages["node_modules/"+name].Version != version {
			return "", fmt.Errorf("unexpected npm version for %s", name)
		}
	}
	for name, pkg := range lock.Packages {
		if name == "" {
			continue
		}
		u, err := url.Parse(pkg.Resolved)
		hash, ok := strings.CutPrefix(pkg.Integrity, "sha512-")
		raw, e := base64.StdEncoding.DecodeString(hash)
		if !filepath.IsLocal(name) || !strings.HasPrefix(name, "node_modules/") || err != nil || u.Scheme != "https" || u.Host != "registry.npmjs.org" || u.User != nil || !ok || e != nil || len(raw) != 64 {
			return "", fmt.Errorf("unverified npm dependency %q", name)
		}
	}
	if err = run("ci"); err != nil {
		return "", err
	}
	removeTempDir(filepath.Join(dir, ".npm-cache"))
	return fmt.Sprintf("sha256:%x", sha256.Sum256(data)), nil
}

// Resolve the package's declared CLI instead of executing an npm shell shim.
func (r release) nodeArgs(path string, args []string) (string, []string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", nil, err
	}
	var pkg struct {
		Name, Version string
		Bin           json.RawMessage
	}
	if json.Unmarshal(data, &pkg) != nil || pkg.Name != r.npmPackage || pkg.Version != r.version {
		return "", nil, errors.New("unexpected npm package")
	}
	var bin string
	if json.Unmarshal(pkg.Bin, &bin) != nil {
		var bins map[string]string
		if err = json.Unmarshal(pkg.Bin, &bins); err != nil {
			return "", nil, err
		}
		bin = bins[r.server]
	}
	if !filepath.IsLocal(bin) {
		return "", nil, errors.New("invalid npm launcher")
	}
	node, err := exec.LookPath("node")
	return node, append([]string{filepath.Join(filepath.Dir(path), bin)}, args...), err
}
