//go:build linux

package linux

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// DeriveWorkMount 在工作根之外派生统一挂载点（user ns 无法在 / 下 mkdir /workspace）。
func DeriveWorkMount(workRoot string) string {
	return filepath.Clean(workRoot) + ".ws"
}

// setupMountNamespace 加固挂载：系统只读、作业挂载、敏感路径严格屏蔽、工具链按需 RO bind。
func setupMountNamespace(hostWorkDir, workMount string, roBinds []string) error {
	if workMount == "" {
		return fmt.Errorf("空 work mount")
	}
	// 1. 传播私有化
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return fmt.Errorf("MS_PRIVATE: %w", err)
	}

	// 2. 本作业目录 → 统一挂载点
	if err := os.MkdirAll(hostWorkDir, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(workMount, 0o755); err != nil {
		return fmt.Errorf("mkdir work mount: %w", err)
	}
	if err := unix.Mount(hostWorkDir, workMount, "", unix.MS_BIND, ""); err != nil {
		return fmt.Errorf("bind workspace: %w", err)
	}

	// 3. 先盖敏感文件（须在 /etc 只读重挂之前，否则 bind 会 EROFS）
	if err := maskSensitiveFiles(workMount); err != nil {
		_ = err
	}
	// 4. 系统路径只读重挂（不开放整个 /home）；容器内 REC remount 可能失败，回退非 REC
	roPaths := []string{
		"/bin", "/sbin", "/usr", "/lib", "/lib64", "/lib32",
		"/etc", "/opt",
	}
	for _, p := range roPaths {
		if st, err := os.Stat(p); err != nil || !st.IsDir() {
			continue
		}
		if err := remountReadOnly(p); err != nil {
			_ = err
		}
	}
	// 4b. Docker 常把 hosts/resolv/hostname 单独 bind，父目录 RO 盖不住
	for _, p := range []string{"/etc/hosts", "/etc/hostname", "/etc/resolv.conf"} {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		_ = remountReadOnly(p)
	}

	// 5. 先把将被屏蔽树下的工具链 stash 到作业挂载点（屏蔽后按原路径挂回）
	type stashBind struct {
		Target string
		Stash  string
		Dir    bool
	}
	var stashed []stashBind
	stashRoot := filepath.Join(workMount, ".robind")
	_ = os.MkdirAll(stashRoot, 0o755)
	for i, src := range roBinds {
		src = filepath.Clean(src)
		if src == "" || src == "/" {
			continue
		}
		st, err := os.Stat(src)
		if err != nil {
			continue
		}
		stash := filepath.Join(stashRoot, strconv.Itoa(i))
		if st.IsDir() {
			if err := os.MkdirAll(stash, 0o755); err != nil {
				continue
			}
			if err := unix.Mount(src, stash, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
				continue
			}
			_ = unix.Mount(stash, stash, "", unix.MS_BIND|unix.MS_REC|unix.MS_REMOUNT|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV, "")
			stashed = append(stashed, stashBind{Target: src, Stash: stash, Dir: true})
			continue
		}
		if err := os.MkdirAll(filepath.Dir(stash), 0o755); err != nil {
			continue
		}
		f, err := os.OpenFile(stash, os.O_CREATE|os.O_RDONLY, 0o555)
		if err != nil {
			continue
		}
		_ = f.Close()
		if err := unix.Mount(src, stash, "", unix.MS_BIND, ""); err != nil {
			continue
		}
		_ = unix.Mount(stash, stash, "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV, "")
		stashed = append(stashed, stashBind{Target: src, Stash: stash, Dir: false})
	}

	// 5. 独立 proc（hidepid=2 隐藏他人进程；再掩码 init 的 root/cwd/fd 等逃逸口）
	_ = unix.Unmount("/proc", unix.MNT_DETACH)
	if err := unix.Mount("proc", "/proc", "proc", unix.MS_NOSUID|unix.MS_NOEXEC|unix.MS_NODEV, "hidepid=2"); err != nil {
		if err := unix.Mount("proc", "/proc", "proc", unix.MS_NOSUID|unix.MS_NOEXEC|unix.MS_NODEV, ""); err != nil {
			return fmt.Errorf("mount proc: %w", err)
		}
	}
	maskProcEscapePaths(workMount)

	// 6. 最小化 /dev
	if err := setupMinimalDev(workMount); err != nil {
		_ = err
	}

	// 7. /tmp 独立 tmpfs
	if !isPathUnder(hostWorkDir, "/tmp") && !isPathUnder(workMount, "/tmp") {
		_ = os.MkdirAll("/tmp", 0o1777)
		_ = unix.Mount("tmpfs", "/tmp", "tmpfs", unix.MS_NOSUID|unix.MS_NODEV, "size=256m,mode=1777")
	}

	// 8. 盖住工作根，隐藏兄弟 job-*
	workRoot := filepath.Dir(filepath.Clean(hostWorkDir))
	if workRoot != "/" && workRoot != "." && !isPathUnder(workMount, workRoot) {
		_ = unix.Mount("tmpfs", workRoot, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, "size=1m,mode=755")
	}

	// 9. 严格屏蔽敏感/逃逸常用路径（不因本机 SDK 位置删减；工具链靠上面的 RO bind）
	for _, p := range sensitiveMaskPaths() {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		if isPathUnder(workMount, p) || workMount == p {
			continue
		}
		_ = unix.Mount("tmpfs", p, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, "size=1m,mode=755")
	}

	// 10. 将 stash 的工具链按原路径挂回（此时父树已被 tmpfs 替换）
	for _, b := range stashed {
		if b.Dir {
			if err := os.MkdirAll(b.Target, 0o755); err != nil {
				continue
			}
			if err := unix.Mount(b.Stash, b.Target, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
				continue
			}
			_ = unix.Mount(b.Target, b.Target, "", unix.MS_BIND|unix.MS_REC|unix.MS_REMOUNT|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV, "")
			continue
		}
		if err := os.MkdirAll(filepath.Dir(b.Target), 0o755); err != nil {
			continue
		}
		f, err := os.OpenFile(b.Target, os.O_CREATE|os.O_RDONLY, 0o555)
		if err != nil {
			continue
		}
		_ = f.Close()
		if err := unix.Mount(b.Stash, b.Target, "", unix.MS_BIND, ""); err != nil {
			continue
		}
		_ = unix.Mount(b.Target, b.Target, "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV, "")
	}

	// 11. 敏感路径 tmpfs 再只读重挂，防止 user ns 内 root 往空树里落文件
	for _, p := range sensitiveMaskPaths() {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		if isPathUnder(workMount, p) || workMount == p {
			continue
		}
		_ = unix.Mount(p, p, "", unix.MS_REMOUNT|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, "")
	}

	// 12. UTS + 进入作业视图
	_ = unix.Sethostname([]byte("sandbox"))
	if err := unix.Chdir(workMount); err != nil {
		return fmt.Errorf("chdir workspace: %w", err)
	}
	return nil
}

// remountReadOnly 将路径 bind 后只读重挂；优先 MS_REC，失败则非递归。
func remountReadOnly(p string) error {
	flags := uintptr(unix.MS_BIND | unix.MS_REC)
	if err := unix.Mount(p, p, "", flags, ""); err != nil {
		flags = unix.MS_BIND
		if err := unix.Mount(p, p, "", flags, ""); err != nil {
			return err
		}
	}
	ro := flags | unix.MS_REMOUNT | unix.MS_RDONLY | unix.MS_NOSUID | unix.MS_NODEV
	if err := unix.Mount(p, p, "", ro, ""); err != nil {
		ro = unix.MS_BIND | unix.MS_REMOUNT | unix.MS_RDONLY | unix.MS_NOSUID | unix.MS_NODEV
		if err := unix.Mount(p, p, "", ro, ""); err != nil {
			return err
		}
	}
	return nil
}

// maskSensitiveFiles 用空文件 RO bind 覆盖敏感文件，避免容器内 world-readable shadow。
func maskSensitiveFiles(workMount string) error {
	files := []string{
		"/etc/shadow", "/etc/gshadow", "/etc/sudoers",
		"/etc/shadow-", "/etc/gshadow-",
	}
	stashDir := filepath.Join(workMount, ".filemask")
	if err := os.MkdirAll(stashDir, 0o755); err != nil {
		return err
	}
	for i, p := range files {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		empty := filepath.Join(stashDir, strconv.Itoa(i))
		f, err := os.OpenFile(empty, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o000)
		if err != nil {
			continue
		}
		_ = f.Close()
		_ = os.Chmod(empty, 0o000)
		if err := unix.Mount(empty, p, "", unix.MS_BIND, ""); err != nil {
			continue
		}
		_ = unix.Mount(p, p, "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV, "")
	}
	return nil
}

// maskProcEscapePaths 加固 /proc：root/cwd/exe 为魔术符号链接无法可靠遮盖（且 PID1=用户进程时
// 遮盖 /proc/1/fd 会误伤自身）；此处遮盖可 bind 的信息泄露面，并依赖 hidepid + 敏感路径 tmpfs。
func maskProcEscapePaths(workMount string) {
	// 1. 准备空目录与空文件作为 bind 源
	base := filepath.Join(workMount, ".procmask")
	emptyDir := filepath.Join(base, "dir")
	emptyFile := filepath.Join(base, "file")
	_ = os.MkdirAll(emptyDir, 0o555)
	// 0400：不可写即可；000 会导致宿主机清理作业目录时 RemoveAll 失败
	if f, err := os.OpenFile(emptyFile, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o400); err == nil {
		_ = f.Close()
		_ = os.Chmod(emptyFile, 0o400)
	}

	// 2. 仅遮盖「非自身 pid」目录下的可挂载项（fork 出的子进程若可见，阻断 fd/ns 穿越）
	//    引导阶段只有 PID 1，此处主要覆盖随后可能出现的其它 pid；自身用 /proc/self 不受影响。
	for _, pid := range listOtherProcPIDs() {
		prefix := "/proc/" + pid
		for _, suf := range []string{"/map_files", "/fd", "/fdinfo", "/net", "/ns", "/attr"} {
			p := prefix + suf
			if _, err := os.Lstat(p); err != nil {
				continue
			}
			if err := unix.Mount(emptyDir, p, "", unix.MS_BIND, ""); err != nil {
				continue
			}
			_ = unix.Mount(p, p, "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, "")
		}
		for _, suf := range []string{"/mem", "/environ", "/cmdline", "/maps", "/smaps", "/mountinfo", "/mounts"} {
			p := prefix + suf
			if _, err := os.Lstat(p); err != nil {
				continue
			}
			if err := unix.Mount(emptyFile, p, "", unix.MS_BIND, ""); err != nil {
				continue
			}
			_ = unix.Mount(p, p, "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, "")
		}
	}
}

// listOtherProcPIDs 列出 /proc 下非自身的数字 pid（hidepid=2 时通常为空）。
func listOtherProcPIDs() []string {
	self := strconv.Itoa(os.Getpid())
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		name := e.Name()
		if name == self {
			continue
		}
		if _, err := strconv.Atoi(name); err != nil {
			continue
		}
		out = append(out, name)
	}
	return out
}

// sensitiveMaskPaths 返回应被 tmpfs 盖住的敏感/逃逸路径（完整列表，不按本机布局删减）。
func sensitiveMaskPaths() []string {
	return []string{
		"/home", "/root", "/boot", "/lost+found",
		"/sys", "/dev/shm", "/dev/mqueue",
		"/proc/sys", "/proc/sysrq-trigger", "/proc/irq", "/proc/bus",
		"/proc/acpi", "/proc/scsi", "/proc/kcore", "/proc/kallsyms",
		"/proc/asound", "/proc/firewire", "/proc/fs", "/proc/dynamic_debug",
		"/proc/kmsg", "/proc/config.gz", "/proc/timer_list", "/proc/sched_debug",
		"/proc/keys", "/proc/key-users",
		"/run", "/run/user", "/run/systemd", "/var/run",
		"/media", "/mnt", "/srv", "/snap",
		"/var/lib/docker", "/var/lib/containers", "/var/lib/kubelet",
		"/var/lib/lxc", "/var/lib/machine", "/var/log",
		"/data", "/host", "/mnt/host",
	}
}

func setupMinimalDev(stashRoot string) error {
	if _, err := os.Stat("/dev"); err != nil {
		return err
	}
	stash := filepath.Join(stashRoot, ".devhost")
	_ = os.MkdirAll(stash, 0o755)
	devs := []string{"null", "zero", "full", "random", "urandom", "tty"}
	for _, name := range devs {
		src := filepath.Join("/dev", name)
		dst := filepath.Join(stash, name)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		f, err := os.OpenFile(dst, os.O_CREATE|os.O_RDONLY, 0o666)
		if err != nil {
			continue
		}
		_ = f.Close()
		_ = unix.Mount(src, dst, "", unix.MS_BIND, "")
	}
	if err := unix.Mount("tmpfs", "/dev", "tmpfs", unix.MS_NOSUID|unix.MS_NOEXEC, "size=8m,mode=755"); err != nil {
		return err
	}
	_ = os.MkdirAll("/dev/pts", 0o755)
	_ = unix.Mount("devpts", "/dev/pts", "devpts", 0, "newinstance,ptmxmode=0666")
	for _, name := range devs {
		src := filepath.Join(stash, name)
		dst := filepath.Join("/dev", name)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		f, err := os.OpenFile(dst, os.O_CREATE|os.O_RDONLY, 0o666)
		if err != nil {
			continue
		}
		_ = f.Close()
		_ = unix.Mount(src, dst, "", unix.MS_BIND, "")
	}
	return nil
}

func ensureWorkTree(base string) (string, error) {
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(base, "job-*")
	if err != nil {
		return "", err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

func absWorkDir(p string) (string, error) {
	return filepath.Abs(p)
}

// MapToSandboxPath 将宿主机作业路径映射为沙箱内统一挂载路径。
func MapToSandboxPath(hostWork, workMount, path string) string {
	if path == "" || hostWork == "" {
		return path
	}
	if workMount == "" {
		workMount = hostWork
	}
	cleanHost := filepath.Clean(hostWork)
	cleanPath := filepath.Clean(path)
	if cleanPath == cleanHost {
		return workMount
	}
	prefix := cleanHost + string(filepath.Separator)
	if strings.HasPrefix(cleanPath, prefix) {
		return workMount + cleanPath[len(cleanHost):]
	}
	return path
}

func isPathUnder(path, parent string) bool {
	absPath, err1 := filepath.Abs(path)
	absParent, err2 := filepath.Abs(parent)
	if err1 != nil || err2 != nil {
		return false
	}
	absPath = filepath.Clean(absPath)
	absParent = filepath.Clean(absParent)
	if absPath == absParent {
		return true
	}
	prefix := absParent + string(filepath.Separator)
	return len(absPath) > len(prefix) && absPath[:len(prefix)] == prefix
}
