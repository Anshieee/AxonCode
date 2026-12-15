package lsp

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"axoncode/codegraph"
)

const scanEntryLimit = 4096

type projectKey struct{ server, dir string }
type project struct {
	projectKey
	source  string
	markers []string
}

var markers = map[string][]string{
	"gopls":                       {"go.mod", "go.work"},
	"jdtls":                       {"pom.xml", "build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts"},
	"csharp-ls":                   {"*.csproj", "*.sln", "*.slnx"},
	"typescript-language-server":  {"package.json", "tsconfig.json", "jsconfig.json"},
	"vscode-html-language-server": {"package.json"},
	"vscode-css-language-server":  {"package.json"},
	"rust-analyzer":               {"Cargo.toml"},
	"pyright-langserver":          {"pyproject.toml", "pyrightconfig.json", "setup.py", "requirements.txt"},
	"intelephense":                {"composer.json"},
	"clangd":                      {"compile_commands.json", "CMakeLists.txt", "compile_flags.txt"},
}

func skipSample(name string) bool {
	switch strings.ToLower(name) {
	case "sample", "samples", "example", "examples", "demo", "demos", "fixtures", "testdata", "__fixtures__":
		return true
	}
	return false
}

func openWorkspace(root string) (*os.Root, error) {
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	if codegraph.ForbiddenRoot(root) || codegraph.ForbiddenRoot(real) {
		return nil, fmt.Errorf("工作区范围过大，已禁用项目检测")
	}
	return os.OpenRoot(root)
}

// Explicit queries recheck ancestors, independent of the startup budget and
// any changes to project files. Never follow a directory link into another project.
func projectForFile(ctx context.Context, root, path, server string) (project, error) {
	if err := ctx.Err(); err != nil {
		return project{}, err
	}
	if !filepath.IsLocal(path) {
		return project{}, fmt.Errorf("只允许工作区内的文件")
	}
	r, err := openWorkspace(root)
	if err != nil {
		return project{}, err
	}
	defer r.Close()
	path = filepath.Clean(path)
	prefix := "."
	for _, name := range strings.Split(path, string(filepath.Separator)) {
		if err := ctx.Err(); err != nil {
			return project{}, err
		}
		prefix = filepath.Join(prefix, name)
		info, err := r.Lstat(prefix)
		if err != nil {
			return project{}, err
		}
		if prefix == path && !info.Mode().IsRegular() {
			return project{}, fmt.Errorf("只允许普通文件")
		}
		if info.Mode()&os.ModeSymlink != 0 || (info.IsDir() && codegraph.ShouldSkipDir(name)) {
			return project{}, fmt.Errorf("已忽略 %s", prefix)
		}
	}
	p := project{projectKey: projectKey{server, filepath.Dir(path)}, source: path}
	remaining := scanEntryLimit
	for dir := p.dir; ; dir = filepath.Dir(dir) {
		if err := ctx.Err(); err != nil {
			return project{}, err
		}
		for _, pattern := range markers[server] {
			if strings.HasPrefix(pattern, "*") {
				continue
			}
			info, err := r.Lstat(filepath.Join(dir, pattern))
			if err == nil && info.Mode().IsRegular() {
				p.markers = append(p.markers, pattern)
			}
		}
		if server == "csharp-ls" {
			f, err := r.Open(dir)
			if err != nil {
				return project{}, err
			}
			names, err := csharpMarkers(ctx, f, &remaining)
			f.Close()
			if err != nil {
				return project{}, err
			}
			p.markers = names
		}
		if len(p.markers) > 0 {
			p.dir = dir
			return p, nil
		}
		if dir == "." {
			return p, nil
		}
	}
}

