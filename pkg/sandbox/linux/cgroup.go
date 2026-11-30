//go:build linux

package linux

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
)

// CgroupVersion 标识宿主机 cgroup 形态。
type CgroupVersion int

const (
	CgroupNone CgroupVersion = iota
	CgroupV1
	CgroupV2
	CgroupHybrid // 同时有 v1 控制器与 v2 统一层级时优先用 v2
)

// UsageStats 一次作业的资源计量快照。
type UsageStats struct {
	MemoryPeakKb    int64
	MemoryCurrentKb int64
	CPUTimeMs       int64
	PidsPeak        int64
	OOMKilled       bool
	Source          string // v2 / v1 / rusage / sample
}

// CgroupHandle 单次作业的 cgroup 句柄（v1 可能对应多路径）。
type CgroupHandle struct {
	Version CgroupVersion
	// v2
	V2Path string
	// v1 分控制器路径
	V1Memory string
	V1CPU    string
	V1CPUAcct string
	V1Pids   string
}

// CgroupManager 兼容 cgroup v1 / v2 / hybrid。
type CgroupManager struct {
	version CgroupVersion
	// v2
	v2Root string
	// v1 roots（已含 light-sandbox 前缀目录）
	v1MemoryRoot  string
	v1CPURoot     string
	v1CPUAcctRoot string
	v1PidsRoot    string
	engID string // 本管理器实例前缀，避免同进程多 Engine 碰撞
}

// 进程内全局序号，配合 pid/engID 保证并发作业 cgroup 名唯一。
var cgroupJobSeq atomic.Uint64

// DetectAndOpenCgroup 自动探测并初始化可用的 cgroup 根。
func DetectAndOpenCgroup(configuredV2 string) (*CgroupManager, error) {
	ver := detectCgroupVersion()
	m := &CgroupManager{version: ver, engID: newCgroupEngID()}

	switch ver {
	case CgroupV2, CgroupHybrid:
		root, err := detectV2Root(configuredV2)
		if err != nil {
			// hybrid 下 v2 失败则尝试纯 v1
			if ver == CgroupHybrid {
				if err1 := m.initV1(); err1 == nil {
					m.version = CgroupV1
					return m, nil
				}
			}
			return nil, err
		}
		// 每个 Engine 使用独立子树，避免并发 Destroy 误伤其它实例的 job-*
		instRoot := filepath.Join(root, "eng-"+m.engID)
		if err := os.MkdirAll(instRoot, 0o755); err != nil {
			return nil, err
		}
		_ = enableV2Controllers(instRoot)
		m.v2Root = instRoot
		m.version = CgroupV2
		return m, nil
	case CgroupV1:
		if err := m.initV1(); err != nil {
			return nil, err
		}
		return m, nil
	default:
		return nil, fmt.Errorf("未检测到可用 cgroup")
	}
}

func newCgroupEngID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d-%d", os.Getpid(), cgroupJobSeq.Add(1))
	}
	return fmt.Sprintf("%d-%s", os.Getpid(), hex.EncodeToString(b[:]))
}

func detectCgroupVersion() CgroupVersion {
	hasV2 := false
	if st, err := os.Stat("/sys/fs/cgroup/cgroup.controllers"); err == nil && !st.IsDir() {
		hasV2 = true
	}
	// 典型 v1：存在 memory/cpu 子目录且为独立挂载
	hasV1 := false
	if st, err := os.Stat("/sys/fs/cgroup/memory"); err == nil && st.IsDir() {
		if _, err := os.Stat("/sys/fs/cgroup/memory/tasks"); err == nil {
			hasV1 = true
		}
		if _, err := os.Stat("/sys/fs/cgroup/memory/cgroup.procs"); err == nil {
			// 也可能是 cgroup2 上的子目录名冲突；再看 memory.limit_in_bytes
			if _, err := os.Stat("/sys/fs/cgroup/memory/memory.limit_in_bytes"); err == nil {
				hasV1 = true
			}
		}
	}
	if hasV2 && hasV1 {
		return CgroupHybrid
	}
	if hasV2 {
		return CgroupV2
	}
	if hasV1 {
		return CgroupV1
	}
	// 纯 unified：只有 cgroup.controllers
	if hasV2 {
		return CgroupV2
	}
	return CgroupNone
}

