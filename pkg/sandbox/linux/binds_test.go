package linux

import (
	"os"
	"path/filepath"
	"testing"
)

func TestToolRoot(t *testing.T) {
	if got := toolRoot("/usr/local/go/bin/go"); got != "/usr/local/go" {
		t.Fatalf("got %q", got)
	}
	if got := toolRoot("/usr/bin/python3"); got != "/usr" {
		t.Fatalf("got %q", got)
	}
}

func TestNeedsExplicitBind(t *testing.T) {
	if needsExplicitBind("/usr/bin/python3") {
		t.Fatal("/usr 不应需要显式 bind")
	}
	if !needsExplicitBind("/home/foo/sdk/go") {
		t.Fatal("/home 下工具需要显式 bind")
	}
}

func TestCollectReadonlyBindsFromArgvOnly(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	_ = os.MkdirAll(binDir, 0o755)
	bin := filepath.Join(binDir, "tool")
	_ = os.WriteFile(bin, []byte("x"), 0o755)

	// 不依赖任何语言环境变量名；仅从 argv 绝对路径推断工具根
	got := CollectReadonlyBinds(
		[]string{bin, "main.go"},
		[]string{"JAVA_HOME=" + dir, "GOROOT=/somewhere", "CUSTOM_ROOT=" + dir},
	)
	if len(got) != 1 || got[0] != dir {
		t.Fatalf("got %#v want [%q]", got, dir)
	}

	// 系统路径命令不应产生额外 bind
	got2 := CollectReadonlyBinds([]string{"/usr/bin/python3"}, nil)
	if len(got2) != 0 {
		t.Fatalf("system tool should not bind, got %#v", got2)
	}
}
