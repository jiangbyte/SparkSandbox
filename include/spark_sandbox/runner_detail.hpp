/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file runner_detail.hpp
 * @brief runner 内部实现：cgroup / 隔离 / 子进程准备，供 process 与 interactive 共用。
 */

#pragma once

#include "spark_sandbox/types.hpp"

#include <cstdint>
#include <filesystem>
#include <fstream>
#include <string>
#include <sys/resource.h>
#include <sys/types.h>
#include <system_error>
#include <vector>

namespace spark::runner_detail {

enum class ChildErrorCode : int {
    None = 0,
    ChdirFailed,
    StdioFailed,
    SetLimitFailed,
    SetUserFailed,
    NamespaceFailed,
    CgroupFailed,
    RootfsFailed,
    SecuritySetupFailed,
    SeccompFailed,
    ExecFailed,
};

struct ChildErrorPacket {
    ChildErrorCode code = ChildErrorCode::None;
    int errno_value = 0;
};

std::string child_error_name(ChildErrorCode code);
void report_child_error(int fd, ChildErrorCode code);

enum class CgroupVersion {
    None,
    V1,
    V2,
};

/** 单次运行对应的 cgroup 作用域；析构时清理并尝试杀掉组内进程。 */
struct CgroupScope {
    CgroupVersion version = CgroupVersion::None;
    std::filesystem::path unified_path;
    std::filesystem::path memory_path;
    std::filesystem::path pids_path;
    bool active = false;

    ~CgroupScope() {
        if (!active) {
            return;
        }
        std::error_code ec;
        if (version == CgroupVersion::V2) {
            std::ofstream kill_file(unified_path / "cgroup.kill");
            if (kill_file) {
                kill_file << "1";
            }
            std::filesystem::remove(unified_path, ec);
        } else if (version == CgroupVersion::V1) {
            std::filesystem::remove(memory_path, ec);
            std::filesystem::remove(pids_path, ec);
        }
    }
};

bool valid_limit(int64_t value);
bool validate_spec(const ProcessSpec& spec, std::string& message);

bool write_file(const std::filesystem::path& path, const std::string& value);
std::string read_file_or_empty(const std::filesystem::path& path);
bool configure_cgroup(CgroupScope& scope, const ProcessSpec& spec, pid_t pid, std::string& message);

int open_input(const std::string& path);
int open_output(const std::string& path);
bool set_limit_resource(int resource, rlim_t value);
void apply_limits_or_die(const ProcessSpec& spec, int error_fd, bool skip_memory_rlimit);
void apply_namespaces_or_die(const ProcessSpec& spec, int error_fd);
void apply_rootfs_or_die(const ProcessSpec& spec, int error_fd);
void redirect_or_die(const ProcessSpec& spec, int error_fd);
void redirect_fds_or_die(int in_fd, int out_fd, int err_fd, int error_fd);
void apply_process_security_or_die(int error_fd);
void close_extra_fds(int error_fd);
std::vector<char*> make_exec_array(const std::vector<std::string>& values);
char wait_for_parent_release_or_die(int start_fd, int error_fd);
void child_main(const ProcessSpec& spec, int error_fd, int start_fd,
                int in_fd = -1, int out_fd = -1, int err_fd = -1);

int64_t file_size_or_zero(const std::string& path);
void classify_result(RunResult& result, const ProcessSpec& spec);

}  // namespace spark::runner_detail
