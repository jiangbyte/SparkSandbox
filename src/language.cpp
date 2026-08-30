/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file language.cpp
 * @brief 语言命令模板展开：变量替换、默认环境变量与 PreparedCommand 组装。
 */

#include "spark_sandbox/language.hpp"

#include <cstdlib>
#include <filesystem>
#include <sstream>
#include <stdexcept>

namespace spark {
namespace {

/**
 * @brief 将字符串中所有 from 子串替换为 to。
 * @param value 待处理字符串（按值传入以便原地修改）
 * @param from 被替换片段
 * @param to 替换后内容
 * @return 替换完成的新字符串
 */
std::string replace_all(std::string value, const std::string& from, const std::string& to) {
    std::size_t pos = 0;
    while ((pos = value.find(from, pos)) != std::string::npos) {
        value.replace(pos, from.size(), to);
        pos += to.size();
    }
    return value;
}

/**
 * @brief 构造子进程默认环境（LANG/LC_ALL，以及继承或回退的 PATH）。
 * @return 形如 "KEY=VALUE" 的环境变量列表
 */
std::vector<std::string> default_env() {
    std::vector<std::string> env = {
        "LANG=C.UTF-8",
        "LC_ALL=C.UTF-8",
    };
    if (const char* path = std::getenv("PATH")) {
        env.emplace_back(std::string("PATH=") + path);
    } else {
        env.emplace_back("PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin");
    }
    return env;
}

}  // namespace

/**
 * @brief 对参数/环境列表中的 `{key}` 占位符按 vars 做展开。
 * @param values 原始字符串列表
 * @param vars 变量名到替换值的映射
 * @return 展开后的字符串列表
 */
std::vector<std::string> expand_args(
    const std::vector<std::string>& values,
    const std::unordered_map<std::string, std::string>& vars) {
    std::vector<std::string> expanded;
    expanded.reserve(values.size());
    for (std::string value : values) {
        for (const auto& [key, replacement] : vars) {
            value = replace_all(std::move(value), "{" + key + "}", replacement);
        }
        expanded.push_back(std::move(value));
    }
    return expanded;
}

/**
 * @brief 根据 CommandSpec 与回退限制组装可执行的 PreparedCommand。
 * @param spec 语言配置中的编译/运行命令规格
 * @param fallback_limits 当 spec.limits 某项为无限时使用的回退限制
 * @param vars 占位符变量表
 * @return 展开 argv/env、补全 seccomp 与 limits 后的命令
 */
PreparedCommand prepare_command(
    const CommandSpec& spec,
    const Limits& fallback_limits,
    const std::unordered_map<std::string, std::string>& vars) {
    PreparedCommand command;
    command.argv = expand_args(spec.argv, vars);
    command.env = default_env();
    auto extra_env = expand_args(spec.env, vars);
    command.env.insert(command.env.end(), extra_env.begin(), extra_env.end());
    command.seccomp_profile = spec.seccomp_profile.empty() ? "none" : spec.seccomp_profile;
    command.memory_limit_check_only = spec.memory_limit_check_only;
    command.limits = spec.limits;

    if (command.limits.cpu_time_ms == kUnlimited) command.limits.cpu_time_ms = fallback_limits.cpu_time_ms;
    if (command.limits.real_time_ms == kUnlimited) command.limits.real_time_ms = fallback_limits.real_time_ms;
    if (command.limits.memory_bytes == kUnlimited) command.limits.memory_bytes = fallback_limits.memory_bytes;
    if (command.limits.stack_bytes == kUnlimited) command.limits.stack_bytes = fallback_limits.stack_bytes;
    if (command.limits.process_count == kUnlimited) command.limits.process_count = fallback_limits.process_count;
    if (command.limits.output_bytes == kUnlimited) command.limits.output_bytes = fallback_limits.output_bytes;
    return command;
}

/**
 * @brief 在 PATH 或绝对/相对路径中查找 argv[0] 对应的可执行文件。
 * @param argv 命令参数列表（取首元素为程序名）
 * @return 找到则返回路径字符串，否则返回空串
 */
std::string first_existing_executable(const std::vector<std::string>& argv) {
    if (argv.empty()) {
        return "";
    }
    const std::filesystem::path direct(argv.front());
    if (direct.is_absolute() || argv.front().find('/') != std::string::npos) {
        return std::filesystem::exists(direct) ? argv.front() : "";
    }
    const char* path_env = std::getenv("PATH");
    if (!path_env) {
        return "";
    }
    std::stringstream stream(path_env);
    std::string dir;
    while (std::getline(stream, dir, ':')) {
        std::filesystem::path candidate = std::filesystem::path(dir) / argv.front();
        if (std::filesystem::exists(candidate)) {
            return candidate.string();
        }
    }
    return "";
}

}  // namespace spark
