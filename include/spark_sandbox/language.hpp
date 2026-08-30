/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file language.hpp
 * @brief 语言命令占位符展开与 PreparedCommand 生成。
 */

#pragma once

#include <filesystem>
#include <string>
#include <unordered_map>
#include <vector>

#include "spark_sandbox/types.hpp"

namespace spark {

/**
 * @brief 已展开 argv/env 后、可直接交给 runner 的命令。
 */
struct PreparedCommand {
    std::vector<std::string> argv;
    std::vector<std::string> env;
    std::string seccomp_profile;
    bool memory_limit_check_only = false;
    Limits limits;
};

/**
 * @brief 将参数列表中的 `{name}` 占位符替换为 vars 中的值。
 */
std::vector<std::string> expand_args(
    const std::vector<std::string>& values,
    const std::unordered_map<std::string, std::string>& vars);

/**
 * @brief 根据 CommandSpec 与回退限制生成 PreparedCommand。
 */
PreparedCommand prepare_command(
    const CommandSpec& spec,
    const Limits& fallback_limits,
    const std::unordered_map<std::string, std::string>& vars);

/**
 * @brief 在 argv 中查找第一个真实存在的可执行路径（用于 seccomp execve 守卫）。
 */
std::string first_existing_executable(const std::vector<std::string>& argv);

}  // namespace spark
