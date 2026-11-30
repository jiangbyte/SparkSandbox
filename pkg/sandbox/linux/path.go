package linux

import (
	"fmt"
	"path/filepath"
	"strings"
)

// SafeJoin 将相对路径限制在 root 下，防止路径穿越。
func SafeJoin(root, rel string) (string, error) {
	rel = filepath.Clean("/" + rel)
	rel = strings.TrimPrefix(rel, "/")
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return "", fmt.Errorf("非法路径")
	}
	full := filepath.Join(root, rel)
	cleanRoot := filepath.Clean(root)
	if full != cleanRoot && !strings.HasPrefix(full, cleanRoot+string(filepath.Separator)) {
		return "", fmt.Errorf("非法路径")
	}
	return full, nil
}
