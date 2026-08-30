/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file runner.cpp
 * @brief 单进程受限执行入口 run_process。
 */

#include "spark_sandbox/runner.hpp"
#include "spark_sandbox/runner_detail.hpp"

#include <chrono>
#include <cerrno>
#include <cstring>
#include <fcntl.h>
#include <signal.h>
#include <algorithm>
#include <thread>
#include <unistd.h>
#include <sys/resource.h>
#include <sys/wait.h>

namespace spark {

using runner_detail::CgroupScope;
using runner_detail::ChildErrorPacket;
using runner_detail::child_error_name;
using runner_detail::child_main;
using runner_detail::classify_result;
using runner_detail::configure_cgroup;
using runner_detail::validate_spec;

RunResult run_process(const ProcessSpec& spec) {
    RunResult result;
    std::string validation_message;
    if (!validate_spec(spec, validation_message)) {
        result.status = Status::InternalError;
        result.error_code = "invalid_process_spec";
        result.message = validation_message;
        return result;
    }

    int error_pipe[2];
    if (pipe2(error_pipe, O_CLOEXEC) != 0) {
        result.status = Status::SecurityViolation;
        result.error_code = "pipe_failed";
        result.message = std::strerror(errno);
        return result;
    }
    int start_pipe[2];
    if (pipe2(start_pipe, O_CLOEXEC) != 0) {
        close(error_pipe[0]);
        close(error_pipe[1]);
        result.status = Status::SecurityViolation;
        result.error_code = "pipe_failed";
        result.message = std::strerror(errno);
        return result;
    }

    const auto started = std::chrono::steady_clock::now();
    pid_t pid = fork();
    if (pid < 0) {
        close(error_pipe[0]);
        close(error_pipe[1]);
        close(start_pipe[0]);
        close(start_pipe[1]);
        result.status = Status::SecurityViolation;
        result.error_code = "fork_failed";
        result.message = std::strerror(errno);
        return result;
    }
    if (pid == 0) {
        close(error_pipe[0]);
        close(start_pipe[1]);
        child_main(spec, error_pipe[1], start_pipe[0]);
    }

    close(error_pipe[1]);
    close(start_pipe[0]);

    CgroupScope cgroup_scope;
    std::string cgroup_message;
    if (!configure_cgroup(cgroup_scope, spec, pid, cgroup_message)) {
        result.status = Status::SecurityViolation;
        result.error_code = "cgroup_failed";
        result.message = cgroup_message;
        (void)kill(pid, SIGKILL);
        close(start_pipe[1]);
        close(error_pipe[0]);
        return result;
    }
    // 'C'：cgroup 内存控制器已激活 — 子进程跳过 RLIMIT_AS。
    const bool cgroup_memory =
        cgroup_scope.active && spec.limits.memory_bytes != kUnlimited;
    char release = cgroup_memory ? 'C' : 'R';
    if (write(start_pipe[1], &release, 1) != 1) {
        result.status = Status::SecurityViolation;
        result.error_code = "child_release_failed";
        result.message = std::strerror(errno);
        (void)kill(pid, SIGKILL);
        close(start_pipe[1]);
        close(error_pipe[0]);
        return result;
    }
    close(start_pipe[1]);

    ChildErrorPacket packet;
    ssize_t child_error_size = read(error_pipe[0], &packet, sizeof(packet));
    close(error_pipe[0]);
    if (child_error_size == static_cast<ssize_t>(sizeof(packet))) {
        result.error_code = child_error_name(packet.code);
        result.message = std::strerror(packet.errno_value);
    }

    int status = 0;
    struct rusage usage {};
    bool waited = false;
    while (!waited) {
        pid_t wait_result = wait4(pid, &status, WNOHANG, &usage);
        if (wait_result == pid) {
            waited = true;
            break;
        }
        if (wait_result < 0) {
            result.status = Status::SecurityViolation;
            result.error_code = "wait_failed";
            result.message = std::strerror(errno);
            (void)kill(pid, SIGKILL);
            return result;
        }
        if (spec.limits.real_time_ms != kUnlimited) {
            auto elapsed = std::chrono::duration_cast<std::chrono::milliseconds>(
                               std::chrono::steady_clock::now() - started)
                               .count();
            if (elapsed > spec.limits.real_time_ms) {
                result.killed_by_wall_time = true;
                (void)kill(-pid, SIGKILL);
                (void)kill(pid, SIGKILL);
            }
            auto remaining = spec.limits.real_time_ms - elapsed;
            auto sleep_ms = std::clamp<long long>(remaining / 16, 1, 10);
            std::this_thread::sleep_for(std::chrono::milliseconds(sleep_ms));
        } else {
            std::this_thread::sleep_for(std::chrono::milliseconds(10));
        }
    }

    const auto ended = std::chrono::steady_clock::now();
    result.real_time_ms = static_cast<int>(
        std::chrono::duration_cast<std::chrono::milliseconds>(ended - started).count());
    result.cpu_time_ms = static_cast<int>(
        usage.ru_utime.tv_sec * 1000 + usage.ru_utime.tv_usec / 1000 +
        usage.ru_stime.tv_sec * 1000 + usage.ru_stime.tv_usec / 1000);
    result.memory_bytes = static_cast<int64_t>(usage.ru_maxrss) * 1024;
    if (WIFSIGNALED(status)) {
        result.signal = WTERMSIG(status);
    }
    if (WIFEXITED(status)) {
        result.exit_code = WEXITSTATUS(status);
    }
    (void)kill(-pid, SIGKILL);

    classify_result(result, spec);
    return result;
}


}  // namespace spark
