/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file runner_child.cpp
 * @brief 限制、命名空间、rootfs、stdio 与 child_main。
 */

#include "spark_sandbox/runner_detail.hpp"

#include <chrono>
#include <cerrno>
#include <cstring>
#include <fcntl.h>
#include <filesystem>
#include <fstream>
#include <sstream>
#include <signal.h>
#include <sched.h>
#include <algorithm>
#include <climits>
#include <stdexcept>
#include <string>
#include <system_error>
#include <sys/resource.h>
#include <sys/stat.h>
#include <sys/mount.h>
#include <sys/prctl.h>
#include <sys/syscall.h>
#include <sys/types.h>
#include <sys/wait.h>
#include <thread>
#include <unistd.h>
#include <vector>

#include "spark_sandbox/seccomp_profiles.hpp"

namespace spark::runner_detail {
int open_input(const std::string& path) {
    return open(path.empty() ? "/dev/null" : path.c_str(), O_RDONLY);
}

/**
 * @brief 打开/创建标准输出或错误文件；空路径则打开 /dev/null。
 * @param path 输出路径
 * @return 文件描述符，失败为负数
 */
int open_output(const std::string& path) {
    return open(path.empty() ? "/dev/null" : path.c_str(), O_WRONLY | O_CREAT | O_TRUNC, 0644);
}

/**
 * @brief 设置单个 rlimit（cur 与 max 相同）。
 * @param resource RLIMIT_* 常量
 * @param value 限制值
 * @return setrlimit 成功返回 true
 */
bool set_limit_resource(int resource, rlim_t value) {
    struct rlimit limit {};
    limit.rlim_cur = value;
    limit.rlim_max = value;
    return setrlimit(resource, &limit) == 0;
}

/**
 * @brief 在子进程中应用 rlimit；失败则上报并退出。
 * @param spec 进程规格
 * @param error_fd 错误管道
 * @param skip_memory_rlimit 为 true 时跳过 RLIMIT_AS（改由 cgroup 管内存）
 */
void apply_limits_or_die(const ProcessSpec& spec, int error_fd, bool skip_memory_rlimit) {
    if (spec.limits.stack_bytes != kUnlimited &&
        !set_limit_resource(RLIMIT_STACK, static_cast<rlim_t>(spec.limits.stack_bytes))) {
        report_child_error(error_fd, ChildErrorCode::SetLimitFailed);
    }
    // 启用 cgroup 内存时跳过 RLIMIT_AS，让过大的 new[]/malloc 触发 cgroup OOM
    // （SIGKILL→memory_limit_exceeded），而不是过早 bad_alloc/SIGABRT→runtime_error。
    if (!skip_memory_rlimit && !spec.memory_limit_check_only &&
        spec.limits.memory_bytes != kUnlimited &&
        !set_limit_resource(RLIMIT_AS, static_cast<rlim_t>(spec.limits.memory_bytes))) {
        report_child_error(error_fd, ChildErrorCode::SetLimitFailed);
    }
    if (spec.limits.cpu_time_ms != kUnlimited) {
        rlim_t seconds = static_cast<rlim_t>((spec.limits.cpu_time_ms + 999) / 1000 + 1);
        if (!set_limit_resource(RLIMIT_CPU, seconds)) {
            report_child_error(error_fd, ChildErrorCode::SetLimitFailed);
        }
    }
    if (spec.limits.process_count != kUnlimited &&
        !set_limit_resource(RLIMIT_NPROC, static_cast<rlim_t>(spec.limits.process_count))) {
        report_child_error(error_fd, ChildErrorCode::SetLimitFailed);
    }
    if (spec.limits.output_bytes != kUnlimited &&
        !set_limit_resource(RLIMIT_FSIZE, static_cast<rlim_t>(spec.limits.output_bytes))) {
        report_child_error(error_fd, ChildErrorCode::SetLimitFailed);
    }
}

/**
 * @brief 按隔离配置 unshare 命名空间，并可选将根挂载设为 MS_PRIVATE。
 * @param spec 进程规格
 * @param error_fd 错误管道
 */
void apply_namespaces_or_die(const ProcessSpec& spec, int error_fd) {
    const bool needs_mount_namespace = spec.isolation.enable_namespaces || !spec.isolation.rootfs_path.empty();
    if (!needs_mount_namespace) {
        return;
    }
    int flags = 0;
    flags |= CLONE_NEWNS;
    if (spec.isolation.enable_namespaces && spec.isolation.isolate_ipc) flags |= CLONE_NEWIPC;
    if (spec.isolation.enable_namespaces && spec.isolation.isolate_uts) flags |= CLONE_NEWUTS;
    if (spec.isolation.enable_namespaces && spec.isolation.isolate_network) flags |= CLONE_NEWNET;
    if (flags != 0 && unshare(flags) != 0) {
        report_child_error(error_fd, ChildErrorCode::NamespaceFailed);
    }
    if ((spec.isolation.private_mounts || !spec.isolation.rootfs_path.empty()) &&
        mount(nullptr, "/", nullptr, MS_REC | MS_PRIVATE, nullptr) != 0) {
        report_child_error(error_fd, ChildErrorCode::NamespaceFailed);
    }
}

/**
 * @brief 将绝对目标路径映射到 rootfs 内的对应路径。
 * @param rootfs rootfs 根目录
 * @param absolute_target 宿主机绝对目标路径
 * @return rootfs 内路径；非法时设 errno 并返回空
 */
std::filesystem::path rootfs_target_path(
    const std::filesystem::path& rootfs,
    const std::filesystem::path& absolute_target) {
    if (!absolute_target.is_absolute()) {
        errno = EINVAL;
        return {};
    }
    std::filesystem::path relative;
    for (const auto& part : absolute_target) {
        if (part == "/") {
            continue;
        }
        relative /= part;
    }
    return rootfs / relative;
}

/**
 * @brief 在 rootfs 内创建目标并 bind-mount（可选只读/递归）。
 * @param source 源路径
 * @param rootfs rootfs 根
 * @param target 目标绝对路径（映射到 rootfs 内）
 * @param read_only 是否只读重挂载
 * @param recursive 目录是否递归 bind
 * @param error_fd 错误管道
 */
void bind_mount_or_die(
    const std::filesystem::path& source,
    const std::filesystem::path& rootfs,
    const std::filesystem::path& target,
    bool read_only,
    bool recursive,
    int error_fd) {
    auto resolved_target = rootfs_target_path(rootfs, target);
    if (resolved_target.empty()) {
        report_child_error(error_fd, ChildErrorCode::RootfsFailed);
    }
    std::error_code ec;
    const bool source_is_directory = std::filesystem::is_directory(source, ec);
    if (ec) {
        errno = ENOENT;
        report_child_error(error_fd, ChildErrorCode::RootfsFailed);
    }
    if (source_is_directory) {
        std::filesystem::create_directories(resolved_target, ec);
    } else {
        std::filesystem::create_directories(resolved_target.parent_path(), ec);
        if (!ec) {
            int fd = open(resolved_target.c_str(), O_WRONLY | O_CREAT, 0644);
            if (fd >= 0) {
                close(fd);
            } else {
                ec = std::make_error_code(std::errc::io_error);
            }
        }
    }
    if (ec) {
        errno = EIO;
        report_child_error(error_fd, ChildErrorCode::RootfsFailed);
    }
    unsigned long flags = MS_BIND;
    if (recursive && source_is_directory) flags |= MS_REC;
    if (mount(source.c_str(), resolved_target.c_str(), nullptr, flags, nullptr) != 0) {
        report_child_error(error_fd, ChildErrorCode::RootfsFailed);
    }
    if (read_only) {
        unsigned long ro_flags = flags | MS_REMOUNT | MS_RDONLY;
        if (mount(nullptr, resolved_target.c_str(), nullptr, ro_flags, nullptr) != 0) {
            report_child_error(error_fd, ChildErrorCode::RootfsFailed);
        }
    }
}

/**
 * @brief 应用 rootfs：bind root、挂载工作区/额外路径，再 pivot_root 或 chroot。
 * @param spec 进程规格
 * @param error_fd 错误管道
 */
void apply_rootfs_or_die(const ProcessSpec& spec, int error_fd) {
    if (spec.isolation.rootfs_path.empty()) {
        return;
    }
    std::filesystem::path rootfs = std::filesystem::absolute(spec.isolation.rootfs_path);
    if (!std::filesystem::is_directory(rootfs)) {
        errno = ENOENT;
        report_child_error(error_fd, ChildErrorCode::RootfsFailed);
    }
    if (mount(rootfs.c_str(), rootfs.c_str(), nullptr, MS_BIND | MS_REC, nullptr) != 0) {
        report_child_error(error_fd, ChildErrorCode::RootfsFailed);
    }
    if (spec.isolation.bind_workspace && !spec.cwd.empty()) {
        bind_mount_or_die(spec.cwd, rootfs, spec.cwd, false, true, error_fd);
    }
    for (const auto& bind : spec.isolation.bind_mounts) {
        bind_mount_or_die(bind.source, rootfs, bind.target, bind.read_only, bind.recursive, error_fd);
    }
    if (spec.isolation.use_pivot_root) {
        // 按 pid 使用独立 put_old：并发执行共享同一块磁盘上的 rootfs 目录。
        // 固定名 ".old_root" 会在 create/pivot/umount/rmdir 上竞态，导致 ENOENT→security_violation。
        const std::string put_old_name = ".old_root." + std::to_string(static_cast<long long>(getpid()));
        const auto put_old = rootfs / put_old_name;
        const std::string put_old_in_new_root = "/" + put_old_name;
        std::error_code ec;
        std::filesystem::create_directories(put_old, ec);
        if (ec) {
            errno = EIO;
            report_child_error(error_fd, ChildErrorCode::RootfsFailed);
        }
        if (syscall(SYS_pivot_root, rootfs.c_str(), put_old.c_str()) != 0) {
            report_child_error(error_fd, ChildErrorCode::RootfsFailed);
        }
        if (chdir("/") != 0) {
            report_child_error(error_fd, ChildErrorCode::RootfsFailed);
        }
        if (umount2(put_old_in_new_root.c_str(), MNT_DETACH) != 0) {
            report_child_error(error_fd, ChildErrorCode::RootfsFailed);
        }
        (void)rmdir(put_old_in_new_root.c_str());
    } else {
        if (chroot(rootfs.c_str()) != 0 || chdir("/") != 0) {
            report_child_error(error_fd, ChildErrorCode::RootfsFailed);
        }
    }
}

/**
 * @brief 将 stdin/stdout/stderr 重定向到规格指定的文件。
 * @param spec 进程规格
 * @param error_fd 错误管道
 */
void redirect_or_die(const ProcessSpec& spec, int error_fd) {
    int in_fd = open_input(spec.stdin_path);
    if (in_fd < 0) report_child_error(error_fd, ChildErrorCode::StdioFailed);
    int out_fd = open_output(spec.stdout_path);
    if (out_fd < 0) report_child_error(error_fd, ChildErrorCode::StdioFailed);
    int err_fd = (spec.stderr_path == spec.stdout_path) ? dup(out_fd) : open_output(spec.stderr_path);
    if (err_fd < 0) report_child_error(error_fd, ChildErrorCode::StdioFailed);

    if (dup2(in_fd, STDIN_FILENO) < 0 || dup2(out_fd, STDOUT_FILENO) < 0 ||
        dup2(err_fd, STDERR_FILENO) < 0) {
        report_child_error(error_fd, ChildErrorCode::StdioFailed);
    }
    close(in_fd);
    close(out_fd);
    close(err_fd);
}

/**
 * @brief 将标准 IO 重定向到已打开的描述符（用于交互 pipe）。
 */
void redirect_fds_or_die(int in_fd, int out_fd, int err_fd, int error_fd) {
    if (dup2(in_fd, STDIN_FILENO) < 0 || dup2(out_fd, STDOUT_FILENO) < 0 ||
        dup2(err_fd, STDERR_FILENO) < 0) {
        report_child_error(error_fd, ChildErrorCode::StdioFailed);
    }
}

/**
 * @brief 设置不可 dump、禁止获取新特权（NO_NEW_PRIVS）。
 * @param error_fd 错误管道
 */
void apply_process_security_or_die(int error_fd) {
    if (prctl(PR_SET_DUMPABLE, 0, 0, 0, 0) != 0) {
        report_child_error(error_fd, ChildErrorCode::SecuritySetupFailed);
    }
    if (prctl(PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) != 0) {
        report_child_error(error_fd, ChildErrorCode::SecuritySetupFailed);
    }
}

/**
 * @brief 关闭除标准 IO 与 error_fd 外的多余文件描述符。
 * @param error_fd 需保留的错误管道写端
 */
void close_extra_fds(int error_fd) {
#ifdef SYS_close_range
    if (error_fd > 3) {
        (void)syscall(SYS_close_range, 3u, static_cast<unsigned int>(error_fd - 1), 0u);
    }
    if (error_fd < INT_MAX) {
        (void)syscall(SYS_close_range, static_cast<unsigned int>(error_fd + 1), ~0u, 0u);
    }
    return;
#endif
    long max_fd = sysconf(_SC_OPEN_MAX);
    if (max_fd < 0 || max_fd > 65536) {
        max_fd = 65536;
    }
    for (int fd = 3; fd < max_fd; ++fd) {
        if (fd != error_fd) {
            close(fd);
        }
    }
}

/**
 * @brief 将字符串向量转为以 nullptr 结尾的 char* 数组，供 execve 使用。
 * @param values 字符串列表
 * @return 指针数组（指向原字符串存储）
 */
std::vector<char*> make_exec_array(const std::vector<std::string>& values) {
    std::vector<char*> out;
    out.reserve(values.size() + 1);
    for (const auto& value : values) {
        out.push_back(const_cast<char*>(value.c_str()));
    }
    out.push_back(nullptr);
    return out;
}

/**
 * @brief 等待父进程释放令牌：'C' 表示 cgroup 内存已就绪（跳过 RLIMIT_AS），'R' 表示使用 RLIMIT_AS。
 * @param start_fd 启动管道读端
 * @param error_fd 错误管道
 * @return 收到的令牌字符
 */
char wait_for_parent_release_or_die(int start_fd, int error_fd) {
    char token = 0;
    ssize_t n = read(start_fd, &token, 1);
    close(start_fd);
    if (n != 1) {
        errno = EPIPE;
        report_child_error(error_fd, ChildErrorCode::CgroupFailed);
    }
    return token;
}

/**
 * @brief 子进程主逻辑：等待释放 → 隔离/rootfs → 限制与重定向 → 降权 → seccomp → execve。
 * @param spec 进程规格
 * @param error_fd 错误管道写端
 * @param start_fd 启动管道读端
 * @param in_fd 若 >=0 则作为 stdin（交互 pipe），否则按 spec.stdin_path 打开文件
 * @param out_fd 若 >=0 则作为 stdout
 * @param err_fd 若 >=0 则作为 stderr，否则按 spec.stderr_path
 */
void child_main(const ProcessSpec& spec, int error_fd, int start_fd,
                int in_fd, int out_fd, int err_fd) {
    const char release = wait_for_parent_release_or_die(start_fd, error_fd);
    apply_namespaces_or_die(spec, error_fd);
    apply_rootfs_or_die(spec, error_fd);
    if (!spec.cwd.empty() && chdir(spec.cwd.c_str()) != 0) {
        report_child_error(error_fd, ChildErrorCode::ChdirFailed);
    }
    (void)setpgid(0, 0);
    apply_limits_or_die(spec, error_fd, release == 'C');
    if (in_fd >= 0 && out_fd >= 0) {
        int use_err = err_fd;
        if (use_err < 0) {
            use_err = open_output(spec.stderr_path.empty() ? "/dev/null" : spec.stderr_path);
            if (use_err < 0) report_child_error(error_fd, ChildErrorCode::StdioFailed);
        }
        redirect_fds_or_die(in_fd, out_fd, use_err, error_fd);
        if (in_fd > 2) close(in_fd);
        if (out_fd > 2) close(out_fd);
        if (use_err > 2 && use_err != err_fd) close(use_err);
        if (err_fd > 2) close(err_fd);
    } else {
        redirect_or_die(spec, error_fd);
    }

    if (geteuid() == 0) {
        if (setgid(static_cast<gid_t>(spec.user.gid)) != 0) {
            report_child_error(error_fd, ChildErrorCode::SetUserFailed);
        }
        if (setuid(static_cast<uid_t>(spec.user.uid)) != 0) {
            report_child_error(error_fd, ChildErrorCode::SetUserFailed);
        }
    } else if (static_cast<uid_t>(spec.user.uid) != getuid() ||
               static_cast<gid_t>(spec.user.gid) != getgid()) {
        errno = EPERM;
        report_child_error(error_fd, ChildErrorCode::SetUserFailed);
    }
    apply_process_security_or_die(error_fd);
    close_extra_fds(error_fd);
    if (load_seccomp_profile(spec.seccomp_profile, spec.argv.front()) != 0) {
        report_child_error(error_fd, ChildErrorCode::SeccompFailed);
    }

    auto argv = make_exec_array(spec.argv);
    auto env = make_exec_array(spec.env);
    execve(spec.argv.front().c_str(), argv.data(), env.data());
    report_child_error(error_fd, ChildErrorCode::ExecFailed);
}

/**
 * @brief 返回文件大小；空路径或失败返回 0。
 * @param path 文件路径
 */
int64_t file_size_or_zero(const std::string& path) {
    if (path.empty()) return 0;
    std::error_code ec;
    auto size = std::filesystem::file_size(path, ec);
    return ec ? 0 : static_cast<int64_t>(size);
}

/**
 * @brief 根据信号、退出码、资源用量将结果归类为执行状态。
 * @param result 待填充状态的运行结果
 * @param spec 进程规格（含限制与允许退出码）
 */

}  // namespace spark::runner_detail
