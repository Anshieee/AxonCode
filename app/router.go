package app

import (
	"fmt"
	"strings"

	"axoncode/agent"
	"axoncode/agent/router"
	"axoncode/config"
)

func (w *Workspace) Start() {
	w.loadRouterPatterns()
	w.mu.Lock()
	w.probeVision()
	w.mu.Unlock()
	router.EnsureAssetsAsync(func(status router.Status, detail string) {
		if status == router.StatusReady {
			agent.SetSemanticAssist(router.LooksComplex)
			return
		}
		if status == router.StatusDownloadFailed || status == router.StatusInitFailed {
			w.mu.Lock()
			defer w.mu.Unlock()
			if !w.closed {
				w.notice(fmt.Sprintf("语义路由不可用，自动模式将从 flash 起步。%s", detail))
			}
		}
	})
}

func (w *Workspace) loadRouterPatterns() {
	res, err := config.EnsureRouterFile(config.RouterPatterns{Pro: router.DefaultProPatterns(), Flash: router.DefaultFlashPatterns()})
	if err != nil {
		w.StartupNotes = append(w.StartupNotes, fmt.Sprintf("**router.yaml 准备失败**,本次用内置默认:%v", err))
		return
	}
	// 只在真覆盖了用户文件时说一声。首次生成不吭声 —— 那是每个新用户都会经历的
	// 静默初始化,报一句只会变成噪音。
	var synced []string
	if res.RefreshedPro {
		synced = append(synced, "升级 pro")
	}
	if res.RefreshedFlash {
		synced = append(synced, "维持 flash")
	}
	if len(synced) > 0 {
		w.StartupNotes = append(w.StartupNotes, fmt.Sprintf("路由样板句已同步到新版内置默认:%s(检测到你未修改过这些组)",
			strings.Join(synced, "、")))
	}

	cur, err := config.LoadRouterPatterns()
	if err != nil {
		w.StartupNotes = append(w.StartupNotes, fmt.Sprintf("**router.yaml 读取失败**,本次用内置默认:%v", err))
		return
	}
	router.SetUserPatterns(cur.Pro, cur.Flash)
}

func SaveRouterPatterns(cur, defaults config.RouterPatterns) error {
	if err := config.SaveRouterPatterns(cur, defaults); err != nil {
		return err
	}
	router.SetUserPatterns(cur.Pro, cur.Flash)
	return nil
}
