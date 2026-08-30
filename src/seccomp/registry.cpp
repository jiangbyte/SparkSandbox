/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file registry.cpp
 * @brief seccomp 配置注册表与对外门面 API。
 */

#include "spark_sandbox/seccomp/registry.hpp"

#include <algorithm>
#include <mutex>
#include <unordered_map>

#include "spark_sandbox/seccomp_profiles.hpp"

namespace spark::seccomp {
namespace {

/** @brief 进程内全局：配置名 → 构建函数。 */
std::unordered_map<std::string, ProfileBuilder>& profile_map() {
    static std::unordered_map<std::string, ProfileBuilder> map;
    return map;
}

/** @brief 保证内置配置只注册一次。 */
std::once_flag& register_once() {
    static std::once_flag flag;
    return flag;
}

/** @brief 懒加载注册所有内置语言族配置。 */
void ensure_registered() {
    std::call_once(register_once(), [] { register_builtin_profiles(); });
}

}  // namespace

void register_profile(const std::string& name, ProfileBuilder builder) {
    profile_map()[name] = builder;
}

bool has_profile(const std::string& name) {
    ensure_registered();
    if (name.empty() || name == "none") {
        return true;
    }
    return profile_map().contains(name);
}

std::vector<std::string> profile_names() {
    ensure_registered();
    std::vector<std::string> names;
    names.reserve(profile_map().size() + 1);
    names.push_back("none");
    for (const auto& [name, _] : profile_map()) {
        names.push_back(name);
    }
    std::sort(names.begin(), names.end());
    names.erase(std::unique(names.begin(), names.end()), names.end());
    return names;
}

int load_profile(const std::string& name, const std::string& executable_path) {
    ensure_registered();
    try {
        if (name.empty() || name == "none") {
            return 0;
        }
        const auto it = profile_map().find(name);
        if (it == profile_map().end() || it->second == nullptr) {
            return -1;
        }
        return it->second(executable_path);
    } catch (...) {
        return -1;
    }
}

}  // namespace spark::seccomp

namespace spark {

bool has_seccomp_profile(const std::string& name) {
    return seccomp::has_profile(name);
}

std::vector<std::string> seccomp_profile_names() {
    return seccomp::profile_names();
}

int load_seccomp_profile(const std::string& name, const std::string& executable_path) {
    return seccomp::load_profile(name, executable_path);
}

}  // namespace spark
