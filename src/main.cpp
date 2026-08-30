/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file main.cpp
 * @brief SparkSandbox 命令行入口：分发 judge/batch/run/languages/self-test/worker 子命令。
 */

#include <exception>
#include <filesystem>
#include <iostream>
#include <string>
#include <unordered_map>
#include <vector>
#include <unistd.h>

#include <argparse/argparse.hpp>
#include <nlohmann/json.hpp>

#include "spark_sandbox/json_io.hpp"
#include "spark_sandbox/judge.hpp"
#include "spark_sandbox/runner.hpp"
#include "spark_sandbox/seccomp_profiles.hpp"

namespace {

using spark::Limits;
using spark::RunUser;
using spark::IsolationConfig;
using spark::CgroupConfig;

/**
 * @brief 向标准输出打印错误 JSON（默认状态为 internal_error）。
 * @param message 错误说明
 * @param status 状态码字符串，默认 "internal_error"
 */
void print_error_json(const std::string& message, const std::string& status = "internal_error") {
    nlohmann::json root = {
        {"status", status},
        {"stage", "none"},
        {"message", message},
    };
    std::cout << root.dump(2) << '\n';
}

/**
 * @brief 从命令行参数解析资源限制（时间、内存、栈、输出、进程数）。
 * @param program 已解析的 ArgumentParser
 * @return Limits 结构体
 */
Limits limits_from_parser(argparse::ArgumentParser& program) {
    Limits limits;
    limits.cpu_time_ms = program.get<int>("--time");
    limits.real_time_ms = program.get<int>("--wall-time");
    limits.memory_bytes = program.get<long long>("--memory");
    limits.stack_bytes = program.get<long long>("--stack");
    limits.output_bytes = program.get<long long>("--output");
    limits.process_count = program.get<int>("--processes");
    return limits;
}

/**
 * @brief 从命令行参数解析运行用户 uid/gid；-2 表示按是否 root 自动选择。
 * @param program 已解析的 ArgumentParser
 * @return RunUser 结构体
 */
RunUser user_from_parser(argparse::ArgumentParser& program) {
    RunUser user;
    user.uid = program.get<int>("--uid");
    user.gid = program.get<int>("--gid");
    if (user.uid == -2) {
        user.uid = geteuid() == 0 ? 65534 : static_cast<int>(getuid());
    }
    if (user.gid == -2) {
        user.gid = geteuid() == 0 ? 65534 : static_cast<int>(getgid());
    }
    return user;
}

/**
 * @brief 从命令行参数解析命名空间隔离与 bind-mount 配置。
 * @param program 已解析的 ArgumentParser
 * @return IsolationConfig 结构体
 */
IsolationConfig isolation_from_parser(argparse::ArgumentParser& program) {
    IsolationConfig isolation;
    isolation.enable_namespaces = program.get<bool>("--enable-namespaces");
    isolation.isolate_network = !program.get<bool>("--share-network");
    isolation.isolate_ipc = !program.get<bool>("--share-ipc");
    isolation.isolate_uts = !program.get<bool>("--share-uts");
    isolation.private_mounts = !program.get<bool>("--share-mounts");
    isolation.rootfs_path = program.get<std::string>("--rootfs");
    isolation.use_pivot_root = !program.get<bool>("--chroot-rootfs");
    if (program.is_used("--bind-mount")) {
        for (const auto& raw : program.get<std::vector<std::string>>("--bind-mount")) {
            std::vector<std::string> parts;
            std::string current;
            for (char ch : raw) {
                if (ch == ':') {
                    parts.push_back(current);
                    current.clear();
                } else {
                    current.push_back(ch);
                }
            }
            parts.push_back(current);
            if (parts.size() < 2 || parts.size() > 3) {
                throw std::runtime_error("--bind-mount must be source:target[:ro|rw]");
            }
            if (parts[0].empty() || parts[0].front() != '/' || parts[1].empty() || parts[1].front() != '/') {
                throw std::runtime_error("--bind-mount source and target must be absolute paths");
            }
            if (parts.size() == 3 && parts[2] != "ro" && parts[2] != "rw") {
                throw std::runtime_error("--bind-mount mode must be ro or rw");
            }
            spark::BindMount mount;
            mount.source = parts[0];
            mount.target = parts[1];
            mount.read_only = parts.size() < 3 || parts[2] != "rw";
            isolation.bind_mounts.push_back(std::move(mount));
        }
    }
    return isolation;
}

/**
 * @brief 从命令行参数解析 cgroup 启用状态与路径配置。
 * @param program 已解析的 ArgumentParser
 * @return CgroupConfig 结构体
 */
CgroupConfig cgroup_from_parser(argparse::ArgumentParser& program) {
    CgroupConfig cgroup;
    cgroup.enabled = program.get<bool>("--enable-cgroup");
    cgroup.version = program.get<std::string>("--cgroup-version");
    cgroup.base_path = program.get<std::string>("--cgroup-base");
    cgroup.v1_memory_base_path = program.get<std::string>("--cgroup-v1-memory-base");
    cgroup.v1_pids_base_path = program.get<std::string>("--cgroup-v1-pids-base");
    return cgroup;
}

/**
 * @brief 执行单次任务：读取 request/languages JSON 并输出结果。
 * @param argc 子命令参数个数
 * @param argv 子命令参数（不含顶层程序名）
 * @return 成功返回 0
 */
int command_judge(int argc, char** argv) {
    argparse::ArgumentParser program("sparksandbox judge");
    program.add_argument("--request").required().help("request JSON path");
    program.add_argument("--languages").required().help("languages JSON path");
    program.parse_args(argc, argv);

    auto languages = spark::load_languages(program.get<std::string>("--languages"));
    auto request = spark::load_request(program.get<std::string>("--request"));
    spark::write_result_json(spark::judge(request, languages));
    return 0;
}

/**
 * @brief 批量执行：读取含 requests/cases 数组的 JSON，逐条 judge 后汇总输出。
 * @param argc 子命令参数个数
 * @param argv 子命令参数
 * @return 成功返回 0
 */
int command_batch(int argc, char** argv) {
    argparse::ArgumentParser program("sparksandbox batch");
    program.add_argument("--request").required().help("batch request JSON path");
    program.add_argument("--languages").required().help("languages JSON path");
    program.parse_args(argc, argv);

    auto languages = spark::load_languages(program.get<std::string>("--languages"));
    auto root = nlohmann::json::parse(spark::read_text_file(program.get<std::string>("--request")));
    const auto& requests = root.contains("requests") ? root.at("requests") : root.at("cases");
    if (!requests.is_array()) {
        throw std::runtime_error("batch request must contain requests array");
    }
    nlohmann::json results = nlohmann::json::array();
    for (const auto& item : requests) {
        auto request = spark::parse_request_json(item.dump());
        auto result = spark::judge(request, languages);
        results.push_back(nlohmann::json::parse(spark::result_json_string(result)));
    }
    std::cout << nlohmann::json{{"results", results}}.dump(2) << '\n';
    return 0;
}

/**
 * @brief 命令行单次运行：由 CLI 参数构造 JudgeRequest 并执行。
 * @param argc 子命令参数个数
 * @param argv 子命令参数
 * @return 成功返回 0
 */
int command_run(int argc, char** argv) {
    argparse::ArgumentParser program("sparksandbox run");
    program.add_argument("--language").required();
    program.add_argument("--source").required();
    program.add_argument("--languages").required();
    program.add_argument("--workspace").default_value(std::string(""));
    program.add_argument("--stdin").default_value(std::string(""));
    program.add_argument("--stdout").default_value(std::string(""));
    program.add_argument("--stderr").default_value(std::string(""));
    program.add_argument("--time").default_value(1000).scan<'i', int>();
    program.add_argument("--wall-time").default_value(3000).scan<'i', int>();
    program.add_argument("--memory").default_value(268435456LL).scan<'i', long long>();
    program.add_argument("--stack").default_value(134217728LL).scan<'i', long long>();
    program.add_argument("--output").default_value(67108864LL).scan<'i', long long>();
    program.add_argument("--processes").default_value(32).scan<'i', int>();
    program.add_argument("--uid").default_value(-2).scan<'i', int>();
    program.add_argument("--gid").default_value(-2).scan<'i', int>();
    program.add_argument("--allow-file-io").default_value(false).implicit_value(true);
    program.add_argument("--enable-namespaces").default_value(false).implicit_value(true);
    program.add_argument("--share-network").default_value(false).implicit_value(true);
    program.add_argument("--share-ipc").default_value(false).implicit_value(true);
    program.add_argument("--share-uts").default_value(false).implicit_value(true);
    program.add_argument("--share-mounts").default_value(false).implicit_value(true);
    program.add_argument("--rootfs").default_value(std::string(""));
    program.add_argument("--chroot-rootfs").default_value(false).implicit_value(true);
    program.add_argument("--bind-mount").append().default_value(std::vector<std::string>{});
    program.add_argument("--enable-cgroup").default_value(false).implicit_value(true);
    program.add_argument("--cgroup-version").default_value(std::string("auto"));
    program.add_argument("--cgroup-base").default_value(std::string("/sys/fs/cgroup/spark-sandbox"));
    program.add_argument("--cgroup-v1-memory-base").default_value(std::string(""));
    program.add_argument("--cgroup-v1-pids-base").default_value(std::string(""));
    program.parse_args(argc, argv);

    auto languages = spark::load_languages(program.get<std::string>("--languages"));
    auto request = spark::make_cli_request(
        program.get<std::string>("--language"),
        program.get<std::string>("--source"),
        program.get<std::string>("--workspace"),
        program.get<std::string>("--stdin"),
        program.get<std::string>("--stdout"),
        program.get<std::string>("--stderr"),
        limits_from_parser(program),
        user_from_parser(program),
        isolation_from_parser(program),
        cgroup_from_parser(program),
        program.get<bool>("--allow-file-io"));
    spark::write_result_json(spark::judge(request, languages));
    return 0;
}

/**
 * @brief 列出已加载语言配置并以 JSON 输出。
 * @param argc 子命令参数个数
 * @param argv 子命令参数
 * @return 成功返回 0
 */
int command_languages(int argc, char** argv) {
    argparse::ArgumentParser program("sparksandbox languages");
    program.add_argument("--languages").required();
    program.parse_args(argc, argv);
    spark::write_languages_json(spark::load_languages(program.get<std::string>("--languages")));
    return 0;
}

/**
 * @brief 自检：输出各语言与 seccomp 配置是否可识别。
 * @param argc 子命令参数个数
 * @param argv 子命令参数
 * @return 成功返回 0
 */
int command_self_test(int argc, char** argv) {
    argparse::ArgumentParser program("sparksandbox self-test");
    program.add_argument("--languages").required();
    program.parse_args(argc, argv);
    auto languages = spark::load_languages(program.get<std::string>("--languages"));
    nlohmann::json rows = nlohmann::json::array();
    for (const auto& [id, lang] : languages) {
        nlohmann::json row = {
            {"id", id},
            {"source_filename", lang.source_filename},
            {"run_seccomp", lang.run.seccomp_profile},
            {"run_profile_known", spark::has_seccomp_profile(lang.run.seccomp_profile.empty() ? "none" : lang.run.seccomp_profile)},
        };
        if (lang.compile) {
            row["compile_profile_known"] =
                spark::has_seccomp_profile(lang.compile->seccomp_profile.empty() ? "none" : lang.compile->seccomp_profile);
        }
        rows.push_back(row);
    }
    std::cout << nlohmann::json{{"languages", rows}, {"seccomp_profiles", spark::seccomp_profile_names()}}.dump(2) << '\n';
    return 0;
}

/**
 * @brief 构造 worker 失败响应 JSON。
 * @param id 请求标识
 * @param message 错误信息
 */
nlohmann::json worker_error(const std::string& id, const std::string& message) {
    return {
        {"id", id},
        {"ok", false},
        {"error", message},
    };
}

/**
 * @brief 构造 worker 成功响应 JSON。
 * @param id 请求标识
 * @param result 业务结果对象
 */
nlohmann::json worker_ok(const std::string& id, nlohmann::json result) {
    return {
        {"id", id},
        {"ok", true},
        {"result", std::move(result)},
    };
}

/**
 * @brief 为 worker 请求选择语言表：优先请求内嵌 languages / languages_path，否则用默认表。
 * @param root 请求根 JSON
 * @param defaults 启动时加载的默认语言表
 * @return 本次执行使用的语言映射
 */
std::unordered_map<std::string, spark::LanguageSpec> languages_for_worker_request(
    const nlohmann::json& root,
    const std::unordered_map<std::string, spark::LanguageSpec>& defaults) {
    if (root.contains("languages") && !root.at("languages").is_null()) {
        return spark::parse_languages_json(root.at("languages").dump());
    }
    if (root.contains("languages_path") && !root.at("languages_path").is_null()) {
        return spark::load_languages(root.at("languages_path").get<std::string>());
    }
    return defaults;
}

/**
 * @brief 常驻 worker：按行读取 stdin JSON（ping/shutdown/judge），结果写回 stdout。
 * @param argc 子命令参数个数
 * @param argv 子命令参数
 * @return 正常退出返回 0
 */
int command_worker(int argc, char** argv) {
    argparse::ArgumentParser program("sparksandbox worker");
    program.add_argument("--languages").required();
    program.parse_args(argc, argv);

    auto default_languages = spark::load_languages(program.get<std::string>("--languages"));
    std::string line;
    while (std::getline(std::cin, line)) {
        if (line.empty()) {
            continue;
        }
        std::string id;
        try {
            auto root = nlohmann::json::parse(line);
            id = root.value("id", "");
            const std::string type = root.value("type", "judge");
            if (type == "ping") {
                std::cout << worker_ok(id, nlohmann::json{{"pong", true}}).dump() << '\n' << std::flush;
                continue;
            }
            if (type == "shutdown") {
                std::cout << worker_ok(id, nlohmann::json{{"shutdown", true}}).dump() << '\n' << std::flush;
                return 0;
            }
            if (type == "interactive") {
                const auto& payload = root.contains("payload") ? root.at("payload") : root;
                auto user = spark::parse_process_spec_json(payload.at("user").dump());
                auto interactor = spark::parse_process_spec_json(payload.at("interactor").dump());
                auto result = spark::run_interactive(std::move(user), std::move(interactor));
                std::cout << worker_ok(id, nlohmann::json::parse(spark::interactive_result_json_string(result))).dump()
                          << '\n' << std::flush;
                continue;
            }
            if (type != "judge") {
                std::cout << worker_error(id, "unknown worker request type: " + type).dump() << '\n' << std::flush;
                continue;
            }
            const auto& payload = root.contains("payload") ? root.at("payload") : root;
            auto languages = languages_for_worker_request(root, default_languages);
            auto request = spark::parse_request_json(payload.dump());
            auto result = spark::judge(request, languages);
            std::cout << worker_ok(id, nlohmann::json::parse(spark::result_json_string(result))).dump() << '\n' << std::flush;
        } catch (const std::exception& exc) {
            std::cout << worker_error(id, exc.what()).dump() << '\n' << std::flush;
        }
    }
    return 0;
}

}  // namespace

/**
 * @brief 程序入口：解析子命令并分发到对应处理函数。
 * @param argc 参数个数
 * @param argv 参数数组
 * @return 成功 0；用法/未知命令/异常返回 2
 */
int main(int argc, char** argv) {
    if (argc < 2) {
        print_error_json("expected command: judge, batch, run, languages, self-test, worker");
        return 2;
    }

    try {
        const std::string command = argv[1];
        if (command == "judge") return command_judge(argc - 1, argv + 1);
        if (command == "batch") return command_batch(argc - 1, argv + 1);
        if (command == "run") return command_run(argc - 1, argv + 1);
        if (command == "languages") return command_languages(argc - 1, argv + 1);
        if (command == "self-test") return command_self_test(argc - 1, argv + 1);
        if (command == "worker") return command_worker(argc - 1, argv + 1);
        print_error_json("unknown command: " + command);
        return 2;
    } catch (const std::exception& exc) {
        print_error_json(exc.what());
        return 2;
    }
}