func detectV2Root(configured string) (string, error) {
	if configured != "" {
		if err := os.MkdirAll(configured, 0o755); err != nil {
			return "", err
		}
		_ = enableV2Controllers(configured)
		if err := probeV2Writable(configured); err != nil {
			return "", err
		}
		return configured, nil
	}
	self, err := readSelfCgroupV2Path()
	if err != nil {
		return "", err
	}
	for _, base := range []string{filepath.Dir(self), self} {
		if base == "" || base == "/" || base == "/sys/fs/cgroup" {
			continue
		}
		root := filepath.Join(base, "light-sandbox")
		if strings.HasSuffix(strings.TrimSuffix(base, "/"), "light-sandbox") {
			root = base
		}
		if err := os.MkdirAll(root, 0o755); err != nil {
			continue
		}
		_ = enableV2Controllers(root)
		if err := probeV2Writable(root); err != nil {
			continue
		}
		return root, nil
	}
	return "", fmt.Errorf("无法找到可写的 cgroup v2 根目录")
}

func probeV2Writable(root string) error {
	probe := filepath.Join(root, ".probe")
	if err := os.MkdirAll(probe, 0o755); err != nil {
		return err
	}
	defer func() { _ = os.Remove(probe) }()
	return os.WriteFile(filepath.Join(probe, "memory.max"), []byte("max\n"), 0o644)
}

func readSelfCgroupV2Path() (string, error) {
	data, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) == 3 && parts[1] == "" {
			return filepath.Join("/sys/fs/cgroup", parts[2]), nil
		}
	}
	return "", fmt.Errorf("未找到 cgroup v2 路径")
}

