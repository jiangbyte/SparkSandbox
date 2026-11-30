package linux

import (
	"os"
	"sort"
	"strings"
)

// RedactPaths 将输出中的宿主机绝对路径替换为占位符，避免泄露作业目录/家目录/二进制路径。
func RedactPaths(s string, secrets map[string]string) string {
	if s == "" || len(secrets) == 0 {
		return s
	}
	type pair struct {
		from, to string
	}
	list := make([]pair, 0, len(secrets))
	for from, to := range secrets {
		if from == "" || to == "" {
			continue
		}
		list = append(list, pair{from, to})
	}
	// 1. 长路径优先替换，避免短前缀先匹配截断
	sort.Slice(list, func(i, j int) bool {
		return len(list[i].from) > len(list[j].from)
	})
	for _, p := range list {
		s = strings.ReplaceAll(s, p.from, p.to)
	}
	return s
}

// DefaultRedactSecrets 构造默认脱敏表：作业目录、工作根、挂载点、可执行文件、用户家目录。
func DefaultRedactSecrets(hostWork, workRoot, workMount, selfPath string) map[string]string {
	secrets := map[string]string{}
	if hostWork != "" {
		secrets[hostWork] = "<workdir>"
	}
	if workMount != "" {
		secrets[workMount] = "<workdir>"
	}
	if workRoot != "" && workRoot != hostWork {
		secrets[workRoot] = "<workroot>"
	}
	if selfPath != "" {
		secrets[selfPath] = "<bin>"
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" && home != "/" {
		secrets[home] = "<home>"
	}
	return secrets
}
