/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file runner_classify.cpp
 * @brief RunResult 状态分类。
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
void classify_result(RunResult& result, const ProcessSpec& spec) {
    if (result.error_code.size() > 0) {
        result.status = Status::SecurityViolation;
        return;
    }
    const bool output_too_large =
        spec.limits.output_bytes != kUnlimited &&
        (file_size_or_zero(spec.stdout_path) > spec.limits.output_bytes ||
         file_size_or_zero(spec.stderr_path) > spec.limits.output_bytes);
    if (result.signal == SIGXFSZ || output_too_large) {
        result.status = Status::OutputLimitExceeded;
        result.message = "output limit exceeded";
        return;
    }
    // 墙钟超时杀进程使用 SIGKILL；必须先判 time_limit_exceeded，再判内存/SIGKILL→memory_limit_exceeded。
    if (result.killed_by_wall_time ||
        result.signal == SIGXCPU ||
        (spec.limits.real_time_ms != kUnlimited && result.real_time_ms > spec.limits.real_time_ms) ||
        (spec.limits.cpu_time_ms != kUnlimited && result.cpu_time_ms > spec.limits.cpu_time_ms)) {
        result.status = Status::TimeLimitExceeded;
        result.message = "time limit exceeded";
        return;
    }
    if (spec.limits.memory_bytes != kUnlimited) {
        const int64_t limit = spec.limits.memory_bytes;
        const bool over_limit = result.memory_bytes > limit;
        // OOM / RLIMIT 常在略低于硬上限时杀掉（RSS 粒度）。
        const int64_t near_threshold =
            limit - std::min<int64_t>(limit / 5, 32LL * 1024 * 1024);
        const bool near_limit = result.memory_bytes >= near_threshold;
        const bool memory_signal = result.signal == SIGKILL || result.signal == SIGSEGV ||
                                   result.signal == SIGBUS || result.signal == SIGABRT;
        // cgroup OOM → SIGKILL，即使 ru_maxrss 仍低于限制。
        if (over_limit || result.signal == SIGKILL || (memory_signal && near_limit)) {
            result.status = Status::MemoryLimitExceeded;
            result.message = "memory limit exceeded";
            return;
        }
    }
    if (result.signal != 0) {
        result.status = Status::RuntimeError;
        if (result.signal == SIGSYS) {
            result.message = "illegal system call";
        } else {
            result.message = "terminated by signal " + std::to_string(result.signal);
        }
        return;
    }
    if (result.exit_code != 0) {
        bool exit_ok = false;
        for (int code : spec.exit_codes_ok) {
            if (result.exit_code == code) {
                exit_ok = true;
                break;
            }
        }
        if (!exit_ok) {
            result.status = Status::RuntimeError;
            result.message = "non-zero exit code";
            return;
        }
    }
    result.status = Status::Succeeded;
}


}  // namespace spark::runner_detail