func enableV2Controllers(dir string) error {
	_ = os.WriteFile(filepath.Join(dir, "cgroup.subtree_control"), []byte("+memory +pids\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "cgroup.subtree_control"), []byte("+memory +pids +cpu\n"), 0o644)
	return nil
}

func (m *CgroupManager) initV1() error {
	type pair struct {
		ctrl string
		dst  *string
	}
	need := []pair{
		{"memory", &m.v1MemoryRoot},
		{"cpu", &m.v1CPURoot},
		{"cpuacct", &m.v1CPUAcctRoot},
		{"pids", &m.v1PidsRoot},
	}
	// cpu 与 cpuacct 可能合并为 cpu,cpuacct
	for _, n := range need {
		base := filepath.Join("/sys/fs/cgroup", n.ctrl)
		if _, err := os.Stat(base); err != nil {
			if n.ctrl == "cpuacct" {
				base = "/sys/fs/cgroup/cpu,cpuacct"
			} else if n.ctrl == "cpu" {
				base = "/sys/fs/cgroup/cpu,cpuacct"
			} else {
				continue
			}
			if _, err := os.Stat(base); err != nil {
				continue
			}
		}
		if m.engID == "" {
			m.engID = newCgroupEngID()
		}
		root := filepath.Join(base, "light-sandbox", "eng-"+m.engID)
		if err := os.MkdirAll(root, 0o755); err != nil {
			continue
		}
		*n.dst = root
	}
	if m.v1MemoryRoot == "" && m.v1PidsRoot == "" && m.v1CPUAcctRoot == "" && m.v1CPURoot == "" {
		return fmt.Errorf("无法初始化 cgroup v1 根目录")
	}
	return nil
}

// DetectCgroupRoot 兼容旧调用：仅返回 v2 根或错误。
func DetectCgroupRoot(configured string) (string, error) {
	m, err := DetectAndOpenCgroup(configured)
	if err != nil {
		return "", err
	}
	if m.version == CgroupV2 && m.v2Root != "" {
		return m.v2Root, nil
	}
	if m.v2Root != "" {
		return m.v2Root, nil
	}
	return "", fmt.Errorf("当前为 cgroup v1，请使用 DetectAndOpenCgroup")
}

func NewCgroupManager(root string) *CgroupManager {
	return &CgroupManager{version: CgroupV2, v2Root: root, engID: newCgroupEngID()}
}

func (m *CgroupManager) Available() bool {
	return m != nil && m.version != CgroupNone
}

func (m *CgroupManager) Version() CgroupVersion {
	if m == nil {
		return CgroupNone
	}
	return m.version
}

func (m *CgroupManager) Root() string {
	if m == nil {
		return ""
	}
	if m.v2Root != "" {
		return m.v2Root
	}
	if m.v1MemoryRoot != "" {
		return m.v1MemoryRoot
	}
	return m.v1PidsRoot
}

// Create 创建作业 cgroup 并写入限额。
func (m *CgroupManager) Create(lim Limits) (*CgroupHandle, error) {
	if m == nil || !m.Available() {
		return nil, fmt.Errorf("cgroup 不可用")
	}
	if m.engID == "" {
		m.engID = newCgroupEngID()
	}
	// 全局唯一名：多进程 / 同进程多 Engine 并发时不得复用 job-N
	name := fmt.Sprintf("job-%s-%d", m.engID, cgroupJobSeq.Add(1))

	if m.version == CgroupV2 {
		path := filepath.Join(m.v2Root, name)
		if err := os.MkdirAll(path, 0o755); err != nil {
			return nil, err
		}
		if err := applyV2Limits(path, lim); err != nil {
			_ = os.Remove(path)
			return nil, err
		}
		return &CgroupHandle{Version: CgroupV2, V2Path: path}, nil
	}

	h := &CgroupHandle{Version: CgroupV1}
	cleanup := func() {
		m.Destroy(h)
	}
	if m.v1MemoryRoot != "" {
		p := filepath.Join(m.v1MemoryRoot, name)
		if err := os.MkdirAll(p, 0o755); err != nil {
			return nil, err
		}
		h.V1Memory = p
		if lim.MemoryKb > 0 {
			bytes := lim.MemoryKb * 1024
			if err := os.WriteFile(filepath.Join(p, "memory.limit_in_bytes"), []byte(strconv.FormatInt(bytes, 10)), 0o644); err != nil {
				cleanup()
				return nil, fmt.Errorf("设置 memory.limit_in_bytes 失败: %w", err)
			}
			_ = os.WriteFile(filepath.Join(p, "memory.memsw.limit_in_bytes"), []byte(strconv.FormatInt(bytes, 10)), 0o644)
			_ = os.WriteFile(filepath.Join(p, "memory.oom_control"), []byte("0"), 0o644) // 允许 OOM kill
		}
	}
	cpuRoot := m.v1CPUAcctRoot
	if cpuRoot == "" {
		cpuRoot = m.v1CPURoot
	}
	if cpuRoot != "" {
		p := filepath.Join(cpuRoot, name)
		if err := os.MkdirAll(p, 0o755); err != nil {
			cleanup()
			return nil, err
		}
		h.V1CPUAcct = p
		h.V1CPU = p
		if lim.CPUMs > 0 {
			// cpu.cfs_quota_us / period：按 100ms period 折算
			period := int64(100000)
			quota := lim.CPUMs * 1000 // us；若 CPUMs=1000 → 1s 额度/100ms？不对
			// 更合理：不设 CFS 配额，靠 RLIMIT_CPU + 墙钟；此处仅建组记账
			_ = period
			_ = quota
		}
	}
	if m.v1PidsRoot != "" {
		p := filepath.Join(m.v1PidsRoot, name)
		if err := os.MkdirAll(p, 0o755); err != nil {
			cleanup()
			return nil, err
		}
		h.V1Pids = p
		if lim.Proc > 0 {
			if err := os.WriteFile(filepath.Join(p, "pids.max"), []byte(strconv.FormatInt(lim.Proc, 10)), 0o644); err != nil {
				cleanup()
				return nil, fmt.Errorf("设置 pids.max 失败: %w", err)
			}
		}
	}
	return h, nil
}

func applyV2Limits(path string, lim Limits) error {
	if lim.MemoryKb > 0 {
		bytes := lim.MemoryKb * 1024
		if err := os.WriteFile(filepath.Join(path, "memory.max"), []byte(strconv.FormatInt(bytes, 10)+"\n"), 0o644); err != nil {
			return fmt.Errorf("设置 memory.max 失败: %w", err)
		}
		_ = os.WriteFile(filepath.Join(path, "memory.swap.max"), []byte("0\n"), 0o644)
		_ = os.WriteFile(filepath.Join(path, "memory.oom.group"), []byte("1\n"), 0o644)
	}
	if lim.Proc > 0 {
		if err := os.WriteFile(filepath.Join(path, "pids.max"), []byte(strconv.FormatInt(lim.Proc, 10)+"\n"), 0o644); err != nil {
			return fmt.Errorf("设置 pids.max 失败: %w", err)
		}
	}
	if lim.CPUMs > 0 {
		// cpu.max: quota period；用 100ms period，quota = CPUMs*1000us 表示每 period 可用 CPU 时间
		// 对 OJ 更常见是累计 CPU；cgroup v2 的 cpu.max 是带宽限制。累计靠 cpu.stat。
		// 这里设一个宽松带宽避免单核占死宿主机：最多 100% 一核
		_ = os.WriteFile(filepath.Join(path, "cpu.max"), []byte("100000 100000\n"), 0o644)
	}
	return nil
}

// AddProc 将进程放入作业 cgroup（所有相关控制器）。
func (m *CgroupManager) AddProc(h *CgroupHandle, pid int) error {
	if h == nil {
		return fmt.Errorf("空 cgroup handle")
	}
	pidStr := strconv.Itoa(pid) + "\n"
	var last error
	write := func(dir string) {
		if dir == "" {
			return
		}
		// v1 用 tasks 更早兼容，同时写 cgroup.procs
		if err := os.WriteFile(filepath.Join(dir, "cgroup.procs"), []byte(pidStr), 0o644); err != nil {
			if err2 := os.WriteFile(filepath.Join(dir, "tasks"), []byte(pidStr), 0o644); err2 != nil {
				last = err
			}
		}
	}
	if h.Version == CgroupV2 {
		write(h.V2Path)
		return last
	}
	write(h.V1Memory)
	write(h.V1CPU)
	write(h.V1CPUAcct)
	write(h.V1Pids)
	return last
}

// OpenDirFD 打开可用于 clone3(CLONE_INTO_CGROUP) 的目录（仅 v2）。
func (h *CgroupHandle) OpenDirFD() (*os.File, error) {
	if h == nil || h.Version != CgroupV2 || h.V2Path == "" {
		return nil, fmt.Errorf("仅 cgroup v2 支持 CgroupFD")
	}
	return os.Open(h.V2Path)
}

// Usage 读取计量；优先 peak，并识别 OOM。
func (m *CgroupManager) Usage(h *CgroupHandle) UsageStats {
	if h == nil {
		return UsageStats{}
	}
	if h.Version == CgroupV2 {
		return readV2Usage(h.V2Path)
	}
	return readV1Usage(h)
}

func readV2Usage(path string) UsageStats {
	u := UsageStats{Source: "v2"}
	if b, err := os.ReadFile(filepath.Join(path, "memory.peak")); err == nil {
		if v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil {
			u.MemoryPeakKb = bytesToKb(v)
		}
	}
	if b, err := os.ReadFile(filepath.Join(path, "memory.current")); err == nil {
		if v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil {
			u.MemoryCurrentKb = bytesToKb(v)
			if u.MemoryPeakKb < u.MemoryCurrentKb {
				u.MemoryPeakKb = u.MemoryCurrentKb
			}
		}
	}
	if b, err := os.ReadFile(filepath.Join(path, "memory.events")); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			fields := strings.Fields(line)
			if len(fields) != 2 {
				continue
			}
			if fields[0] == "oom" || fields[0] == "oom_kill" {
				if v, err := strconv.ParseInt(fields[1], 10, 64); err == nil && v > 0 {
					u.OOMKilled = true
				}
			}
		}
	}
	if b, err := os.ReadFile(filepath.Join(path, "cpu.stat")); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "usage_usec ") {
				fields := strings.Fields(line)
				if len(fields) == 2 {
					if v, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
						u.CPUTimeMs = v / 1000
					}
				}
			}
		}
	}
	if b, err := os.ReadFile(filepath.Join(path, "pids.peak")); err == nil {
		if v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil {
			u.PidsPeak = v
		}
	}
	return u
}

