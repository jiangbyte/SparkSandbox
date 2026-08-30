/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file runner_support.cpp
 * @brief 子进程错误码与 ProcessSpec 校验。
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

/**
 * @brief 子进程在 exec 前失败时通过管道上报的错误码。
 */

/**
 * @brief 子进程错误包：错误码与当时的 errno。
 */

/**
 * @brief 将 ChildErrorCode 转为可读错误名字符串。
 * @param code 子进程错误码
 */
std::string child_error_name(ChildErrorCode code) {
    switch (code) {
        case ChildErrorCode::None: return "none";
        case ChildErrorCode::ChdirFailed: return "chdir_failed";
        case ChildErrorCode::StdioFailed: return "stdio_failed";
        case ChildErrorCode::SetLimitFailed: return "setrlimit_failed";
        case ChildErrorCode::SetUserFailed: return "setuid_failed";
        case ChildErrorCode::NamespaceFailed: return "namespace_failed";
        case ChildErrorCode::CgroupFailed: return "cgroup_failed";
        case ChildErrorCode::RootfsFailed: return "rootfs_failed";
        case ChildErrorCode::SecuritySetupFailed: return "security_setup_failed";
        case ChildErrorCode::SeccompFailed: return "seccomp_failed";
        case ChildErrorCode::ExecFailed: return "execve_failed";
    }
    return "child_error";
}

/**
 * @brief 向父进程写入错误包后以退出码 111 结束子进程。
 * @param fd 错误管道写端
 * @param code 错误码
 */
void report_child_error(int fd, ChildErrorCode code) {
    ChildErrorPacket packet{code, errno};
    (void)!write(fd, &packet, sizeof(packet));
    _exit(111);
}

/**
 * @brief 本进程使用的 cgroup 版本。
 */

/**
 * @brief 单次运行对应的 cgroup 作用域；析构时清理并尝试杀掉组内进程。
 */

/**
 * @brief 判断限制值是否合法（正数或无限）。
 * @param value 限制数值
 */
bool valid_limit(int64_t value) {
    return value == kUnlimited || value > 0;
}

/**
 * @brief 校验 ProcessSpec（argv、limits、seccomp）是否可运行。
 * @param spec 进程规格
 * @param message 失败时写入原因
 * @return 合法返回 true
 */
bool validate_spec(const ProcessSpec& spec, std::string& message) {
    if (spec.argv.empty() || spec.argv.front().empty()) {
        message = "argv must not be empty";
        return false;
    }
    if (!valid_limit(spec.limits.cpu_time_ms) || !valid_limit(spec.limits.real_time_ms) ||
        !valid_limit(spec.limits.memory_bytes) || !valid_limit(spec.limits.stack_bytes) ||
        !valid_limit(spec.limits.process_count) || !valid_limit(spec.limits.output_bytes)) {
        message = "limits must be positive or -1";
        return false;
    }
    if (!has_seccomp_profile(spec.seccomp_profile)) {
        message = "unknown seccomp profile: " + spec.seccomp_profile;
        return false;
    }
    return true;
}


/**
 * @brief 将字符串写入指定文件（覆盖）。
 * @param path 目标路径
 * @param value 写入内容
 * @return 成功返回 true
 */

}  // namespace spark::runner_detail
