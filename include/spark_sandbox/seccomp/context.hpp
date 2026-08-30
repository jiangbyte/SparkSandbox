/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file context.hpp
 * @brief libseccomp 过滤器上下文的 RAII 封装。
 */

#pragma once

#include <cerrno>
#include <seccomp.h>
#include <string>

namespace spark::seccomp {

/**
 * @brief 管理 scmp_filter_ctx 生命周期，并提供 allow/kill/deny/load 辅助方法。
 */
class Context {
public:
    /**
     * @brief 创建过滤器。
     * @param default_action 默认动作，如 SCMP_ACT_ALLOW 或 SCMP_ACT_KILL_PROCESS
     */
    explicit Context(uint32_t default_action);

    /** @brief 释放底层 seccomp 上下文。 */
    ~Context();

    Context(const Context&) = delete;
    Context& operator=(const Context&) = delete;

    /** @brief 返回裸 libseccomp 句柄（用于带参数的高级规则）。 */
    scmp_filter_ctx get() const { return ctx_; }

    /** @brief 允许指定系统调用。 */
    void allow(int syscall);

    /** @brief 命中则杀死整个进程组（SCMP_ACT_KILL_PROCESS）。 */
    void kill(int syscall);

    /**
     * @brief 命中则返回指定 errno（默认 EACCES）。
     * @param err 返回给调用方的错误码
     */
    void deny_errno(int syscall, int err = EACCES);

    /** @brief 将过滤器加载进当前进程，失败抛异常。 */
    void load();

private:
    scmp_filter_ctx ctx_ = nullptr;
};

}  // namespace spark::seccomp
