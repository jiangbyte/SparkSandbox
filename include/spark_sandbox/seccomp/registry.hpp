/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file registry.hpp
 * @brief seccomp 配置名到构建函数的注册表。
 */

#pragma once

#include <string>
#include <vector>

namespace spark::seccomp {

/**
 * @brief 配置构建函数：根据可执行路径安装过滤器，成功返回 0，失败返回非 0。
 */
using ProfileBuilder = int (*)(const std::string& executable_path);

/**
 * @brief 注册一个具名 seccomp 配置。
 * @param name 配置名（如 "c_cpp"、"general"）
 * @param builder 构建函数指针
 */
void register_profile(const std::string& name, ProfileBuilder builder);

/** @brief 注册内置各语言族配置（由 register_all.cpp 实现）。 */
void register_builtin_profiles();

/** @brief 判断配置名是否已知（含 "none"）。 */
bool has_profile(const std::string& name);

/** @brief 返回已排序的配置名列表（含 "none"）。 */
std::vector<std::string> profile_names();

/**
 * @brief 按名称加载并安装 seccomp 过滤器。
 * @param name "none" 或空字符串表示不安装
 * @param executable_path 用于 execve 路径守卫
 * @return 0 成功，非 0 失败
 */
int load_profile(const std::string& name, const std::string& executable_path);

}  // namespace spark::seccomp
