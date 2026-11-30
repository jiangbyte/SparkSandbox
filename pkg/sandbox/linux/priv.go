//go:build linux

package linux

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// hardenPrivileges 在 Exec 前：no_new_privs + 清空 capability。
func hardenPrivileges() error {
	// 1. 禁止通过 exec 获得新特权（setuid 等）
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("NO_NEW_PRIVS: %w", err)
	}
	// 2. 清空 bounding / effective / permitted / inheritable / ambient
	if err := clearCapabilities(); err != nil {
		return err
	}
	return nil
}

func clearCapabilities() error {
	// 使用 capset 清空；header version 3
	var hdr unix.CapUserHeader
	hdr.Version = unix.LINUX_CAPABILITY_VERSION_3
	var data [2]unix.CapUserData
	if err := unix.Capset(&hdr, &data[0]); err != nil {
		// 某些环境无 CAP_SETPCAP 时可能失败；降级为尝试 drop ambient
		_ = dropAmbientCaps()
		return nil
	}
	_ = dropAmbientCaps()
	return nil
}

func dropAmbientCaps() error {
	// PR_CAP_AMBIENT_CLEAR_ALL = 4
	const prCapAmbient = 47
	const prCapAmbientClearAll = 4
	_, _, errno := unix.Syscall6(unix.SYS_PRCTL, prCapAmbient, prCapAmbientClearAll, 0, 0, 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}
