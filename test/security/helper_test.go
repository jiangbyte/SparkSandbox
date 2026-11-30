//go:build linux

package security_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jiangbyte/light-sandbox/pkg/sandbox"
)

func findSelfBinary(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("LIGHT_SANDBOX_BIN"); p != "" {
		return p
	}
	candidates := []string{
		filepath.Join("..", "..", "bin", "light-sandbox"),
		filepath.Join("bin", "light-sandbox"),
	}
	for _, c := range candidates {
		if abs, err := filepath.Abs(c); err == nil {
			if st, err := os.Stat(abs); err == nil && !st.IsDir() {
				return abs
			}
		}
	}
	t.Fatal("未找到 bin/light-sandbox，请先 make build，或设置 LIGHT_SANDBOX_BIN")
	return ""
}

func newTestEngine(t *testing.T, seccomp bool) *sandbox.Engine {
	t.Helper()
	eng, err := sandbox.NewEngine(sandbox.EngineConfig{
		WorkDir:       "/var/tmp/light-sandbox-sec",
		MaxConcurrent: 4,
		PoolSize:      2,
		Seccomp:       seccomp,
		RequireCgroup: true,
		SelfPath:      findSelfBinary(t),
		DefaultLimits: sandbox.DefaultLimits(),
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	h := eng.Health()
	if !h.Cgroup {
		t.Fatal("cgroup 不可用，安全测试不得静默跳过")
	}
	return eng
}

func runPython(t *testing.T, eng *sandbox.Engine, code string, lim sandbox.Limits) *sandbox.RunResult {
	t.Helper()
	res, err := eng.Run(t.Context(), &sandbox.RunRequest{
		Language: "python3",
		Code:     code,
		Limits:   lim,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return res
}

func runCommand(t *testing.T, eng *sandbox.Engine, cmd []string, lim sandbox.Limits) *sandbox.RunResult {
	t.Helper()
	res, err := eng.Run(t.Context(), &sandbox.RunRequest{
		Command: cmd,
		Limits:  lim,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return res
}

func baseLimits() sandbox.Limits {
	return sandbox.Limits{
		CPUMs: 1000, ClockMs: 3000, MemoryKb: 65536,
		StackKb: 8192, OutputKb: 256, Proc: 32, FileSizeKb: 8192,
	}
}

func requirePython(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Fatal("需要 python3")
	}
}
