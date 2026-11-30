//go:build linux

package linux

import (
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	seccompRetKillProcess = 0x80000000
	seccompRetAllow       = 0x7fff0000
	auditArchX86_64       = 0xc000003e
)

// installSeccomp 安装危险 syscall 默认拒绝（KILL）过滤器。
func installSeccomp() error {
	if runtime.GOARCH != "amd64" {
		return fmt.Errorf("seccomp 首期仅支持 amd64")
	}

	denied := []uint32{
		unix.SYS_PTRACE,
		unix.SYS_PROCESS_VM_READV,
		unix.SYS_PROCESS_VM_WRITEV,
		unix.SYS_PROCESS_MRELEASE,
		unix.SYS_REBOOT,
		unix.SYS_KEXEC_LOAD,
		unix.SYS_KEXEC_FILE_LOAD,
		unix.SYS_INIT_MODULE,
		unix.SYS_FINIT_MODULE,
		unix.SYS_DELETE_MODULE,
		unix.SYS_MOUNT,
		unix.SYS_UMOUNT2,
		unix.SYS_PIVOT_ROOT,
		unix.SYS_SWAPON,
		unix.SYS_SWAPOFF,
		unix.SYS_BPF,
		unix.SYS_PERF_EVENT_OPEN,
		unix.SYS_USERFAULTFD,
		unix.SYS_OPEN_BY_HANDLE_AT,
		unix.SYS_FANOTIFY_INIT,
		unix.SYS_FANOTIFY_MARK,
		unix.SYS_SETNS,
		unix.SYS_UNSHARE,
		unix.SYS_KEYCTL,
		unix.SYS_ADD_KEY,
		unix.SYS_REQUEST_KEY,
		unix.SYS_ACCT,
		unix.SYS_SETHOSTNAME,
		unix.SYS_SETDOMAINNAME,
		unix.SYS_IOPL,
		unix.SYS_IOPERM,
		unix.SYS_MKNOD,
		unix.SYS_MKNODAT,
		unix.SYS_SYSLOG,
		unix.SYS_MODIFY_LDT,
		unix.SYS_LOOKUP_DCOOKIE,
		unix.SYS_IO_URING_SETUP,
		unix.SYS_IO_URING_ENTER,
		unix.SYS_IO_URING_REGISTER,
		unix.SYS_OPEN_TREE,
		unix.SYS_MOVE_MOUNT,
		unix.SYS_FSOPEN,
		unix.SYS_FSCONFIG,
		unix.SYS_FSMOUNT,
		unix.SYS_FSPICK,
		unix.SYS_MOUNT_SETATTR,
	}

	// 去重
	seen := map[uint32]struct{}{}
	uniq := make([]uint32, 0, len(denied))
	for _, nr := range denied {
		if _, ok := seen[nr]; ok {
			continue
		}
		seen[nr] = struct{}{}
		uniq = append(uniq, nr)
	}

	filter := buildDenyListFilter(uniq)
	prog := &unix.SockFprog{
		Len:    uint16(len(filter)),
		Filter: &filter[0],
	}
	_, _, errno := unix.Syscall(unix.SYS_SECCOMP, uintptr(unix.SECCOMP_SET_MODE_FILTER), 0, uintptr(unsafe.Pointer(prog)))
	runtime.KeepAlive(filter)
	runtime.KeepAlive(prog)
	if errno != 0 {
		return errno
	}
	return nil
}

func buildDenyListFilter(denied []uint32) []unix.SockFilter {
	var ins []unix.SockFilter
	ins = append(ins, bpfLoadArch())
	ins = append(ins, bpfJEQ(auditArchX86_64, 1, 0))
	ins = append(ins, bpfRet(seccompRetKillProcess))
	ins = append(ins, bpfLoadNR())
	for _, nr := range denied {
		ins = append(ins, bpfJEQ(nr, 0, 1), bpfRet(seccompRetKillProcess))
	}
	ins = append(ins, bpfRet(seccompRetAllow))
	return ins
}

func bpfLoadArch() unix.SockFilter {
	return unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 4}
}

func bpfLoadNR() unix.SockFilter {
	return unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0}
}

func bpfJEQ(k uint32, jt, jf uint8) unix.SockFilter {
	return unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jt: jt, Jf: jf, K: k}
}

func bpfRet(k uint32) unix.SockFilter {
	return unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: k}
}
