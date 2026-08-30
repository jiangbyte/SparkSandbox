/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file judge.cpp
 * @brief 执行编排：准备工作区、编译与运行子进程，并汇总 JudgeResult。
 */

#include "spark_sandbox/judge.hpp"

#include <cerrno>
#include <cstring>
#include <filesystem>
#include <fstream>
#include <stdexcept>
#include <sys/stat.h>
#include <unistd.h>

#include "spark_sandbox/json_io.hpp"
#include "spark_sandbox/language.hpp"
#include "spark_sandbox/runner.hpp"
#include "spark_sandbox/seccomp_profiles.hpp"

namespace spark {
namespace {

/**
 * @brief 创建或复用执行工作目录；空路径时用 mkdtemp 生成临时目录。
 * @param requested 请求中指定的工作区路径，可为空
 * @return 工作区绝对/规范化路径
 */
std::filesystem::path make_workspace(const std::string& requested) {
    if (!requested.empty()) {
        std::filesystem::create_directories(requested);
        return requested;
    }
    std::string pattern = "/tmp/spark-sandbox-XXXXXX";
    std::vector<char> buffer(pattern.begin(), pattern.end());
    buffer.push_back('\0');
    char* path = mkdtemp(buffer.data());
    if (!path) {
        throw std::runtime_error("failed to create temporary workspace");
    }
    return path;
}

/**
 * @brief 将路径转为绝对路径并做词法规范化。
 * @param path 输入路径
 * @return 规范化后的绝对路径
 */
std::filesystem::path normalized_absolute(const std::filesystem::path& path) {
    std::error_code ec;
    auto absolute = std::filesystem::absolute(path, ec);
    if (ec) {
        throw std::runtime_error("failed to resolve path: " + path.string());
    }
    return absolute.lexically_normal();
}

/**
 * @brief 检查相对路径是否安全（非绝对、不含 ".." 组件）。
 * @param path 待检查路径
 * @return 安全则 true
 */
bool is_relative_safe_path(const std::filesystem::path& path) {
    if (path.empty() || path.is_absolute()) {
        return false;
    }
    for (const auto& part : path) {
        if (part == "..") {
            return false;
        }
    }
    return true;
}

/**
 * @brief 判断 candidate 是否位于 workspace 目录树之内。
 * @param workspace 工作区根路径
 * @param candidate 候选路径
 * @return 在工作区内则 true
 */
bool is_inside_workspace(const std::filesystem::path& workspace, const std::filesystem::path& candidate) {
    const auto root = normalized_absolute(workspace);
    const auto target = normalized_absolute(candidate);
    auto root_it = root.begin();
    auto target_it = target.begin();
    for (; root_it != root.end(); ++root_it, ++target_it) {
        if (target_it == target.end() || *root_it != *target_it) {
            return false;
        }
    }
    return true;
}

/**
 * @brief 要求指定路径为空或落在工作区内，否则抛异常。
 * @param workspace 工作区根
 * @param path 待检查路径字符串
 * @param field 字段名（用于错误信息）
 */
void require_workspace_path(
    const std::filesystem::path& workspace,
    const std::string& path,
    const std::string& field) {
    if (path.empty()) {
        return;
    }
    if (!is_inside_workspace(workspace, path)) {
        throw std::runtime_error(field + " must be inside workspace");
    }
}

/**
 * @brief 以二进制方式读取文件，最多读取 limit 字节。
 * @param path 文件路径
 * @param limit 最大读取字节数
 * @return 文件内容（打开失败返回空串）
 */
std::string read_limited(const std::filesystem::path& path, std::size_t limit) {
    std::ifstream input(path, std::ios::binary);
    if (!input) return "";
    std::string content;
    content.resize(limit);
    input.read(content.data(), static_cast<std::streamsize>(limit));
    content.resize(static_cast<std::size_t>(input.gcount()));
    return content;
}

/**
 * @brief 选择运行阶段 seccomp 配置名（如允许文件 IO 时将 c_cpp 换为 c_cpp_file_io）。
 * @param lang 语言规格
 * @param request 执行请求
 * @return seccomp 配置标识
 */
std::string choose_run_seccomp(const LanguageSpec& lang, const JudgeRequest& request) {
    if (request.allow_file_io && lang.run.seccomp_profile == "c_cpp") {
        return "c_cpp_file_io";
    }
    return lang.run.seccomp_profile.empty() ? "none" : lang.run.seccomp_profile;
}

/**
 * @brief 构造仅含状态、阶段与消息的错误 JudgeResult。
 * @param status 执行状态
 * @param stage 失败阶段
 * @param message 说明文字
 */
JudgeResult error_result(Status status, Stage stage, std::string message) {
    JudgeResult result;
    result.status = status;
    result.stage = stage;
    result.message = std::move(message);
    return result;
}

/**
 * @brief 由 PreparedCommand 与 IO/用户信息组装 ProcessSpec。
 * @param command 已展开的命令
 * @param workspace 工作目录
 * @param stdin_path 标准输入路径
 * @param stdout_path 标准输出路径
 * @param stderr_path 标准错误路径
 * @param user 运行用户
 * @param exit_codes_ok 视为成功的退出码列表
 */
ProcessSpec make_process(
    const PreparedCommand& command,
    const std::filesystem::path& workspace,
    const std::string& stdin_path,
    const std::string& stdout_path,
    const std::string& stderr_path,
    const RunUser& user,
    const std::vector<int>& exit_codes_ok) {
    ProcessSpec spec;
    spec.argv = command.argv;
    spec.env = command.env;
    spec.cwd = workspace.string();
    spec.stdin_path = stdin_path;
    spec.stdout_path = stdout_path;
    spec.stderr_path = stderr_path;
    spec.limits = command.limits;
    spec.user = user;
    spec.isolation = IsolationConfig{};
    spec.cgroup = CgroupConfig{};
    spec.seccomp_profile = command.seccomp_profile;
    spec.memory_limit_check_only = command.memory_limit_check_only;
    spec.exit_codes_ok = exit_codes_ok;
    return spec;
}

/**
 * @brief 校验执行请求的基本字段（如 language 非空）。
 * @param request 执行请求
 */
void validate_request(const JudgeRequest& request) {
    if (request.language.empty()) {
        throw std::runtime_error("language is required");
    }
}

/**
 * @brief 在 root 权限下将工作区属主改为运行用户，并设置合理目录/文件权限。
 * @param workspace 工作区路径
 * @param user 目标 uid/gid
 */
void prepare_workspace_owner(const std::filesystem::path& workspace, const RunUser& user) {
    if (geteuid() != 0) {
        return;
    }
    auto apply_owner_and_mode = [&](const std::filesystem::path& path, bool is_directory) {
        struct stat st {};
        if (stat(path.c_str(), &st) != 0) {
            throw std::runtime_error(
                "failed to stat workspace entry: " + path.string() + ": " + std::strerror(errno));
        }
        if (chown(path.c_str(), static_cast<uid_t>(user.uid), static_cast<gid_t>(user.gid)) != 0) {
            throw std::runtime_error(
                "failed to chown workspace entry: " + path.string() + ": " + std::strerror(errno));
        }
        mode_t mode = is_directory ? 0755 : 0644;
        if (!is_directory && (st.st_mode & (S_IXUSR | S_IXGRP | S_IXOTH)) != 0) {
            mode = 0755;
        }
        if (chmod(path.c_str(), mode) != 0) {
            throw std::runtime_error(
                "failed to chmod workspace entry: " + path.string() + ": " + std::strerror(errno));
        }
    };
    std::error_code ec;
    apply_owner_and_mode(workspace, true);
    for (const auto& entry : std::filesystem::recursive_directory_iterator(workspace, ec)) {
        if (ec) {
            break;
        }
        apply_owner_and_mode(entry.path(), entry.is_directory());
    }
    if (ec) {
        throw std::runtime_error(
            "failed to iterate workspace entries: " + workspace.string() + ": " + ec.message());
    }
}

}  // namespace

/**
 * @brief 执行完整执行流程：写源文件、可选编译、受限运行并返回结果。
 * @param request 执行请求
 * @param languages 语言 id 到规格的映射
 * @return JudgeResult（含编译/运行子结果与状态）
 */
JudgeResult judge(
    const JudgeRequest& request,
    const std::unordered_map<std::string, LanguageSpec>& languages) {
    std::string phase = "start";
    try {
        phase = "validate request";
        validate_request(request);
        phase = "select language";
        auto lang_it = languages.find(request.language);
        if (lang_it == languages.end()) {
            return error_result(Status::InternalError, Stage::None, "unknown language: " + request.language);
        }
        const LanguageSpec& lang = lang_it->second;
        phase = "create workspace";
        auto workspace = make_workspace(request.workspace);
        phase = "validate workspace paths";
        if (!request.stdin_path.empty()) require_workspace_path(workspace, request.stdin_path, "stdin_path");
        if (!request.stdout_path.empty()) require_workspace_path(workspace, request.stdout_path, "stdout_path");
        if (!request.stderr_path.empty()) require_workspace_path(workspace, request.stderr_path, "stderr_path");
        phase = "write source files";
        for (const auto& [name, content] : request.source_files) {
            if (!is_relative_safe_path(name)) {
                return error_result(Status::InternalError, Stage::None, "source file path must be relative and stay inside workspace");
            }
            const auto path = workspace / name;
            if (!is_inside_workspace(workspace, path)) {
                return error_result(Status::InternalError, Stage::None, "source path escapes workspace");
            }
            write_text_file(path, content);
        }
        phase = "write extra files";
        for (const auto& [name, content] : request.extra_files) {
            if (!is_relative_safe_path(name)) {
                return error_result(Status::InternalError, Stage::None, "extra file path must be relative and stay inside workspace");
            }
            const auto path = workspace / name;
            if (!is_inside_workspace(workspace, path)) {
                return error_result(Status::InternalError, Stage::None, "extra file path escapes workspace");
            }
            write_text_file(path, content);
        }

        phase = "resolve source path";
        const auto source_path = workspace / lang.source_filename;
        if (!std::filesystem::exists(source_path) && request.source_files.size() == 1) {
            write_text_file(source_path, request.source_files.begin()->second);
        }
        if (lang.compile && !std::filesystem::exists(source_path)) {
            return error_result(Status::InternalError, Stage::None, "missing source file for language: " + lang.source_filename);
        }
        phase = "prepare workspace owner";
        prepare_workspace_owner(workspace, request.user);
        phase = "build variables";
        const auto exe_path = workspace / lang.exe_filename;
        const auto compiler_out = workspace / "compiler.out";
        std::unordered_map<std::string, std::string> vars = {
            {"workspace", workspace.string()},
            {"source", source_path.string()},
            {"exe", exe_path.string()},
            {"exe_dir", workspace.string()},
            {"stdin", request.stdin_path},
            {"stdin_path", request.stdin_path},
            {"stdout", request.stdout_path},
            {"stdout_path", request.stdout_path},
            {"stderr", request.stderr_path},
            {"stderr_path", request.stderr_path},
            {"memory_bytes", std::to_string(request.limits.memory_bytes)},
            {"memory_kb", std::to_string(request.limits.memory_bytes == kUnlimited ? kUnlimited : request.limits.memory_bytes / 1024)},
        };
        for (const auto& [key, value] : request.variables) {
            vars[key] = value;
        }

        JudgeResult result;
        result.stdout_path = request.stdout_path;
        result.stderr_path = request.stderr_path;

        if (lang.compile) {
            phase = "prepare compile command";
            auto compile = prepare_command(*lang.compile, lang.compile->limits, vars);
            if (!has_seccomp_profile(compile.seccomp_profile)) {
                return error_result(Status::InternalError, Stage::Compile, "unknown seccomp profile: " + compile.seccomp_profile);
            }
            phase = "run compile command";
            ProcessSpec spec = make_process(
                compile, workspace, source_path.string(), compiler_out.string(), compiler_out.string(), request.user, {});
            spec.seccomp_profile = compile.seccomp_profile;
            spec.isolation = request.isolation;
            spec.cgroup = request.cgroup;
            result.compile_result = run_process(spec);
            result.compile_result.stage = Stage::Compile;
            if (result.compile_result.status != Status::Succeeded) {
                if (result.compile_result.status == Status::InternalError || result.compile_result.status == Status::SecurityViolation) {
                    result.status = result.compile_result.status;
                } else {
                    result.status = Status::CompileFailed;
                }
                result.stage = Stage::Compile;
                result.compiler_output = read_limited(compiler_out, 64 * 1024);
                result.message = result.compile_result.message.empty() ? "compile failed" : result.compile_result.message;
                return result;
            }
            result.compiler_output = read_limited(compiler_out, 64 * 1024);
        }

        phase = "prepare run command";
        CommandSpec run_spec = lang.run;
        run_spec.seccomp_profile = choose_run_seccomp(lang, request);
        auto run = prepare_command(run_spec, request.limits, vars);
        if (!has_seccomp_profile(run.seccomp_profile)) {
            return error_result(Status::InternalError, Stage::Run, "unknown seccomp profile: " + run.seccomp_profile);
        }
        phase = "run command";
        ProcessSpec spec = make_process(
            run, workspace, request.stdin_path, request.stdout_path, request.stderr_path, request.user, request.exit_codes_ok);
        spec.isolation = request.isolation;
        spec.cgroup = request.cgroup;
        result.run_result = run_process(spec);
        result.run_result.stage = Stage::Run;
        result.status = result.run_result.status;
        result.stage = Stage::Run;
        result.message = result.run_result.message;
        return result;
    } catch (const std::exception& exc) {
        return error_result(Status::InternalError, Stage::None, phase + ": " + exc.what());
    }
}

/**
 * @brief 由 CLI 参数构造 JudgeRequest（复制源码与 stdin 到工作区）。
 * @param language 语言 id
 * @param source_path 源文件路径
 * @param workspace_arg 工作区路径，空则自动创建
 * @param stdin_path_arg 标准输入源路径，空则写空文件
 * @param stdout_path_arg 标准输出路径，空则用工作区内默认文件
 * @param stderr_path_arg 标准错误路径，空则用工作区内默认文件
 * @param limits 资源限制
 * @param user 运行用户
 * @param isolation 隔离配置
 * @param cgroup cgroup 配置
 * @param allow_file_io 是否允许文件 IO（影响 seccomp 选择）
 * @return 填充完成的 JudgeRequest
 */
JudgeRequest make_cli_request(
    const std::string& language,
    const std::filesystem::path& source_path,
    const std::filesystem::path& workspace_arg,
    const std::filesystem::path& stdin_path_arg,
    const std::filesystem::path& stdout_path_arg,
    const std::filesystem::path& stderr_path_arg,
    const Limits& limits,
    const RunUser& user,
    const IsolationConfig& isolation,
    const CgroupConfig& cgroup,
    bool allow_file_io) {
    JudgeRequest request;
    request.language = language;
    request.workspace = workspace_arg.empty() ? make_workspace("").string() : workspace_arg.string();
    const auto workspace = std::filesystem::path(request.workspace);
    const auto source_name = source_path.filename().string();
    request.source_files[source_name] = read_text_file(source_path);
    const auto default_stdin = workspace / "stdin.txt";
    const auto default_stdout = workspace / "stdout.txt";
    const auto default_stderr = workspace / "stderr.txt";
    if (stdin_path_arg.empty()) {
        write_text_file(default_stdin, "");
        request.stdin_path = default_stdin.string();
    } else {
        write_text_file(default_stdin, read_text_file(stdin_path_arg));
        request.stdin_path = default_stdin.string();
    }
    request.stdout_path = stdout_path_arg.empty() ? default_stdout.string() : stdout_path_arg.string();
    request.stderr_path = stderr_path_arg.empty() ? default_stderr.string() : stderr_path_arg.string();
    request.limits = limits;
    request.user = user;
    request.isolation = isolation;
    request.cgroup = cgroup;
    request.allow_file_io = allow_file_io;
    return request;
}

}  // namespace spark
