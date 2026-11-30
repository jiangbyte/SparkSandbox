package sandbox

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// Step 表示编译或运行中的一步命令。
type Step struct {
	Name    string   `json:"name,omitempty"`
	Command []string `json:"command"`
	Env     []string `json:"env,omitempty"` // 步骤附加环境变量
	Limits  *Limits  `json:"-"`
}

// ResolveSteps 校验并解析请求中的 steps：最后一步为运行，前面为编译。
func ResolveSteps(req *RunRequest) ([]Step, error) {
	if req == nil {
		return nil, fmt.Errorf("空请求")
	}
	if len(req.Steps) == 0 {
		return nil, fmt.Errorf("steps 不能为空")
	}

	// 1. 深拷贝并校验每步 command 非空
	out := make([]Step, 0, len(req.Steps))
	for i, s := range req.Steps {
		if len(s.Command) == 0 {
			return nil, fmt.Errorf("steps[%d].command 不能为空", i)
		}
		cmd := append([]string{}, s.Command...)
		cmd, err := resolveCmdPath(cmd)
		if err != nil {
			return nil, err
		}
		name := strings.TrimSpace(s.Name)
		if name == "" {
			if i == len(req.Steps)-1 {
				name = "run"
			} else {
				name = "compile"
			}
		}
		out = append(out, Step{
			Name:    name,
			Command: cmd,
			Env:     append([]string{}, s.Env...),
		})
	}
	return out, nil
}

func resolveCmdPath(cmd []string) ([]string, error) {
	if len(cmd) == 0 {
		return cmd, nil
	}
	out := append([]string{}, cmd...)
	if strings.HasPrefix(out[0], "./") || strings.Contains(out[0], "/") {
		return out, nil
	}
	p, err := exec.LookPath(out[0])
	if err != nil {
		return nil, fmt.Errorf("未找到命令 %s: %w", out[0], err)
	}
	abs, err := filepath.Abs(p)
	if err == nil {
		out[0] = abs
	} else {
		out[0] = p
	}
	return out, nil
}

// SafeJoin 将相对路径限制在 root 下，防止路径穿越。
func SafeJoin(root, rel string) (string, error) {
	if rel == "" || strings.Contains(rel, "\x00") || filepath.IsAbs(rel) {
		return "", fmt.Errorf("非法路径")
	}
	rel = filepath.Clean("/" + rel)
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", fmt.Errorf("非法路径")
	}
	full := filepath.Join(root, rel)
	cleanRoot := filepath.Clean(root)
	if full != cleanRoot && !strings.HasPrefix(full, cleanRoot+string(filepath.Separator)) {
		return "", fmt.Errorf("非法路径")
	}
	return full, nil
}
