package app

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const fileMentionCacheCap = 5000

var errStopWalk = errors.New("stop walk")

// ListWorkspaceFiles 遍历 workspace,返回工作区相对路径(/ 分隔),按修改时间新→旧排序。
// 目录带尾随 "/"(便于在选择器里区分、选中后继续下钻),文件不带。
// 跳过 .git / node_modules / vendor 及隐藏目录,跳过隐藏文件;复用 glob_file.go 的忽略口径。
// 累计到 fileMentionCacheCap 即停,避免病态大仓库遍历过久。
func ListWorkspaceFiles(root string) []string {
	type fent struct {
		rel string
		mod int64
	}
	var ents []fent
	add := func(rel string, mod int64) bool {
		ents = append(ents, fent{rel, mod})
		return len(ents) < fileMentionCacheCap
	}
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		name := info.Name()
		if info.IsDir() {
			if name == ".git" || name == "node_modules" || name == "vendor" ||
				(p != root && strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			if p == root {
				return nil // 不收根目录自身
			}
			rel, e := filepath.Rel(root, p)
			if e != nil {
				return nil
			}
			if !add(filepath.ToSlash(rel)+"/", info.ModTime().Unix()) {
				return errStopWalk
			}
			return nil
		}
		if strings.HasPrefix(name, ".") {
			return nil
		}
		rel, e := filepath.Rel(root, p)
		if e != nil {
			return nil
		}
		if !add(filepath.ToSlash(rel), info.ModTime().Unix()) {
			return errStopWalk
		}
		return nil
	})
	sort.Slice(ents, func(i, j int) bool { return ents[i].mod > ents[j].mod })
	out := make([]string, len(ents))
	for i, e := range ents {
		out[i] = e.rel
	}
	return out
}

// === 提交时解析 ===

// fileMentionRe 匹配 "@路径" token(路径含字母数字及 / . - _ ~)。
var fileMentionRe = regexp.MustCompile(`@([A-Za-z0-9_./~\-]+)`)

// ResolveFileMentions 把文本里指向真实存在路径(文件或目录)的 "@相对路径" 替换成反引号包裹的
// 相对路径,让模型识别为引用并按需调 Read(文件)/ List(目录)。指向不存在路径的 @token
// 原样保留(可能是邮箱、@here 等)。
func ResolveFileMentions(text, workspace string) string {
	return fileMentionRe.ReplaceAllStringFunc(text, func(match string) string {
		rel := strings.TrimPrefix(match, "@")
		abs := rel
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(workspace, rel)
		}
		if _, err := os.Stat(abs); err != nil {
			return match
		}
		return "`" + rel + "`"
	})
}
