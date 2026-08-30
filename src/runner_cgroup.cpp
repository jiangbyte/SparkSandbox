/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file runner_cgroup.cpp
 * @brief cgroup v1/v2 配置。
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

bool contains_controller(const std::string& controllers, const std::string& controller);
bool write_file(const std::filesystem::path& path, const std::string& value) {
    std::ofstream output(path);
    if (!output) {
        return false;
    }
    output << value;
    return static_cast<bool>(output);
}

/**
 * @brief 读取文件全部内容；失败返回空串。
 * @param path 文件路径
 */
std::string read_file_or_empty(const std::filesystem::path& path) {
    std::ifstream input(path);
    if (!input) {
        return "";
    }
    return std::string(std::istreambuf_iterator<char>(input), std::istreambuf_iterator<char>());
}

/**
 * @brief 在 cgroup v2 基路径上启用指定控制器（写入 subtree_control）。
 * @param base cgroup 基路径
 * @param controller 控制器名（如 memory、pids）
 * @param message 失败原因
 * @return 成功返回 true
 */
bool enable_cgroup_v2_controller(
    const std::filesystem::path& base,
    const std::string& controller,
    std::string& message) {
    const std::string controllers = read_file_or_empty(base / "cgroup.controllers");
    if (!contains_controller(controllers, controller)) {
        message = "cgroup v2 controller not available: " + controller;
        return false;
    }
    const std::string subtree = read_file_or_empty(base / "cgroup.subtree_control");
    if (contains_controller(subtree, controller)) {
        return true;
    }
    if (!write_file(base / "cgroup.subtree_control", "+" + controller)) {
        message = "failed to enable cgroup v2 controller: " + controller + " (" + std::strerror(errno) + ")";
        return false;
    }
    return true;
}

/**
 * @brief 从 /proc/self/mountinfo 检测到的 cgroup 挂载点。
 */
struct CgroupMounts {
    std::string v2_mount;
    std::string memory_mount;
    std::string pids_mount;
};

/**
 * @brief 将逗号/空白分隔的控制器列表拆成字符串向量。
 * @param value 原始列表文本
 */
std::vector<std::string> split_csv(const std::string& value) {
    std::vector<std::string> parts;
    std::string normalized = value;
    for (char& ch : normalized) {
        if (ch == ',') {
            ch = ' ';
        }
    }
    std::stringstream stream(normalized);
    std::string part;
    while (stream >> part) {
        parts.push_back(part);
    }
    return parts;
}

/**
 * @brief 判断控制器列表文本中是否包含指定控制器。
 * @param controllers 列表文本
 * @param controller 目标控制器名
 */
bool contains_controller(const std::string& controllers, const std::string& controller) {
    for (const auto& item : split_csv(controllers)) {
        if (item == controller) {
            return true;
        }
    }
    return false;
}

/**
 * @brief 扫描 mountinfo，定位 cgroup2 与 v1 memory/pids 挂载点。
 * @return 检测到的挂载信息
 */
CgroupMounts detect_cgroup_mounts() {
    CgroupMounts mounts;
    std::ifstream input("/proc/self/mountinfo");
    std::string line;
    while (std::getline(input, line)) {
        const auto sep = line.find(" - ");
        if (sep == std::string::npos) {
            continue;
        }
        std::istringstream left(line.substr(0, sep));
        std::vector<std::string> left_fields;
        std::string field;
        while (left >> field) {
            left_fields.push_back(field);
        }
        if (left_fields.size() < 5) {
            continue;
        }
        std::istringstream right(line.substr(sep + 3));
        std::string fs_type;
        std::string source;
        std::string super_options;
        right >> fs_type >> source >> super_options;
        const std::string mount_point = left_fields[4];
        if (fs_type == "cgroup2" && mounts.v2_mount.empty()) {
            mounts.v2_mount = mount_point;
        } else if (fs_type == "cgroup") {
            if (contains_controller(super_options, "memory") && mounts.memory_mount.empty()) {
                mounts.memory_mount = mount_point;
            }
            if (contains_controller(super_options, "pids") && mounts.pids_mount.empty()) {
                mounts.pids_mount = mount_point;
            }
        }
    }
    return mounts;
}

/**
 * @brief 返回进程内缓存的 cgroup 挂载检测结果（只检测一次）。
 */
const CgroupMounts& cached_cgroup_mounts() {
    static const CgroupMounts mounts = detect_cgroup_mounts();
    return mounts;
}

/**
 * @brief 若配置了自定义基路径则用之，否则用挂载点加 suffix。
 * @param configured 用户配置路径
 * @param mount 默认挂载点
 * @param suffix 默认子目录名
 */
std::filesystem::path configured_or_default_base(
    const std::string& configured,
    const std::string& mount,
    const std::string& suffix) {
    if (!configured.empty()) {
        return configured;
    }
    return std::filesystem::path(mount) / suffix;
}

/**
 * @brief 为指定 pid 创建并配置 cgroup v2（memory.max / pids.max）。
 * @param scope 输出作用域
 * @param spec 进程规格
 * @param pid 子进程 pid
 * @param message 失败原因
 * @return 成功返回 true
 */
