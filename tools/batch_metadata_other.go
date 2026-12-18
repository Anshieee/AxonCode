//go:build !linux && !darwin && !windows

package tools

import "os"

// 其他平台仅保留普通权限位，rename 不保留硬链接关系和额外文件属性。
func checkBatchMetadata(*os.File, string) error { return nil }
