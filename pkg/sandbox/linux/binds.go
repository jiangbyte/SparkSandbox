package linux

import (
	"os"
	"path/filepath"
	"strings"
)

// CollectReadonlyBinds 从命令行绝对路径推断需显式挂回的工具根（与具体语言/环境变量名无关）。
// 系统树（/usr、/bin 等）已在 mount 阶段只读重挂，不会进入结果。
func CollectReadonlyBinds(argv []string, _ []string) []string {
	seen := make(map[string]struct{})
	var out []string
	add := func(p string) {
		p = filepath.Clean(p)
		if p == "" || p == "/" || p == "." {
			return
		}
		if !needsExplicitBind(p) {
			return
		}
		if _, err := os.Stat(p); err != nil {
			return
		}
		if _, ok := seen[p]; ok {
			return
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}

	// 只根据将要 exec 的绝对路径收集：…/bin/tool → 工具根；否则取所在目录
	for _, a := range argv {
		if !filepath.IsAbs(a) {
			continue
		}
		st, err := os.Stat(a)
		if err != nil {
			continue
		}
		if st.IsDir() {
			add(a)
			continue
		}
		add(toolRoot(a))
	}
	return out
}

// toolRoot 推断工具根目录：.../bin/go → .../ ；否则取所在目录。
func toolRoot(bin string) string {
	dir := filepath.Dir(filepath.Clean(bin))
	if filepath.Base(dir) == "bin" {
		return filepath.Dir(dir)
	}
	return dir
}

// needsExplicitBind 系统路径已在 mount 阶段只读重挂，无需再 stash。
func needsExplicitBind(p string) bool {
	p = filepath.Clean(p)
	system := []string{"/usr", "/bin", "/sbin", "/lib", "/lib64", "/lib32", "/etc", "/opt"}
	for _, root := range system {
		if p == root || strings.HasPrefix(p, root+"/") {
			return false
		}
	}
	return true
}
