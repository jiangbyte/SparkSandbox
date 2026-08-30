/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file layers.hpp
 * @brief 可组合的 seccomp 基础限制层（与具体语言无关）。
 *
 * 语言 profile 应调用本文件中的 apply_*，再按需补充本语言规则。
 */

#pragma once

#include <string>

#include "spark_sandbox/seccomp/context.hpp"

namespace spark::seccomp {

/** @brief 拒绝网络相关系统调用（返回 EACCES）。 */
void apply_deny_network(Context& ctx);

/**
 * @brief 禁止创建新进程（fork/vfork，可选 clone）。
 * @param deny_clone 为 true 时同时禁止 clone（部分运行时需要线程故应设为 false）
 */
void apply_deny_process_create(Context& ctx, bool deny_clone);

/** @brief 禁止 kill 系统调用。 */
void apply_deny_kill(Context& ctx);

/** @brief 禁止 execveat（若平台支持该系统调用号）。 */
void apply_deny_execveat(Context& ctx);

/**
 * @brief 黑名单风格：仅允许 argv0 等于 executable_path 的 execve，其余杀掉。
 * @note 适用于默认动作为 ALLOW 的过滤器。
 */
void apply_execve_path_guard(Context& ctx, const std::string& executable_path);

/**
 * @brief 黑名单风格：禁止以写或读写模式 open/openat。
 */
void apply_deny_write_open(Context& ctx);

/**
 * @brief 白名单风格：仅当未设置写标志时允许 open/openat。
 * @note 适用于默认动作为 KILL 的过滤器。
 */
void apply_allow_read_only_open(Context& ctx);

/**
 * @brief 允许完整文件读写 open/openat，以及 dup/dup2/dup3。
 */
void apply_allow_file_io_open(Context& ctx);

/**
 * @brief 白名单风格：仅允许路径等于 executable_path 的 execve。
 * @note 适用于默认动作为 KILL 的过滤器。
 */
void apply_allow_execve_path(Context& ctx, const std::string& executable_path);

}  // namespace spark::seccomp
