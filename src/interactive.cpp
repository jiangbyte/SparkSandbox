/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file interactive.cpp
 * @brief 用户程序与交互器双向 pipe 执行。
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
using runner_detail::open_output;
using runner_detail::validate_spec;

namespace {

struct ChildLaunch {
    pid_t pid = -1;
    int error_read = -1;
    int start_write = -1;
    CgroupScope cgroup;
};

bool launch_piped_child(
    const ProcessSpec& spec,
    int in_fd,
    int out_fd,
    int err_fd,
    ChildLaunch& out,
    RunResult& fail_result) {
    int error_pipe[2];
    int start_pipe[2];
    if (pipe2(error_pipe, O_CLOEXEC) != 0 || pipe2(start_pipe, O_CLOEXEC) != 0) {
        fail_result.status = Status::SecurityViolation;
        fail_result.error_code = "pipe_failed";
        fail_result.message = std::strerror(errno);
        return false;
    }
    pid_t pid = fork();
    if (pid < 0) {
        close(error_pipe[0]);
        close(error_pipe[1]);
        close(start_pipe[0]);
        close(start_pipe[1]);
        fail_result.status = Status::SecurityViolation;
        fail_result.error_code = "fork_failed";
        fail_result.message = std::strerror(errno);
        return false;
    }
    if (pid == 0) {
        close(error_pipe[0]);
        close(start_pipe[1]);
        // 子进程保留 in/out/err；父进程稍后关闭其对端
        child_main(spec, error_pipe[1], start_pipe[0], in_fd, out_fd, err_fd);
    }
    close(error_pipe[1]);
    close(start_pipe[0]);
    out.pid = pid;
    out.error_read = error_pipe[0];
    out.start_write = start_pipe[1];
    return true;
}

void fill_from_wait(RunResult& result, int status, const struct rusage& usage,
                    std::chrono::steady_clock::time_point started) {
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
}

}  // namespace