func csharpMarkers(ctx context.Context, f *os.File, remaining *int) ([]string, error) {
	var names []string
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// Share one budget across ancestors. Probe one extra entry to distinguish
		// exact EOF from truncation. Never guess a parent from incomplete evidence.
		entries, err := f.ReadDir(min(64, *remaining+1))
		truncated := len(entries) > *remaining
		if truncated {
			entries = entries[:*remaining]
		}
		*remaining -= len(entries)
		for _, e := range entries {
			if e.Type().IsRegular() && matchesMarker("csharp-ls", e.Name()) {
				names = append(names, e.Name())
			}
		}
		// A single marker fixes the nearest root even if the list is incomplete.
		if truncated && len(names) == 0 {
			return nil, fmt.Errorf("C# 项目标记扫描超出目录项预算，请在更具体的项目目录打开工作区")
		}
		if truncated || err == io.EOF {
			slices.Sort(names)
			return names, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

func matchesMarker(server, name string) bool {
	for _, pattern := range markers[server] {
		if ok, _ := filepath.Match(pattern, name); ok {
			return true
		}
	}
	return false
}

type Inventory struct {
	projects []project
	partial  bool
	reason   string
}

// Detect reads directory entries only. Bound breadth as well as depth, even
// for a single enormous directory (WalkDir would read and sort it in full).
func Detect(root string) Inventory {
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Millisecond)
	defer cancel()
	return scan(ctx, root, scanEntryLimit)
}

func scan(ctx context.Context, root string, budget int) Inventory {
	r, err := openWorkspace(root)
	if err != nil {
		return Inventory{reason: err.Error()}
	}
	defer r.Close()
	var result Inventory
	found := map[projectKey][]string{}
	sources := map[projectKey]string{}
	queue := []string{"."}
	for len(queue) > 0 {
		dir := queue[0]
		queue = queue[1:]
		if budget <= 0 || ctx.Err() != nil {
			result.partial = true
			break
		}
		f, err := r.Open(dir)
		if err != nil {
			if dir == "." {
				return Inventory{reason: err.Error()}
			}
			result.partial = true
			continue
		}
		for budget > 0 && ctx.Err() == nil {
			entries, err := f.ReadDir(min(64, budget))
			budget -= len(entries)
			for _, e := range entries {
				name := e.Name()
				if e.IsDir() {
					if !codegraph.ShouldSkipDir(name) && !skipSample(name) {
						queue = append(queue, filepath.Join(dir, name))
					}
					continue
				}
				if !e.Type().IsRegular() {
					continue
				}
				if lang, ok := languages[strings.ToLower(filepath.Ext(name))]; ok {
					key := projectKey{lang.server, dir}
					if sources[key] == "" || name < sources[key] {
						sources[key] = name
					}
				}
				for server := range markers {
					if matchesMarker(server, name) {
						key := projectKey{server, dir}
						found[key] = append(found[key], name)
					}
				}
			}
			if err != nil {
				if err != io.EOF {
					if dir == "." {
						f.Close()
						return Inventory{reason: err.Error()}
					}
					result.partial = true
				}
				break
			}
		}
		f.Close()
		if budget == 0 || ctx.Err() != nil {
			result.partial = true
			break
		}
	}
	// Require a source under a matching marker. Loose files are opt-in.
	selected := map[projectKey]string{}
	for key, name := range sources {
		source := filepath.Join(key.dir, name)
		for {
			if len(found[key]) > 0 {
				if selected[key] == "" || source < selected[key] {
					selected[key] = source
				}
				break
			}
			if key.dir == "." {
				break
			}
			key.dir = filepath.Dir(key.dir)
		}
	}
	for key, source := range selected {
		slices.Sort(found[key])
		result.projects = append(result.projects, project{key, source, found[key]})
	}
	slices.SortFunc(result.projects, func(a, b project) int {
		if a.dir != b.dir {
			return strings.Compare(a.dir, b.dir)
		}
		return strings.Compare(a.server, b.server)
	})
	return result
}

// Failed distinguishes an inaccessible workspace from an empty or partial scan.
func (i Inventory) Failed() bool { return i.reason != "" }

func (i Inventory) String() string { return i.Report(len(i.projects)) }

// Report limits the number of candidates included in a tool response.
func (i Inventory) Report(limit int) string {
	if i.reason != "" {
		return i.reason
	}
	var b strings.Builder
	fmt.Fprintln(&b, "LSP 项目候选（根目录 / 服务 / 标记 + 源文件）")
	for n, p := range i.projects {
		if n >= limit {
			fmt.Fprintf(&b, "另有 %d 个候选，可增大 max 查看。\n", len(i.projects)-n)
			break
		}
		fmt.Fprintln(&b, p)
	}
	if len(i.projects) == 0 {
		fmt.Fprintln(&b, "未发现有源文件佐证的项目，可指定单个文件按需匹配。")
	}
	if i.partial {
		fmt.Fprintln(&b, "扫描未完成（预算或访问限制），指定文件时会重新匹配。")
	}
	return b.String()
}

// Explain reports the same choice as Query without resolving or starting a server.
func Explain(ctx context.Context, root, path string) (string, error) {
	lang, ok := languages[strings.ToLower(filepath.Ext(path))]
	if !ok {
		return "", fmt.Errorf("没有为 %s 配置语言服务器", filepath.Ext(path))
	}
	p, err := projectForFile(ctx, root, path, lang.server)
	if err != nil {
		return "", err
	}
	return p.String(), nil
}

func (p project) String() string {
	reason := "无适用标记，按文件所在目录匹配"
	if len(p.markers) > 0 {
		reason = fmt.Sprintf("最近标记 %q", p.markers)
	}
	return fmt.Sprintf("%q  %s  %s + %q", filepath.ToSlash(p.dir), p.server, reason, filepath.ToSlash(p.source))
}
