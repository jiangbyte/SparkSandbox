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
	seccompRetErrno       = 0x00050000
	auditArchX86_64       = 0xc000003e
)

// 禁止通过 clone 再次创建命名空间（unshare/setns 已拦截，补上 clone 旁路）。
const cloneNamespaceMask = unix.CLONE_NEWNS | unix.CLONE_NEWUTS | unix.CLONE_NEWIPC |
	unix.CLONE_NEWUSER | unix.CLONE_NEWPID | unix.CLONE_NEWNET | unix.CLONE_NEWCGROUP

// installSeccomp 安装危险 syscall 过滤器：命名空间/特权调用默认 KILL；clone3→ENOSYS 以兼容 Go 运行时回退。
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
		unix.SYS_CHROOT,
		unix.SYS_PERSONALITY,
		unix.SYS_CAPSET,
	}

	seen := map[uint32]struct{}{}
	uniq := make([]uint32, 0, len(denied))
	for _, nr := range denied {
		if _, ok := seen[nr]; ok {
			continue
		}
		seen[nr] = struct{}{}
		uniq = append(uniq, nr)
	}

	filter := buildSeccompFilter(uniq)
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

func buildSeccompFilter(denied []uint32) []unix.SockFilter {
	var ins []unix.SockFilter
	// 1. 架构门禁
	ins = append(ins, bpfLoadArch())
	ins = append(ins, bpfJEQ(auditArchX86_64, 1, 0))
	ins = append(ins, bpfRet(seccompRetKillProcess))

	// 2. 加载 syscall 号
	ins = append(ins, bpfLoadNR())

	// 3. clone3 → ENOSYS，迫使 Go/glibc 回退到 clone（仍受下方命名空间标志拦截）
	ins = append(ins, bpfJEQ(uint32(unix.SYS_CLONE3), 0, 1))
	ins = append(ins, bpfRet(seccompRetErrno|uint32(unix.ENOSYS)))

	// 4. clone + 命名空间标志 → KILL；普通线程 clone 放行
	//    JEQ CLONE, 0, 4：非 clone 则跳过后续 4 条
	ins = append(ins, bpfJEQ(uint32(unix.SYS_CLONE), 0, 4))
	ins = append(ins, bpfLoadArg0Lo())
	ins = append(ins, bpfAnd(uint32(cloneNamespaceMask)))
	ins = append(ins, bpfJEQ(0, 1, 0)) // 无命名空间位则跳过 KILL
	ins = append(ins, bpfRet(seccompRetKillProcess))

	// 5. 其它危险调用黑名单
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

// bpfLoadArg0Lo 加载 seccomp_data.args[0] 低 32 位（x86_64 clone flags）。
func bpfLoadArg0Lo() unix.SockFilter {
	return unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 16}
}

func bpfAnd(k uint32) unix.SockFilter {
	return unix.SockFilter{Code: unix.BPF_ALU | unix.BPF_AND | unix.BPF_K, K: k}
}

func bpfJEQ(k uint32, jt, jf uint8) unix.SockFilter {
	return unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jt: jt, Jf: jf, K: k}
}

func bpfRet(k uint32) unix.SockFilter {
	return unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: k}
}