func readV1Usage(h *CgroupHandle) UsageStats {
	u := UsageStats{Source: "v1"}
	if h.V1Memory != "" {
		if b, err := os.ReadFile(filepath.Join(h.V1Memory, "memory.max_usage_in_bytes")); err == nil {
			if v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil {
				u.MemoryPeakKb = bytesToKb(v)
			}
		}
		if b, err := os.ReadFile(filepath.Join(h.V1Memory, "memory.usage_in_bytes")); err == nil {
			if v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil {
				u.MemoryCurrentKb = bytesToKb(v)
				if u.MemoryPeakKb < u.MemoryCurrentKb {
					u.MemoryPeakKb = u.MemoryCurrentKb
				}
			}
		}
		if b, err := os.ReadFile(filepath.Join(h.V1Memory, "memory.oom_control")); err == nil {
			// 含 under_oom / oom_kill 等
			if strings.Contains(string(b), "oom_kill ") {
				for _, line := range strings.Split(string(b), "\n") {
					fields := strings.Fields(line)
					if len(fields) >= 2 && fields[0] == "oom_kill" {
						if v, err := strconv.ParseInt(fields[1], 10, 64); err == nil && v > 0 {
							u.OOMKilled = true
						}
					}
				}
			}
		}
		// memory.failcnt > 0 也视为触顶
		if b, err := os.ReadFile(filepath.Join(h.V1Memory, "memory.failcnt")); err == nil {
			if v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil && v > 0 {
				u.OOMKilled = true
			}
		}
	}
	cpuPath := h.V1CPUAcct
	if cpuPath == "" {
		cpuPath = h.V1CPU
	}
	if cpuPath != "" {
		if b, err := os.ReadFile(filepath.Join(cpuPath, "cpuacct.usage")); err == nil {
			if v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil {
				u.CPUTimeMs = v / 1_000_000 // ns → ms
			}
		}
	}
	if h.V1Pids != "" {
		if b, err := os.ReadFile(filepath.Join(h.V1Pids, "pids.current")); err == nil {
			if v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil {
				u.PidsPeak = v
			}
		}
	}
	return u
}

// Destroy 杀掉组内进程并删除 cgroup。
func (m *CgroupManager) Destroy(h *CgroupHandle) {
	if h == nil {
		return
	}
	killAndRemove := func(dir string) {
		if dir == "" {
			return
		}
		_ = os.WriteFile(filepath.Join(dir, "cgroup.kill"), []byte("1\n"), 0o644)
		// v1: 把进程移出较难，直接尝试 rmdir；先写空 freeze 等
		_ = os.Remove(dir)
	}
	if h.Version == CgroupV2 {
		killAndRemove(h.V2Path)
		return
	}
	killAndRemove(h.V1Memory)
	killAndRemove(h.V1CPU)
	killAndRemove(h.V1CPUAcct)
	killAndRemove(h.V1Pids)
}

// bytesToKb 字节转 KiB，向上取整，避免触顶时因截断低估峰值。
func bytesToKb(bytes int64) int64 {
	if bytes <= 0 {
		return 0
	}
	return (bytes + 1023) / 1024
}