InteractiveResult run_interactive(ProcessSpec user, ProcessSpec interactor) {
    InteractiveResult out;
    out.user_result.stage = Stage::Run;
    out.interactor_result.stage = Stage::Run;

    std::string msg;
    if (!validate_spec(user, msg)) {
        out.user_result.status = Status::InternalError;
        out.user_result.error_code = "invalid_process_spec";
        out.user_result.message = msg;
        out.interactor_result = out.user_result;
        return out;
    }
    if (!validate_spec(interactor, msg)) {
        out.interactor_result.status = Status::InternalError;
        out.interactor_result.error_code = "invalid_process_spec";
        out.interactor_result.message = msg;
        out.user_result = out.interactor_result;
        return out;
    }

    // 交互：user stdout → interactor stdin；interactor stdout → user stdin
    int to_interactor[2];
    int to_user[2];
    if (pipe2(to_interactor, O_CLOEXEC) != 0 || pipe2(to_user, O_CLOEXEC) != 0) {
        out.user_result.status = Status::SecurityViolation;
        out.user_result.error_code = "pipe_failed";
        out.user_result.message = std::strerror(errno);
        out.interactor_result = out.user_result;
        return out;
    }

    int user_err = open_output(user.stderr_path.empty() ? "/dev/null" : user.stderr_path);
    int inter_err = open_output(interactor.stderr_path.empty() ? "/dev/null" : interactor.stderr_path);
    if (user_err < 0 || inter_err < 0) {
        if (user_err >= 0) close(user_err);
        if (inter_err >= 0) close(inter_err);
        close(to_interactor[0]);
        close(to_interactor[1]);
        close(to_user[0]);
        close(to_user[1]);
        out.user_result.status = Status::SecurityViolation;
        out.user_result.error_code = "stdio_failed";
        out.user_result.message = "failed to open stderr files";
        out.interactor_result = out.user_result;
        return out;
    }

    const auto started = std::chrono::steady_clock::now();
    ChildLaunch user_launch;
    ChildLaunch inter_launch;

    // user: stdin=to_user[0], stdout=to_interactor[1]
    if (!launch_piped_child(user, to_user[0], to_interactor[1], user_err, user_launch, out.user_result)) {
        close(to_interactor[0]);
        close(to_interactor[1]);
        close(to_user[0]);
        close(to_user[1]);
        close(user_err);
        close(inter_err);
        out.interactor_result = out.user_result;
        return out;
    }
    // interactor: stdin=to_interactor[0], stdout=to_user[1]
    if (!launch_piped_child(interactor, to_interactor[0], to_user[1], inter_err, inter_launch,
                            out.interactor_result)) {
        (void)kill(user_launch.pid, SIGKILL);
        close(user_launch.error_read);
        close(user_launch.start_write);
        close(to_interactor[0]);
        close(to_interactor[1]);
        close(to_user[0]);
        close(to_user[1]);
        close(user_err);
        close(inter_err);
        out.user_result = out.interactor_result;
        return out;
    }

    // 父进程关闭全部 pipe 端与 stderr fd（子进程已 dup）
    close(to_interactor[0]);
    close(to_interactor[1]);
    close(to_user[0]);
    close(to_user[1]);
    close(user_err);
    close(inter_err);

    std::string cgroup_message;
    if (!configure_cgroup(user_launch.cgroup, user, user_launch.pid, cgroup_message)) {
        out.user_result.status = Status::SecurityViolation;
        out.user_result.error_code = "cgroup_failed";
        out.user_result.message = cgroup_message;
        (void)kill(user_launch.pid, SIGKILL);
        (void)kill(inter_launch.pid, SIGKILL);
        close(user_launch.start_write);
        close(inter_launch.start_write);
        close(user_launch.error_read);
        close(inter_launch.error_read);
        out.interactor_result = out.user_result;
        return out;
    }
    if (!configure_cgroup(inter_launch.cgroup, interactor, inter_launch.pid, cgroup_message)) {
        out.interactor_result.status = Status::SecurityViolation;
        out.interactor_result.error_code = "cgroup_failed";
        out.interactor_result.message = cgroup_message;
        (void)kill(user_launch.pid, SIGKILL);
        (void)kill(inter_launch.pid, SIGKILL);
        close(user_launch.start_write);
        close(inter_launch.start_write);
        close(user_launch.error_read);
        close(inter_launch.error_read);
        out.user_result = out.interactor_result;
        return out;
    }

    const bool user_cg =
        user_launch.cgroup.active && user.limits.memory_bytes != kUnlimited;
    const bool inter_cg =
        inter_launch.cgroup.active && interactor.limits.memory_bytes != kUnlimited;
    char user_tok = user_cg ? 'C' : 'R';
    char inter_tok = inter_cg ? 'C' : 'R';
    if (write(user_launch.start_write, &user_tok, 1) != 1 ||
        write(inter_launch.start_write, &inter_tok, 1) != 1) {
        out.user_result.status = Status::SecurityViolation;
        out.user_result.error_code = "child_release_failed";
        out.user_result.message = std::strerror(errno);
        (void)kill(user_launch.pid, SIGKILL);
        (void)kill(inter_launch.pid, SIGKILL);
        close(user_launch.start_write);
        close(inter_launch.start_write);
        close(user_launch.error_read);
        close(inter_launch.error_read);
        out.interactor_result = out.user_result;
        return out;
    }
    close(user_launch.start_write);
    close(inter_launch.start_write);

    ChildErrorPacket user_packet{};
    ChildErrorPacket inter_packet{};
    ssize_t user_err_n = read(user_launch.error_read, &user_packet, sizeof(user_packet));
    ssize_t inter_err_n = read(inter_launch.error_read, &inter_packet, sizeof(inter_packet));
    close(user_launch.error_read);
    close(inter_launch.error_read);
    if (user_err_n == static_cast<ssize_t>(sizeof(user_packet))) {
        out.user_result.error_code = child_error_name(user_packet.code);
        out.user_result.message = std::strerror(user_packet.errno_value);
    }
    if (inter_err_n == static_cast<ssize_t>(sizeof(inter_packet))) {
        out.interactor_result.error_code = child_error_name(inter_packet.code);
        out.interactor_result.message = std::strerror(inter_packet.errno_value);
    }

    int wall_ms = kUnlimited;
    if (user.limits.real_time_ms != kUnlimited && interactor.limits.real_time_ms != kUnlimited) {
        wall_ms = std::max(user.limits.real_time_ms, interactor.limits.real_time_ms);
    } else if (user.limits.real_time_ms != kUnlimited) {
        wall_ms = user.limits.real_time_ms;
    } else if (interactor.limits.real_time_ms != kUnlimited) {
        wall_ms = interactor.limits.real_time_ms;
    }

    bool user_done = false;
    bool inter_done = false;
    int user_status = 0;
    int inter_status = 0;
    struct rusage user_usage {};
    struct rusage inter_usage {};
    bool killed_wall = false;

    while (!user_done || !inter_done) {
        if (!user_done) {
            pid_t wr = wait4(user_launch.pid, &user_status, WNOHANG, &user_usage);
            if (wr == user_launch.pid) user_done = true;
            if (wr < 0 && errno != EINTR) {
                out.user_result.status = Status::SecurityViolation;
                out.user_result.error_code = "wait_failed";
                out.user_result.message = std::strerror(errno);
                (void)kill(-user_launch.pid, SIGKILL);
                (void)kill(-inter_launch.pid, SIGKILL);
                break;
            }
        }
        if (!inter_done) {
            pid_t wr = wait4(inter_launch.pid, &inter_status, WNOHANG, &inter_usage);
            if (wr == inter_launch.pid) inter_done = true;
            if (wr < 0 && errno != EINTR) {
                out.interactor_result.status = Status::SecurityViolation;
                out.interactor_result.error_code = "wait_failed";
                out.interactor_result.message = std::strerror(errno);
                (void)kill(-user_launch.pid, SIGKILL);
                (void)kill(-inter_launch.pid, SIGKILL);
                break;
            }
        }
        if (user_done && inter_done) break;

        if (wall_ms != kUnlimited) {
            auto elapsed = std::chrono::duration_cast<std::chrono::milliseconds>(
                               std::chrono::steady_clock::now() - started)
                               .count();
            if (elapsed > wall_ms) {
                killed_wall = true;
                (void)kill(-user_launch.pid, SIGKILL);
                (void)kill(-inter_launch.pid, SIGKILL);
                (void)kill(user_launch.pid, SIGKILL);
                (void)kill(inter_launch.pid, SIGKILL);
            }
            auto remaining = wall_ms - elapsed;
            auto sleep_ms = std::clamp<long long>(remaining / 16, 1, 10);
            std::this_thread::sleep_for(std::chrono::milliseconds(sleep_ms));
        } else {
            std::this_thread::sleep_for(std::chrono::milliseconds(10));
        }
    }

    // 确保收尸
    if (!user_done) {
        (void)wait4(user_launch.pid, &user_status, 0, &user_usage);
        user_done = true;
    }
    if (!inter_done) {
        (void)wait4(inter_launch.pid, &inter_status, 0, &inter_usage);
        inter_done = true;
    }

    fill_from_wait(out.user_result, user_status, user_usage, started);
    fill_from_wait(out.interactor_result, inter_status, inter_usage, started);
    out.user_result.killed_by_wall_time = killed_wall;
    out.interactor_result.killed_by_wall_time = killed_wall;
    (void)kill(-user_launch.pid, SIGKILL);
    (void)kill(-inter_launch.pid, SIGKILL);

    // 交互模式下 stdout 走 pipe，不按文件大小判 OLE；清空 stdout_path 以免误判
    ProcessSpec user_cls = user;
    ProcessSpec inter_cls = interactor;
    user_cls.stdout_path.clear();
    user_cls.stdin_path.clear();
    inter_cls.stdout_path.clear();
    inter_cls.stdin_path.clear();
    classify_result(out.user_result, user_cls);
    classify_result(out.interactor_result, inter_cls);
    return out;
}


}  // namespace spark
