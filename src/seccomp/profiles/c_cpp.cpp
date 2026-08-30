/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file c_cpp.cpp
 * @brief C/C++ 族 seccomp：默认拒绝 + 白名单系统调用。
 */

#include "spark_sandbox/seccomp/context.hpp"
#include "spark_sandbox/seccomp/layers.hpp"
#include "spark_sandbox/seccomp/registry.hpp"

namespace spark::seccomp {
namespace {

/**
 * @brief 为典型 OJ C/C++ 程序加入基础允许列表。
 *
 * 含内存管理、读写、信号、时钟等；不含网络与进程创建。
 */
void apply_c_cpp_base_allowlist(Context& ctx) {
    static constexpr int kSyscalls[] = {
        SCMP_SYS(access),      SCMP_SYS(arch_prctl),     SCMP_SYS(brk),           SCMP_SYS(clock_gettime),
        // sleep_for / sleep 需要；墙钟与 CPU 限制仍可判定超时
        SCMP_SYS(clock_nanosleep), SCMP_SYS(nanosleep),  SCMP_SYS(close),         SCMP_SYS(exit_group),
        SCMP_SYS(faccessat),   SCMP_SYS(fstat),          SCMP_SYS(futex),         SCMP_SYS(getrandom),
        SCMP_SYS(lseek),       SCMP_SYS(mmap),           SCMP_SYS(mprotect),      SCMP_SYS(munmap),
        SCMP_SYS(newfstatat),  SCMP_SYS(pread64),        SCMP_SYS(prlimit64),     SCMP_SYS(read),
        SCMP_SYS(readlink),    SCMP_SYS(readv),          SCMP_SYS(rseq),          SCMP_SYS(set_robust_list),
        SCMP_SYS(set_tid_address), SCMP_SYS(write),      SCMP_SYS(writev),        SCMP_SYS(rt_sigaction),
        SCMP_SYS(rt_sigprocmask), SCMP_SYS(rt_sigreturn), SCMP_SYS(getpid),       SCMP_SYS(gettid),
        SCMP_SYS(tgkill),
    };
    for (int syscall : kSyscalls) {
        ctx.allow(syscall);
    }
}

/**
 * @brief 构建 C/C++ 配置。
 * @param allow_write_file true 时允许写文件（c_cpp_file_io / SPJ）
 */
int build_c_cpp(const std::string& executable_path, bool allow_write_file) {
    Context ctx(SCMP_ACT_KILL_PROCESS);
    apply_c_cpp_base_allowlist(ctx);
    apply_deny_network(ctx);
    apply_allow_execve_path(ctx, executable_path);
    if (allow_write_file) {
        apply_allow_file_io_open(ctx);
    } else {
        apply_allow_read_only_open(ctx);
    }
    ctx.load();
    return 0;
}

int profile_c_cpp(const std::string& executable_path) {
    return build_c_cpp(executable_path, false);
}

int profile_c_cpp_file_io(const std::string& executable_path) {
    return build_c_cpp(executable_path, true);
}

}  // namespace

void register_c_cpp_profiles() {
    register_profile("c_cpp", profile_c_cpp);
    register_profile("c_cpp_file_io", profile_c_cpp_file_io);
}

}  // namespace spark::seccomp
