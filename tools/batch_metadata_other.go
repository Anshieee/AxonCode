//go:build !linux && !darwin && !windows

package tools

import (
	"errors"
	"os"
)

const batchOpenFlags = 0

var errBatchUnsupported = errors.New("当前平台无法验证文件元数据，已拒绝批量替换")

func checkBatchAttributes(os.FileInfo) error      { return errBatchUnsupported }
func checkBatchMetadata(*os.File, *os.File) error { return errBatchUnsupported }
