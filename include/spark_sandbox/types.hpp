/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file types.hpp
 * @brief 引擎核心数据类型：状态码、资源限制、隔离配置、执行请求与结果。
 */

#pragma once

#include <cstdint>
#include <optional>
#include <string>
#include <unordered_map>
#include <vector>

namespace spark {

/** 表示“不限制”的哨兵值（时间 / 内存 / 进程数等）。 */
constexpr int kUnlimited = -1;

/**
 * @brief 单次编译或运行结束后的执行状态。
 *
 * Succeeded：进程正常结束；CompileFailed：编译失败；RuntimeError：运行期异常退出；
 * TimeLimitExceeded：超时；MemoryLimitExceeded：超内存；OutputLimitExceeded：输出超限；
 * SecurityViolation：安全策略拦截；InternalError：沙箱内部错误。
 */
enum class Status {
    Succeeded,
    CompileFailed,
    RuntimeError,
    TimeLimitExceeded,
    MemoryLimitExceeded,
    OutputLimitExceeded,
    SecurityViolation,
    InternalError,
};

/** @brief 当前所处阶段：未开始 / 编译 / 运行。 */
enum class Stage {
    None,
    Compile,
    Run,
};

/** @brief 进程资源限制（CPU、墙钟、内存、栈、进程数、输出大小）。 */
struct Limits {
    int cpu_time_ms = kUnlimited;       /**< CPU 时间上限（毫秒） */
    int real_time_ms = kUnlimited;      /**< 墙钟时间上限（毫秒） */
    int64_t memory_bytes = kUnlimited;  /**< 地址空间 / 内存上限（字节） */
    int64_t stack_bytes = 128LL * 1024 * 1024; /**< 栈上限（字节） */
    int process_count = kUnlimited;     /**< 允许的进程数 */
    int64_t output_bytes = kUnlimited;  /**< stdout/stderr 输出上限（字节） */
};

/** @brief 子进程降权后的 uid/gid（默认 nobody）。 */
struct RunUser {
    int uid = 65534;
    int gid = 65534;
};

/** @brief 隔离根文件系统中的一条绑定挂载。 */
struct BindMount {
    std::string source;   /**< 宿主机路径 */
    std::string target;   /**< 容器内目标路径 */
    bool read_only = true;
    bool recursive = true;
};

/**
 * @brief Linux namespace / rootfs 隔离选项。
 *
 * 生产环境建议开启 enable_namespaces，并配合 cgroup。
 */
struct IsolationConfig {
    bool enable_namespaces = false; /**< 是否启用 mount 等命名空间 */
    bool isolate_network = true;    /**< 隔离网络命名空间 */
    bool isolate_ipc = true;        /**< 隔离 IPC */
    bool isolate_uts = true;        /**< 隔离 hostname */
    bool private_mounts = true;     /**< 私有挂载传播 */
    std::string rootfs_path;        /**< 可选最小 rootfs 路径 */
    bool use_pivot_root = true;     /**< true=pivot_root，false=chroot */
    bool bind_workspace = true;     /**< 是否把工作目录绑进 rootfs */
    std::vector<BindMount> bind_mounts;
};

/** @brief cgroup 内存 / 进程数限制配置。 */
struct CgroupConfig {
    bool enabled = false;
    std::string version = "auto"; /**< "auto" | "v1" | "v2" */
    std::string base_path = "/sys/fs/cgroup/spark-sandbox";
    std::string v1_memory_base_path;
    std::string v1_pids_base_path;
};

/** @brief 一次受控进程执行的完整规格。 */
struct ProcessSpec {
    std::vector<std::string> argv;
    std::vector<std::string> env;
    std::string cwd;
    std::string stdin_path;
    std::string stdout_path;
    std::string stderr_path;
    Limits limits;
    RunUser user;
    IsolationConfig isolation;
    CgroupConfig cgroup;
    std::string seccomp_profile = "none"; /**< seccomp 配置名，见 seccomp 模块 */
    bool memory_limit_check_only = false; /**< 为 true 时不设 RLIMIT_AS，仅事后计量 */
    std::vector<int> exit_codes_ok;       /**< 除 0 外仍视为成功的退出码 */
};

/** @brief 单次进程执行的计量与分类结果。 */
struct RunResult {
    Status status = Status::Succeeded;
    Stage stage = Stage::None;
    int cpu_time_ms = 0;
    int real_time_ms = 0;
    int64_t memory_bytes = 0;
    int signal = 0;
    int exit_code = 0;
    std::string error_code;
    std::string message;
    bool killed_by_wall_time = false; /**< 是否因墙钟超时被强杀 */
};

/** @brief 语言规格中的编译或运行命令描述。 */
struct CommandSpec {
    std::vector<std::string> argv;
    std::vector<std::string> env;
    Limits limits;
    std::string seccomp_profile = "none";
    bool memory_limit_check_only = false;
    std::string output_name;
};

/** @brief 一门编程语言的源文件名、可执行名与编译/运行命令。 */
struct LanguageSpec {
    std::string id;
    std::string source_filename;
    std::string exe_filename;
    std::optional<CommandSpec> compile;
    CommandSpec run;
};

/** @brief 引擎侧一次执行请求（工作区、源码、stdio、限制与隔离）。 */
struct JudgeRequest {
    std::string language;
    std::string workspace;
    std::unordered_map<std::string, std::string> source_files;
    std::unordered_map<std::string, std::string> extra_files;
    std::unordered_map<std::string, std::string> variables;
    std::string stdin_path;
    std::string stdout_path;
    std::string stderr_path;
    Limits limits;
    RunUser user;
    IsolationConfig isolation;
    CgroupConfig cgroup;
    bool allow_file_io = false;
    std::vector<int> exit_codes_ok;
};

/** @brief 一次执行的总结果，含编译与运行两阶段明细。 */
struct JudgeResult {
    Status status = Status::Succeeded;
    Stage stage = Stage::None;
    RunResult compile_result;
    RunResult run_result;
    std::string stdout_path;
    std::string stderr_path;
    std::string compiler_output;
    std::string message;
};

/** @brief 交互运行：用户程序与交互器双向 pipe 的结果。 */
struct InteractiveResult {
    RunResult user_result;
    RunResult interactor_result;
};

/** @brief 将 Status 转为字符串（如 "succeeded"）。 */
std::string to_string(Status status);

/** @brief 将 Stage 转为字符串（如 "compile"）。 */
std::string to_string(Stage stage);

/** @brief 从字符串解析 Status，非法值按实现约定处理。 */
Status status_from_string(const std::string& value);

}  // namespace spark
