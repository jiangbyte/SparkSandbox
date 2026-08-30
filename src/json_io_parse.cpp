/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file json_io_parse.cpp
 * @brief JSON 解析：语言表、请求、ProcessSpec 与文件读写。
 */

#include "spark_sandbox/json_io.hpp"

#include <fstream>
#include <iostream>
#include <stdexcept>
#include <string_view>

#include <nlohmann/json.hpp>

namespace spark {
namespace {
using json = nlohmann::json;

using json = nlohmann::json;

/**
 * @brief 从 JSON 对象解析 Limits，缺失字段沿用 defaults。
 * @param obj JSON 节点（可为 null）
 * @param defaults 默认限制
 * @return 解析后的 Limits
 */
Limits parse_limits(const json& obj, const Limits& defaults = Limits{}) {
    Limits limits = defaults;
    if (obj.is_null()) {
        return limits;
    }
    if (!obj.is_object()) {
        throw std::runtime_error("limits must be an object");
    }
    if (obj.contains("cpu_time_ms")) limits.cpu_time_ms = obj.at("cpu_time_ms").get<int>();
    if (obj.contains("real_time_ms")) limits.real_time_ms = obj.at("real_time_ms").get<int>();
    if (obj.contains("memory_bytes")) limits.memory_bytes = obj.at("memory_bytes").get<int64_t>();
    if (obj.contains("stack_bytes")) limits.stack_bytes = obj.at("stack_bytes").get<int64_t>();
    if (obj.contains("processes")) limits.process_count = obj.at("processes").get<int>();
    if (obj.contains("process_count")) limits.process_count = obj.at("process_count").get<int>();
    if (obj.contains("output_bytes")) limits.output_bytes = obj.at("output_bytes").get<int64_t>();
    return limits;
}

/**
 * @brief 从 JSON 对象解析隔离与 bind-mount 配置。
 * @param obj JSON 节点
 * @param defaults 默认隔离配置
 * @return IsolationConfig
 */
IsolationConfig parse_isolation(const json& obj, const IsolationConfig& defaults = IsolationConfig{}) {
    IsolationConfig isolation = defaults;
    if (obj.is_null()) {
        return isolation;
    }
    if (!obj.is_object()) {
        throw std::runtime_error("isolation must be an object");
    }
    isolation.enable_namespaces = obj.value("enable_namespaces", isolation.enable_namespaces);
    isolation.isolate_network = obj.value("isolate_network", isolation.isolate_network);
    isolation.isolate_ipc = obj.value("isolate_ipc", isolation.isolate_ipc);
    isolation.isolate_uts = obj.value("isolate_uts", isolation.isolate_uts);
    isolation.private_mounts = obj.value("private_mounts", isolation.private_mounts);
    isolation.rootfs_path = obj.value("rootfs_path", isolation.rootfs_path);
    isolation.use_pivot_root = obj.value("use_pivot_root", isolation.use_pivot_root);
    isolation.bind_workspace = obj.value("bind_workspace", isolation.bind_workspace);
    if (obj.contains("bind_mounts") && !obj.at("bind_mounts").is_null()) {
        if (!obj.at("bind_mounts").is_array()) {
            throw std::runtime_error("isolation.bind_mounts must be an array");
        }
        isolation.bind_mounts.clear();
        for (const auto& item : obj.at("bind_mounts")) {
            BindMount mount;
            mount.source = item.at("source").get<std::string>();
            mount.target = item.at("target").get<std::string>();
            mount.read_only = item.value("read_only", mount.read_only);
            mount.recursive = item.value("recursive", mount.recursive);
            if (mount.source.empty() || mount.source.front() != '/' ||
                mount.target.empty() || mount.target.front() != '/') {
                throw std::runtime_error("bind mount source and target must be absolute");
            }
            isolation.bind_mounts.push_back(std::move(mount));
        }
    }
    return isolation;
}

/**
 * @brief 从 JSON 对象解析 cgroup 配置并校验 version 字段。
 * @param obj JSON 节点
 * @param defaults 默认 cgroup 配置
 * @return CgroupConfig
 */
CgroupConfig parse_cgroup(const json& obj, const CgroupConfig& defaults = CgroupConfig{}) {
    CgroupConfig cgroup = defaults;
    if (obj.is_null()) {
        return cgroup;
    }
    if (!obj.is_object()) {
        throw std::runtime_error("cgroup must be an object");
    }
    cgroup.enabled = obj.value("enabled", cgroup.enabled);
    cgroup.version = obj.value("version", cgroup.version);
    cgroup.base_path = obj.value("base_path", cgroup.base_path);
    cgroup.v1_memory_base_path = obj.value("v1_memory_base_path", cgroup.v1_memory_base_path);
    cgroup.v1_pids_base_path = obj.value("v1_pids_base_path", cgroup.v1_pids_base_path);
    if (cgroup.version != "auto" && cgroup.version != "v1" && cgroup.version != "v2") {
        throw std::runtime_error("cgroup.version must be auto, v1, or v2");
    }
    return cgroup;
}

/**
 * @brief 校验各限制项为正数或 -1（无限）。
 * @param limits 待校验限制
 */
void validate_limits(const Limits& limits) {
    auto valid = [](auto value) { return value == kUnlimited || value > 0; };
    if (!valid(limits.cpu_time_ms) || !valid(limits.real_time_ms) ||
        !valid(limits.memory_bytes) || !valid(limits.stack_bytes) ||
        !valid(limits.process_count) || !valid(limits.output_bytes)) {
        throw std::runtime_error("limits must be positive or -1 for unlimited");
    }
}

/**
 * @brief 从 JSON 对象读取字符串数组字段。
 * @param obj 父对象
 * @param field 字段名
 * @return 字符串向量（字段缺失则为空）
 */
std::vector<std::string> parse_string_array(const json& obj, const char* field) {
    std::vector<std::string> values;
    if (!obj.contains(field) || obj.at(field).is_null()) {
        return values;
    }
    if (!obj.at(field).is_array()) {
        throw std::runtime_error(std::string(field) + " must be an array");
    }
    for (const auto& item : obj.at(field)) {
        values.push_back(item.get<std::string>());
    }
    return values;
}

/**
 * @brief 将单个 Base64 字符映射为 0–63；非法字符返回 -1。
 * @param ch 输入字符
 */
int base64_value(char ch) {
    if (ch >= 'A' && ch <= 'Z') return ch - 'A';
    if (ch >= 'a' && ch <= 'z') return ch - 'a' + 26;
    if (ch >= '0' && ch <= '9') return ch - '0' + 52;
    if (ch == '+') return 62;
    if (ch == '/') return 63;
    return -1;
}

/**
 * @brief 解码 Base64 字符串为二进制内容（忽略空白，遇 '=' 结束）。
 * @param input Base64 文本
 * @return 解码后的字节串
 */
std::string decode_base64(std::string_view input) {
    std::string output;
    int buffer = 0;
    int bits = -8;
    for (char ch : input) {
        if (ch == '=') {
            break;
        }
        if (ch == '\r' || ch == '\n' || ch == ' ' || ch == '\t') {
            continue;
        }
        int value = base64_value(ch);
        if (value < 0) {
            throw std::runtime_error("invalid base64 content");
        }
        buffer = (buffer << 6) | value;
        bits += 6;
        if (bits >= 0) {
            output.push_back(static_cast<char>((buffer >> bits) & 0xFF));
            bits -= 8;
        }
    }
    return output;
}

/**
 * @brief 解析单条编译/运行命令规格（argv、env、limits、seccomp 等）。
 * @param obj 命令 JSON 对象
 * @param default_limits 限制字段的默认值
 * @return CommandSpec
 */
CommandSpec parse_command(const json& obj, const Limits& default_limits) {
    if (!obj.is_object()) {
        throw std::runtime_error("command spec must be an object");
    }
    CommandSpec spec;
    spec.argv = parse_string_array(obj, "argv");
    spec.env = parse_string_array(obj, "env");
    spec.limits = parse_limits(obj.value("limits", json::object()), default_limits);
    validate_limits(spec.limits);
    spec.seccomp_profile = obj.value("seccomp", "none");
    spec.memory_limit_check_only = obj.value("memory_limit_check_only", false);
    spec.output_name = obj.value("output", "");
    if (spec.argv.empty()) {
        throw std::runtime_error("command argv must not be empty");
    }
    return spec;
}

/**
 * @brief 将 Limits 转为 JSON 对象。
 * @param limits 资源限制
 */
}  // namespace

std::string read_text_file(const std::filesystem::path& path) {
    std::ifstream input(path, std::ios::binary);
    if (!input) {
        throw std::runtime_error("failed to open file for reading: " + path.string());
    }
    return std::string(std::istreambuf_iterator<char>(input), std::istreambuf_iterator<char>());
}

/**
 * @brief 写入文件内容（必要时创建父目录）。
 * @param path 目标路径
 * @param content 写入内容
 */
void write_text_file(const std::filesystem::path& path, const std::string& content) {
    std::filesystem::create_directories(path.parent_path());
    std::ofstream output(path, std::ios::binary);
    if (!output) {
        throw std::runtime_error("failed to open file for writing: " + path.string());
    }
    output.write(content.data(), static_cast<std::streamsize>(content.size()));
}

/**
 * @brief 从 JSON 根节点解析语言表（根为数组或含 languages 数组）。
 * @param root 解析后的 JSON
 * @return 语言 id 到 LanguageSpec 的映射
 */
std::unordered_map<std::string, LanguageSpec> parse_languages_root(const json& root) {
    const json& array = root.contains("languages") ? root.at("languages") : root;
    if (!array.is_array()) {
        throw std::runtime_error("languages file must be an array or contain a languages array");
    }

    std::unordered_map<std::string, LanguageSpec> languages;
    for (const auto& item : array) {
        LanguageSpec lang;
        lang.id = item.at("id").get<std::string>();
        lang.source_filename = item.at("source_filename").get<std::string>();
        lang.exe_filename = item.value("exe_filename", "main");
        if (item.contains("compile") && !item.at("compile").is_null()) {
            Limits compile_defaults;
            compile_defaults.cpu_time_ms = 3000;
            compile_defaults.real_time_ms = 5000;
            compile_defaults.memory_bytes = 512LL * 1024 * 1024;
            compile_defaults.stack_bytes = 128LL * 1024 * 1024;
            compile_defaults.process_count = kUnlimited;
            compile_defaults.output_bytes = 8LL * 1024 * 1024;
            lang.compile = parse_command(item.at("compile"), compile_defaults);
        }
        if (!item.contains("run")) {
            throw std::runtime_error("language " + lang.id + " missing run spec");
        }
        lang.run = parse_command(item.at("run"), Limits{});
        languages.emplace(lang.id, std::move(lang));
    }
    return languages;
}

/**
 * @brief 从 JSON 根节点解析执行请求（含源文件、限制、隔离、用户等）。
 * @param root 请求 JSON
 * @return JudgeRequest
 */
JudgeRequest parse_request_root(const json& root) {
    JudgeRequest request;
    request.language = root.at("language").get<std::string>();
    request.workspace = root.value("workspace", "");
    request.stdin_path = root.value("stdin_path", "");
    request.stdout_path = root.value("stdout_path", "");
    request.stderr_path = root.value("stderr_path", "");
    request.allow_file_io = root.value("allow_file_io", false);
    request.limits = parse_limits(root.value("limits", json::object()));
    validate_limits(request.limits);
    request.isolation = parse_isolation(root.value("isolation", json::object()));
    request.cgroup = parse_cgroup(root.value("cgroup", json::object()));
    if (root.contains("run_user")) {
        const auto& user = root.at("run_user");
        request.user.uid = user.value("uid", request.user.uid);
        request.user.gid = user.value("gid", request.user.gid);
    }
    if (root.contains("source_files")) {
        for (auto it = root.at("source_files").begin(); it != root.at("source_files").end(); ++it) {
            request.source_files[it.key()] = it.value().get<std::string>();
        }
    }
    if (root.contains("extra_files")) {
        for (auto it = root.at("extra_files").begin(); it != root.at("extra_files").end(); ++it) {
            request.extra_files[it.key()] = it.value().get<std::string>();
        }
    }
    if (root.contains("extra_files_base64")) {
        for (auto it = root.at("extra_files_base64").begin(); it != root.at("extra_files_base64").end(); ++it) {
            request.extra_files[it.key()] = decode_base64(it.value().get<std::string>());
        }
    }
    if (root.contains("variables")) {
        for (auto it = root.at("variables").begin(); it != root.at("variables").end(); ++it) {
            request.variables[it.key()] = it.value().get<std::string>();
        }
    }
    if (request.language.empty()) {
        throw std::runtime_error("language is required");
    }
    if (root.contains("exit_codes_ok") && !root.at("exit_codes_ok").is_null()) {
        request.exit_codes_ok = root.at("exit_codes_ok").get<std::vector<int>>();
    }
    return request;
}

/**
 * @brief 将 JudgeResult 转为完整结果 JSON。
 * @param result 执行结果
 */
std::unordered_map<std::string, LanguageSpec> load_languages(const std::filesystem::path& path) {
    return parse_languages_json(read_text_file(path));
}

/**
 * @brief 从 JSON 字符串解析语言配置。
 * @param content JSON 文本
 */
std::unordered_map<std::string, LanguageSpec> parse_languages_json(const std::string& content) {
    return parse_languages_root(json::parse(content));
}

/**
 * @brief 从文件加载执行请求。
 * @param path 请求 JSON 文件路径
 */
JudgeRequest load_request(const std::filesystem::path& path) {
    return parse_request_json(read_text_file(path));
}

/**
 * @brief 从 JSON 字符串解析执行请求。
 * @param content JSON 文本
 */
JudgeRequest parse_request_json(const std::string& content) {
    return parse_request_root(json::parse(content));
}

ProcessSpec parse_process_spec_root(const json& root) {
    ProcessSpec spec;
    spec.argv = parse_string_array(root, "argv");
    if (spec.argv.empty()) {
        throw std::runtime_error("process argv must not be empty");
    }
    spec.env = parse_string_array(root, "env");
    spec.cwd = root.value("cwd", "");
    spec.stdin_path = root.value("stdin_path", "");
    spec.stdout_path = root.value("stdout_path", "");
    spec.stderr_path = root.value("stderr_path", "");
    spec.limits = parse_limits(root.value("limits", json::object()));
    validate_limits(spec.limits);
    spec.isolation = parse_isolation(root.value("isolation", json::object()));
    spec.cgroup = parse_cgroup(root.value("cgroup", json::object()));
    spec.seccomp_profile = root.value("seccomp_profile", root.value("seccomp", "none"));
    spec.memory_limit_check_only = root.value("memory_limit_check_only", false);
    if (root.contains("run_user")) {
        const auto& user = root.at("run_user");
        spec.user.uid = user.value("uid", spec.user.uid);
        spec.user.gid = user.value("gid", spec.user.gid);
    } else if (root.contains("user")) {
        const auto& user = root.at("user");
        spec.user.uid = user.value("uid", spec.user.uid);
        spec.user.gid = user.value("gid", spec.user.gid);
    }
    if (root.contains("exit_codes_ok") && root.at("exit_codes_ok").is_array()) {
        for (const auto& code : root.at("exit_codes_ok")) {
            spec.exit_codes_ok.push_back(code.get<int>());
        }
    }
    return spec;
}

ProcessSpec parse_process_spec_json(const std::string& content) {
    return parse_process_spec_root(json::parse(content));
}


}  // namespace spark
