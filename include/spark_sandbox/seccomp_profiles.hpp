/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file seccomp_profiles.hpp
 * @brief 对外 seccomp API 门面，供 runner / judge / main 调用。
 */

#pragma once

#include <string>
#include <vector>

namespace spark {

/** @brief 判断 seccomp 配置名是否可用（含 none）。 */
bool has_seccomp_profile(const std::string& name);

/** @brief 列出全部已知配置名。 */
std::vector<std::string> seccomp_profile_names();

/**
 * @brief 加载并安装指定 seccomp 配置到当前进程。
 * @return 0 成功，非 0 失败
 */
int load_seccomp_profile(const std::string& name, const std::string& executable_path);

}  // namespace spark
