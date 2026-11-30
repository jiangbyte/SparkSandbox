//go:build linux

package linux

import (
	"syscall"
)

// rusageOf 从 WaitStatus 关联的 Rusage 提取 CPU/内存（Maxrss 单位因平台而异：Linux 为 KB）。
func rusageOf(ee *syscall.Rusage) (cpuMs, maxRssKb int64) {
	if ee == nil {
		return 0, 0
	}
	cpuMs = ee.Utime.Nano()/1_000_000 + ee.Stime.Nano()/1_000_000
	maxRssKb = int64(ee.Maxrss)
	return cpuMs, maxRssKb
}
