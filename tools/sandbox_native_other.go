//go:build !darwin && !linux

package tools

// Windows 等没有原生后端的平台仍由 SandboxCheck 应用软策略。
func nativeBackend() (nativeLauncher, error) { return nil, nil }
