/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file layers.cpp
 * @brief 通用 seccomp 基础限制层的实现。
 */

#include "spark_sandbox/seccomp/layers.hpp"

#include <cerrno>
#include <fcntl.h>
#include <stdexcept>

namespace spark::seccomp {

void apply_deny_network(Context& ctx) {
    // 常见套接字相关系统调用一律拒绝
    static constexpr int kSyscalls[] = {
        SCMP_SYS(socket),      SCMP_SYS(socketpair), SCMP_SYS(connect),   SCMP_SYS(accept),
        SCMP_SYS(accept4),     SCMP_SYS(bind),       SCMP_SYS(listen),    SCMP_SYS(sendto),
        SCMP_SYS(recvfrom),    SCMP_SYS(sendmsg),    SCMP_SYS(recvmsg),   SCMP_SYS(sendmmsg),
        SCMP_SYS(recvmmsg),    SCMP_SYS(getsockname),SCMP_SYS(getpeername),
        SCMP_SYS(setsockopt),  SCMP_SYS(getsockopt), SCMP_SYS(shutdown),
    };
    for (int syscall : kSyscalls) {
        ctx.deny_errno(syscall, EACCES);
    }
}

void apply_deny_process_create(Context& ctx, bool deny_clone) {
    ctx.kill(SCMP_SYS(fork));
    ctx.kill(SCMP_SYS(vfork));
    if (deny_clone) {
        ctx.kill(SCMP_SYS(clone));
    }
}

void apply_deny_kill(Context& ctx) {
    ctx.kill(SCMP_SYS(kill));
}

void apply_deny_execveat(Context& ctx) {
#ifdef __NR_execveat
    ctx.kill(SCMP_SYS(execveat));
#else
    (void)ctx;
#endif
}

void apply_execve_path_guard(Context& ctx, const std::string& executable_path) {
    // 默认允许其它调用；若 execve 路径不是指定程序则杀掉
    if (seccomp_rule_add(
            ctx.get(),
            SCMP_ACT_KILL_PROCESS,
            SCMP_SYS(execve),
            1,
            SCMP_A0(SCMP_CMP_NE, reinterpret_cast<scmp_datum_t>(executable_path.c_str()))) != 0) {
        throw std::runtime_error("failed to add execve guard");
    }
}

void apply_deny_write_open(Context& ctx) {
    // 禁止写 / 读写打开文件
    if (seccomp_rule_add(
            ctx.get(),
            SCMP_ACT_KILL_PROCESS,
            SCMP_SYS(open),
            1,
            SCMP_CMP(1, SCMP_CMP_MASKED_EQ, O_WRONLY, O_WRONLY)) != 0) {
        throw std::runtime_error("failed to add open write guard");
    }
    if (seccomp_rule_add(
            ctx.get(),
            SCMP_ACT_KILL_PROCESS,
            SCMP_SYS(open),
            1,
            SCMP_CMP(1, SCMP_CMP_MASKED_EQ, O_RDWR, O_RDWR)) != 0) {
        throw std::runtime_error("failed to add open readwrite guard");
    }
    if (seccomp_rule_add(
            ctx.get(),
            SCMP_ACT_KILL_PROCESS,
            SCMP_SYS(openat),
            1,
            SCMP_CMP(2, SCMP_CMP_MASKED_EQ, O_WRONLY, O_WRONLY)) != 0) {
        throw std::runtime_error("failed to add openat write guard");
    }
    if (seccomp_rule_add(
            ctx.get(),
            SCMP_ACT_KILL_PROCESS,
            SCMP_SYS(openat),
            1,
            SCMP_CMP(2, SCMP_CMP_MASKED_EQ, O_RDWR, O_RDWR)) != 0) {
        throw std::runtime_error("failed to add openat readwrite guard");
    }
}

void apply_allow_read_only_open(Context& ctx) {
    // 仅当未带写标志时允许 open/openat
    if (seccomp_rule_add(
            ctx.get(),
            SCMP_ACT_ALLOW,
            SCMP_SYS(open),
            1,
            SCMP_CMP(1, SCMP_CMP_MASKED_EQ, O_WRONLY | O_RDWR, 0)) != 0) {
        throw std::runtime_error("failed to add open rule");
    }
    if (seccomp_rule_add(
            ctx.get(),
            SCMP_ACT_ALLOW,
            SCMP_SYS(openat),
            1,
            SCMP_CMP(2, SCMP_CMP_MASKED_EQ, O_WRONLY | O_RDWR, 0)) != 0) {
        throw std::runtime_error("failed to add openat rule");
    }
}

void apply_allow_file_io_open(Context& ctx) {
    ctx.allow(SCMP_SYS(open));
    ctx.allow(SCMP_SYS(openat));
    ctx.allow(SCMP_SYS(dup));
    ctx.allow(SCMP_SYS(dup2));
    ctx.allow(SCMP_SYS(dup3));
}

void apply_allow_execve_path(Context& ctx, const std::string& executable_path) {
    if (seccomp_rule_add(
            ctx.get(),
            SCMP_ACT_ALLOW,
            SCMP_SYS(execve),
            1,
            SCMP_A0(SCMP_CMP_EQ, reinterpret_cast<scmp_datum_t>(executable_path.c_str()))) != 0) {
        throw std::runtime_error("failed to add execve rule");
    }
}

}  // namespace spark::seccomp
