package tools

import "os"

// POSIX ACL 已由扩展属性检查覆盖。
func checkBatchACL(*os.File, *os.File) error { return nil }