bool configure_cgroup_v2(CgroupScope& scope, const ProcessSpec& spec, pid_t pid, std::string& message) {
    std::error_code ec;
    std::filesystem::create_directories(spec.cgroup.base_path, ec);
    if (ec) {
        message = "failed to create cgroup v2 base: " + ec.message();
        return false;
    }
    const auto base = std::filesystem::path(spec.cgroup.base_path);
    if (spec.limits.memory_bytes != kUnlimited &&
        !enable_cgroup_v2_controller(base, "memory", message)) {
        return false;
    }
    if (spec.limits.process_count != kUnlimited &&
        !enable_cgroup_v2_controller(base, "pids", message)) {
        return false;
    }
    scope.unified_path = std::filesystem::path(spec.cgroup.base_path) / std::to_string(pid);
    std::filesystem::create_directory(scope.unified_path, ec);
    if (ec) {
        message = "failed to create cgroup v2: " + ec.message();
        return false;
    }
    scope.version = CgroupVersion::V2;
    scope.active = true;
    if (spec.limits.memory_bytes != kUnlimited &&
        !write_file(scope.unified_path / "memory.max", std::to_string(spec.limits.memory_bytes))) {
        message = "failed to write memory.max";
        return false;
    }
    if (spec.limits.process_count != kUnlimited &&
        !write_file(scope.unified_path / "pids.max", std::to_string(spec.limits.process_count))) {
        message = "failed to write pids.max";
        return false;
    }
    if (!write_file(scope.unified_path / "cgroup.procs", std::to_string(pid))) {
        message = "failed to add process to cgroup";
        return false;
    }
    return true;
}

/**
 * @brief 为指定 pid 创建并配置 cgroup v1 memory / pids 控制器。
 * @param scope 输出作用域
 * @param spec 进程规格
 * @param pid 子进程 pid
 * @param mounts 已检测的挂载点
 * @param message 失败原因
 * @return 成功返回 true
 */
bool configure_cgroup_v1(
    CgroupScope& scope,
    const ProcessSpec& spec,
    pid_t pid,
    const CgroupMounts& mounts,
    std::string& message) {
    if (mounts.memory_mount.empty() && spec.limits.memory_bytes != kUnlimited) {
        message = "cgroup v1 memory controller not mounted";
        return false;
    }
    if (mounts.pids_mount.empty() && spec.limits.process_count != kUnlimited) {
        message = "cgroup v1 pids controller not mounted";
        return false;
    }
    std::error_code ec;
    const std::string name = std::to_string(pid);
    if (spec.limits.memory_bytes != kUnlimited) {
        const auto base = configured_or_default_base(
            spec.cgroup.v1_memory_base_path, mounts.memory_mount, "spark-sandbox");
        std::filesystem::create_directories(base, ec);
        if (ec) {
            message = "failed to create cgroup v1 memory base: " + ec.message();
            return false;
        }
        scope.memory_path = base / name;
        std::filesystem::create_directory(scope.memory_path, ec);
        if (ec) {
            message = "failed to create cgroup v1 memory group: " + ec.message();
            return false;
        }
        if (!write_file(scope.memory_path / "memory.limit_in_bytes", std::to_string(spec.limits.memory_bytes))) {
            message = "failed to write memory.limit_in_bytes";
            return false;
        }
        if (!write_file(scope.memory_path / "cgroup.procs", std::to_string(pid))) {
            message = "failed to add process to memory cgroup";
            return false;
        }
    }
    if (spec.limits.process_count != kUnlimited) {
        const auto base = configured_or_default_base(
            spec.cgroup.v1_pids_base_path, mounts.pids_mount, "spark-sandbox");
        std::filesystem::create_directories(base, ec);
        if (ec) {
            message = "failed to create cgroup v1 pids base: " + ec.message();
            return false;
        }
        scope.pids_path = base / name;
        std::filesystem::create_directory(scope.pids_path, ec);
        if (ec) {
            message = "failed to create cgroup v1 pids group: " + ec.message();
            return false;
        }
        if (!write_file(scope.pids_path / "pids.max", std::to_string(spec.limits.process_count))) {
            message = "failed to write pids.max";
            return false;
        }
        if (!write_file(scope.pids_path / "cgroup.procs", std::to_string(pid))) {
            message = "failed to add process to pids cgroup";
            return false;
        }
    }
    scope.version = CgroupVersion::V1;
    scope.active = true;
    return true;
}

/**
 * @brief 按配置启用 cgroup（v2 / v1 / auto 优先 v2）。
 * @param scope 输出作用域
 * @param spec 进程规格
 * @param pid 子进程 pid
 * @param message 失败原因
 * @return 未启用或配置成功返回 true
 */
bool configure_cgroup(CgroupScope& scope, const ProcessSpec& spec, pid_t pid, std::string& message) {
    if (!spec.cgroup.enabled) {
        return true;
    }
    const auto& mounts = cached_cgroup_mounts();
    if (spec.cgroup.version == "v2") {
        if (mounts.v2_mount.empty()) {
            message = "cgroup v2 not mounted";
            return false;
        }
        return configure_cgroup_v2(scope, spec, pid, message);
    }
    if (spec.cgroup.version == "v1") {
        return configure_cgroup_v1(scope, spec, pid, mounts, message);
    }
    if (!mounts.v2_mount.empty()) {
        return configure_cgroup_v2(scope, spec, pid, message);
    }
    return configure_cgroup_v1(scope, spec, pid, mounts, message);
}

/**
 * @brief 打开标准输入文件；空路径则打开 /dev/null。
 * @param path 输入路径
 * @return 文件描述符，失败为负数
 */

}  // namespace spark::runner_detail
