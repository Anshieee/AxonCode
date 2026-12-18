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
	target, err := confineToWorkspace(path)
	if err != nil {
		return ToolResult{Output: err.Error()}
	}
	info, data, err := batchSnapshot(target)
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
		start, ambiguous := exactBatchMatch(content, search)
		if start < 0 {
			return ToolResult{Output: fmt.Sprintf("错误: edits[%d] 未找到 old_string。批量编辑仅统一换行，不容忍空白或缩进差异，也不还原字面量转义，请重新 Read 并复制原文", i)}
		}
		if ambiguous {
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
		updated = applyBatchCRLF(string(data), edits)
	}
	if err := commitBatch(target, info, data, updated); err != nil {
		return ToolResult{Output: fmt.Sprintf("整批写入失败，本批次未提交任何修改 (%s): %v", path, err)}
	}
	CodeGraphInvalidate()
	for _, m := range matches {
		editLineCache.Store(editLineKey(path, m.old), m.line)
	}
	return ToolResult{Success: true, Output: fmt.Sprintf("已替换 %d 处\n", len(items)) + report.String()}
}

// Windows 上 os.Stat 可能直到 SameFile 才按路径获取文件 ID。
// 从同一个句柄获取身份和内容，确保两者属于同一份快照。
func batchSnapshot(path string) (os.FileInfo, []byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("错误: 只能批量编辑普通文件")
	}
	f, info, err := openBatchFile(path, os.O_RDONLY)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	return info, data, err
}

// Lstat 仅用于快速拒绝。打开后以实际句柄为准，防止检查期间文件被替换。
func openBatchFile(path string, flags int) (*os.File, os.FileInfo, error) {
	f, err := os.OpenFile(path, flags|batchOpenFlags, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("错误: 只能批量编辑普通文件")
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

// 将归一化后的边界映射回原始字节，只为替换文本采用 CRLF，保留其他行的换行。
func applyBatchCRLF(raw string, edits []udiff.Edit) string {
	pos, normalizedPos := 0, 0
	advance := func(end int) {
		for normalizedPos < end {
			if strings.HasPrefix(raw[pos:], "\r\n") {
				pos++
			}
			pos++
			normalizedPos++
		}
	}
	var out strings.Builder
	for _, edit := range edits {
		from := pos
		advance(edit.Start)
		out.WriteString(raw[from:pos])
		out.WriteString(strings.ReplaceAll(edit.New, "\n", "\r\n"))
		advance(edit.End)
	}
	out.WriteString(raw[pos:])
	return out.String()
}

func exactBatchMatch(content, search string) (int, bool) {
	if search == "" {
		return -1, false
	}
	start := strings.Index(content, search)
	// 从下一字节继续，识别 aaa 中 aa 这样的重叠命中。
	return start, start >= 0 && strings.Contains(content[start+1:], search)
}

// LocateBatchEditLine 按批量编辑的精确规则定位，歧义或无匹配时不显示行号。
func LocateBatchEditLine(content, old string) int {
	content, _ = toLF(content)
	old, _ = toLF(old)
	start, ambiguous := exactBatchMatch(content, old)
	if start < 0 || ambiguous {
		return 0
	}
	return strings.Count(content[:start], "\n") + 1
}

// 先在同目录完整写入，提交前重新核对文件身份、权限和原始字节。
// 外部进程仍可能在最后检查与 rename 之间改变路径、内容、权限或其他元数据。
func commitBatch(path string, info os.FileInfo, original []byte, updated string) error {
	if info.Mode().Perm()&0222 == 0 {
		return os.ErrPermission
	}
	// rename 会替换 inode。不能安全保留的属性应拒绝提交，尤其不能把
	// 原文件的 setuid/setgid 权限直接赋给修改后的可执行内容。
	if info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return fmt.Errorf("文件含特殊权限位，无法安全替换")
	}
	if err := checkBatchAttributes(info); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".axon-update-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	closed := false
	defer func() {
		if !closed {
			tmp.Close()
		}
	}()
	if _, err = tmp.WriteString(updated); err != nil {
		return err
	}
	if err = tmp.Chmod(info.Mode().Perm()); err != nil {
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
	f, opened, err := openBatchFile(path, os.O_RDWR)
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) {
		f.Close()
		return fmt.Errorf("文件已替换，请重新读取")
	}
	err = verifyBatch(f, info, original, tmp)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	// 关闭前确认即将重命名的路径仍指向刚才验证过的临时文件。
	candidate, err := tmp.Stat()
	if err != nil {
		return err
	}
	named, err := os.Lstat(tmp.Name())
	if err != nil {
		return err
	}
	if !os.SameFile(candidate, named) {
		return fmt.Errorf("临时文件已替换")
	}
	closed = true
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func verifyBatch(f *os.File, info os.FileInfo, original []byte, temp *os.File) error {
	latest, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	current, err := os.Lstat(f.Name())
	if err != nil {
		return err
	}
	if !os.SameFile(info, current) || current.Mode() != info.Mode() || !bytes.Equal(latest, original) {
		return fmt.Errorf("文件内容已变更，请重新读取")
	}
	if err := checkBatchAttributes(current); err != nil {
		return err
	}
	return checkBatchMetadata(f, temp)
}
