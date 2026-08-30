/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file json_io_serialize.cpp
 * @brief JSON 序列化：执行结果与语言表。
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
json limits_to_json(const Limits& limits) {
    return {
        {"cpu_time_ms", limits.cpu_time_ms},
        {"real_time_ms", limits.real_time_ms},
        {"memory_bytes", limits.memory_bytes},
        {"stack_bytes", limits.stack_bytes},
        {"processes", limits.process_count},
        {"output_bytes", limits.output_bytes},
    };
}

/**
 * @brief 将单次 RunResult 转为 JSON 对象。
 * @param result 运行结果
 */
json run_result_to_json(const RunResult& result) {
    return {
        {"status", to_string(result.status)},
        {"stage", to_string(result.stage)},
        {"cpu_time_ms", result.cpu_time_ms},
        {"real_time_ms", result.real_time_ms},
        {"memory_bytes", result.memory_bytes},
        {"signal", result.signal},
        {"exit_code", result.exit_code},
        {"error_code", result.error_code},
        {"message", result.message},
    };
}

}  // namespace

json result_to_json(const JudgeResult& result) {
    return {
        {"status", to_string(result.status)},
        {"stage", to_string(result.stage)},
        {"stdout_path", result.stdout_path},
        {"stderr_path", result.stderr_path},
        {"message", result.message},
        {"compiler_output", result.compiler_output},
        {"compile", run_result_to_json(result.compile_result)},
        {"run", run_result_to_json(result.run_result)},
    };
}

/**
 * @brief 将语言表摘要为对外 JSON（含 id、源文件名、seccomp 等）。
 * @param languages 语言映射
 */
json languages_to_json(const std::unordered_map<std::string, LanguageSpec>& languages) {
    json array = json::array();
    for (const auto& [id, lang] : languages) {
        json item = {
            {"id", id},
            {"source_filename", lang.source_filename},
            {"exe_filename", lang.exe_filename},
            {"run_seccomp", lang.run.seccomp_profile},
            {"has_compile", lang.compile.has_value()},
        };
        if (lang.compile) {
            item["compile_limits"] = limits_to_json(lang.compile->limits);
        }
        array.push_back(item);
    }
    return json{{"languages", array}};
}

/**
 * @brief 从文件加载并解析语言配置。
 * @param path 语言 JSON 文件路径
 */
std::string interactive_result_json_string(const InteractiveResult& result, int indent) {
    json root = {
        {"user", run_result_to_json(result.user_result)},
        {"interactor", run_result_to_json(result.interactor_result)},
    };
    return root.dump(indent);
}

/**
 * @brief 将执行结果序列化为 JSON 字符串。
 * @param result 执行结果
 * @param indent 缩进空格数
 */
std::string result_json_string(const JudgeResult& result, int indent) {
    return result_to_json(result).dump(indent);
}

/**
 * @brief 将语言表序列化为 JSON 字符串。
 * @param languages 语言映射
 * @param indent 缩进空格数
 */
std::string languages_json_string(const std::unordered_map<std::string, LanguageSpec>& languages, int indent) {
    return languages_to_json(languages).dump(indent);
}

/**
 * @brief 将执行结果以缩进 JSON 打印到标准输出。
 * @param result 执行结果
 */
void write_result_json(const JudgeResult& result) {
    std::cout << result_json_string(result, 2) << '\n';
}

/**
 * @brief 将语言表以缩进 JSON 打印到标准输出。
 * @param languages 语言映射
 */
void write_languages_json(const std::unordered_map<std::string, LanguageSpec>& languages) {
    std::cout << languages_json_string(languages, 2) << '\n';
}


}  // namespace spark
