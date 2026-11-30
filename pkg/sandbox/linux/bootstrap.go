//go:build linux

package linux

import (
	"encoding/json"
	"fmt"
	"os"
	"syscall"
)

const (
	envBootstrap = "LIGHT_SANDBOX_BOOTSTRAP"
	envConfig    = "LIGHT_SANDBOX_CONFIG"
)

// BootstrapConfig 子进程初始化配置（由父进程写入文件）。
type BootstrapConfig struct {
	WorkDir       string   `json:"work_dir"`        // 宿主机本作业目录（bind 源）
	WorkMount     string   `json:"work_mount"`      // 沙箱内统一挂载点（在 WorkRoot 外，可写）
	ReadonlyBinds []string `json:"readonly_binds"`  // 敏感树屏蔽后按原路径挂回的工具链
	Command       []string `json:"command"`
	Env           []string `json:"env"`
	Limits        Limits   `json:"limits"`
	Seccomp       bool     `json:"seccomp"`
	Network       bool     `json:"network"`
}

// MaybeBootstrap 若处于沙箱子进程引导模式则完成隔离并 exec，不返回。
func MaybeBootstrap() {
	if os.Getenv(envBootstrap) != "1" {
		return
	}
	cfgPath := os.Getenv(envConfig)
	if cfgPath == "" {
		fatalBootstrap("missing config path")
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		fatalBootstrap(err.Error())
	}
	var cfg BootstrapConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		fatalBootstrap(err.Error())
	}
	if err := runBootstrap(cfg); err != nil {
		fatalBootstrap(err.Error())
	}
}

func fatalBootstrap(msg string) {
	_, _ = fmt.Fprintf(os.Stderr, "sandbox bootstrap: %s\n", msg)
	os.Exit(127)
}

func runBootstrap(cfg BootstrapConfig) error {
	// 1. 挂载隔离
	if err := setupMountNamespace(cfg.WorkDir, cfg.WorkMount, cfg.ReadonlyBinds); err != nil {
		return fmt.Errorf("mount: %w", err)
	}
	// 2. 降权：no_new_privs + 清 capability
	if err := hardenPrivileges(); err != nil {
		return fmt.Errorf("priv: %w", err)
	}
	// 临时目录落到可写作业挂载点：/tmp 为小容量 tmpfs，不够 Go 等工具链编译
	tmpBase := cfg.WorkMount
	if tmpBase == "" {
		tmpBase = "/tmp"
	}
	_ = os.MkdirAll(tmpBase+"/.tmp", 0o755)
	_ = os.MkdirAll(tmpBase+"/.gocache", 0o755)
	env := []string{
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"HOME=" + tmpBase,
		"LANG=C.UTF-8",
		"PYTHONDONTWRITEBYTECODE=1",
		"TMPDIR=" + tmpBase + "/.tmp",
		"GOTMPDIR=" + tmpBase + "/.tmp",
		"GOCACHE=" + tmpBase + "/.gocache",
	}
	env = append(env, cfg.Env...)
	// 3. rlimit（不含 AS）
	if err := applyRlimitsBeforeExec(cfg.Limits); err != nil {
		return fmt.Errorf("rlimit: %w", err)
	}
	// 4. seccomp 最后装
	if cfg.Seccomp {
		if err := installSeccomp(); err != nil {
			return fmt.Errorf("seccomp: %w", err)
		}
	}
	if len(cfg.Command) == 0 {
		return fmt.Errorf("empty command")
	}
	return syscall.Exec(cfg.Command[0], cfg.Command, env)
}
