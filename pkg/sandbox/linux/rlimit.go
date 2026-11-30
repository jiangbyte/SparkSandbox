//go:build linux

package linux

import "golang.org/x/sys/unix"

// applyRlimitsBeforeExec 在引导进程即将 Exec 前设置 rlimit。
// 注意：不设 RLIMIT_AS，避免限制加载目标解释器/动态库；内存交给 cgroup。
func applyRlimitsBeforeExec(lim Limits) error {
	if lim.CPUMs > 0 {
		sec := lim.CPUMs / 1000
		if lim.CPUMs%1000 != 0 {
			sec++
		}
		if sec < 1 {
			sec = 1
		}
		if err := setRlimit(unix.RLIMIT_CPU, uint64(sec), uint64(sec)); err != nil {
			return err
		}
	}
	if lim.StackKb > 0 {
		bytes := uint64(lim.StackKb) * 1024
		if err := setRlimit(unix.RLIMIT_STACK, bytes, bytes); err != nil {
			return err
		}
	}
	if lim.FileSizeKb > 0 {
		bytes := uint64(lim.FileSizeKb) * 1024
		if err := setRlimit(unix.RLIMIT_FSIZE, bytes, bytes); err != nil {
			return err
		}
	}
	if lim.Proc > 0 {
		n := uint64(lim.Proc)
		if err := setRlimit(unix.RLIMIT_NPROC, n, n); err != nil {
			return err
		}
	}
	_ = setRlimit(unix.RLIMIT_CORE, 0, 0)
	return nil
}

func setRlimit(resource int, soft, hard uint64) error {
	return unix.Setrlimit(resource, &unix.Rlimit{Cur: soft, Max: hard})
}
