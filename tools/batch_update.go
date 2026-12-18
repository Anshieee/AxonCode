package tools

import (
	"bytes"
	"fmt"
	"hash/maphash"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/aymanbagabas/go-udiff"
)

// 同一路径的 Write、Update 与批量提交互斥。分桶避免长期保存每个文件名。
var updateLocks [256]sync.Mutex
var updateSeed = maphash.MakeSeed()

func lockUpdate(path string) func() {
	mu := &updateLocks[byte(maphash.String(updateSeed, strings.ToLower(path)))]
	mu.Lock()
	return mu.Unlock
}

type batchMatch struct {
	udiff.Edit
	index, line, column int
	old                 string
}

func batchUpdate(path string, args map[string]any) ToolResult {
	for _, key := range []string{"old_string", "new_string", "replace_all"} {
		if _, ok := args[key]; ok {
			return ToolResult{Output: "错误: edits 不能与 " + key + " 混用"}
		}
	}
	preview, ok := args["dry_run"].(bool)
	if _, present := args["dry_run"]; present && !ok {
		return ToolResult{Output: "错误: dry_run 必须为布尔值"}
	}
	items, _ := args["edits"].([]any)
	if len(items) == 0 {
		return ToolResult{Output: "错误: edits 必须是非空数组"}
	}
	abs, err := confineToWorkspace(path)
	if err != nil {
		return ToolResult{Output: err.Error()}
	}
	target, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return ToolResult{Output: err.Error()}
	}
	if _, err = confineToWorkspace(target); err != nil {
		return ToolResult{Output: err.Error()}
	}
	info, err := os.Stat(target)
	if err != nil {
		return ToolResult{Output: err.Error()}
	}
	if !info.Mode().IsRegular() {
		return ToolResult{Output: "错误: 只能批量编辑普通文件"}
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return ToolResult{Output: err.Error()}
	}
	content, crlf := toLF(string(data))
	matches := make([]batchMatch, len(items))
	for i, item := range items {
		pair, _ := item.(map[string]any)
		old, _ := pair["old_string"].(string)
		replacement, ok := pair["new_string"].(string)
		search, _ := toLF(old)
		replacement, _ = toLF(replacement)
		if !ok || len(pair) != 2 || search == "" || search == replacement {
			return ToolResult{Output: fmt.Sprintf("错误: edits[%d] 仅允许不同的字符串 old_string 和 new_string，old_string 不能为空", i)}
		}
		start := strings.Index(content, search)
		if start < 0 {
			return ToolResult{Output: fmt.Sprintf("错误: edits[%d] 未找到 old_string", i)}
		}
		// 从下一字节继续，识别 aaa 中 aa 这样的重叠命中。
		if strings.Contains(content[start+1:], search) {
			return ToolResult{Output: fmt.Sprintf("错误: edits[%d] 匹配多处，请增加上下文", i)}
		}
		prefix := content[:start]
		matches[i] = batchMatch{Edit: udiff.Edit{Start: start, End: start + len(search), New: replacement}, index: i, old: old,
			line: 1 + strings.Count(prefix, "\n"), column: 1 + utf8.RuneCountInString(prefix[strings.LastIndexByte(prefix, '\n')+1:])}
	}
	sort.SliceStable(matches, func(i, j int) bool { return matches[i].Start < matches[j].Start })
	edits := make([]udiff.Edit, len(matches))
	var report strings.Builder
	for i, m := range matches {
		if i > 0 && m.Start < matches[i-1].End {
			return ToolResult{Output: fmt.Sprintf("错误: edits[%d] 与 edits[%d] 范围重叠", m.index, matches[i-1].index)}
		}
		edits[i] = m.Edit
		fmt.Fprintf(&report, "edits[%d] 原文第 %d 行第 %d 列\n", m.index, m.line, m.column)
	}
	updated, err := udiff.Apply(content, edits)
	if err != nil {
		return ToolResult{Output: err.Error()}
	}
	if updated == content {
		return ToolResult{Output: "错误: 整批替换后内容未变"}
	}
	diff, err := udiff.ToUnifiedDiff(path, path, content, edits, 3)
	if err != nil {
		return ToolResult{Output: err.Error()}
	}
	report.WriteString(diff.String())
	if preview {
		return ToolResult{Success: true, Output: "预览（未写入）\n" + report.String()}
	}
	if crlf {
		updated = strings.ReplaceAll(updated, "\n", "\r\n")
	}
	if err := commitBatch(target, info, data, updated); err != nil {
		return ToolResult{Output: fmt.Sprintf("整批写入失败 (edits[0..%d]): %v", len(items)-1, err)}
	}
	CodeGraphInvalidate()
	for _, m := range matches {
		editLineCache.Store(editLineKey(path, m.old), m.line)
	}
	return ToolResult{Success: true, Output: fmt.Sprintf("已替换 %d 处\n", len(items)) + report.String()}
}

// 先在同目录完整写入，提交前重新核对文件身份、权限和原始字节。
// 外部进程不受进程内锁约束，最后一次检查与 rename 之间仍有极短的竞争窗口。
func commitBatch(path string, info os.FileInfo, original []byte, updated string) error {
	if info.Mode().Perm()&0222 == 0 {
		return os.ErrPermission
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".axon-update-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(updated)
	if err == nil {
		err = tmp.Chmod(info.Mode().Perm())
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}

	defer lockUpdate(path)()
	current, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !os.SameFile(info, current) || current.Mode() != info.Mode() {
		return fmt.Errorf("文件或权限已变更，请重新读取")
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	latest, err := io.ReadAll(f)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	current, err = os.Lstat(path)
	if err != nil {
		return err
	}
	if !os.SameFile(info, current) || current.Mode() != info.Mode() || !bytes.Equal(latest, original) {
		return fmt.Errorf("文件内容已变更，请重新读取")
	}
	return os.Rename(tmp.Name(), path)
}
