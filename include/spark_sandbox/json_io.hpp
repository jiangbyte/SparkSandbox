/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file json_io.hpp
 * @brief 执行请求 / 语言表 / 结果与 JSON 的互转及文件读写。
 */

#pragma once

#include <filesystem>
#include <string>
#include <unordered_map>

#include "spark_sandbox/types.hpp"

namespace spark {

/** @brief 以 UTF-8 文本方式读取整个文件。 */
std::string read_text_file(const std::filesystem::path& path);

/** @brief 以 UTF-8 文本方式写入整个文件（覆盖）。 */
void write_text_file(const std::filesystem::path& path, const std::string& content);

/** @brief 从 JSON 文件加载语言规格表。 */
std::unordered_map<std::string, LanguageSpec> load_languages(const std::filesystem::path& path);

/** @brief 从 JSON 文件加载执行请求。 */
JudgeRequest load_request(const std::filesystem::path& path);

/** @brief 解析语言规格 JSON 字符串。 */
std::unordered_map<std::string, LanguageSpec> parse_languages_json(const std::string& content);

/** @brief 解析执行请求 JSON 字符串。 */
JudgeRequest parse_request_json(const std::string& content);

/** @brief 将 JudgeResult 序列化为 JSON 字符串。 */
std::string result_json_string(const JudgeResult& result, int indent = -1);

/** @brief 解析 ProcessSpec JSON（供 interactive worker 使用）。 */
ProcessSpec parse_process_spec_json(const std::string& content);

/** @brief 将 InteractiveResult 序列化为 JSON 字符串。 */
std::string interactive_result_json_string(const InteractiveResult& result, int indent = -1);

/** @brief 将语言表序列化为 JSON 字符串。 */
std::string languages_json_string(
    const std::unordered_map<std::string, LanguageSpec>& languages,
    int indent = -1);

/** @brief 将结果 JSON 打印到标准输出。 */
void write_result_json(const JudgeResult& result);

/** @brief 将语言表 JSON 打印到标准输出。 */
void write_languages_json(const std::unordered_map<std::string, LanguageSpec>& languages);

}  // namespace spark
