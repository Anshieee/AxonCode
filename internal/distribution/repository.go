// Package distribution shares release metadata between the CLI and UI.
package distribution

import (
	"os"
	"path/filepath"
	"strings"
)

// Repository is overridden by GoReleaser for forks.
var Repository = "Lzcwbcgs/AxonCode"

func Source() string {
	home, err := os.UserHomeDir()
	if err == nil {
		data, _ := os.ReadFile(filepath.Join(home, ".axoncode", ".upgrade_source"))
		if strings.TrimSpace(string(data)) == "gitee" {
			return "gitee"
		}
	}
	return "github"
}
