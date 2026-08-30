/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file judge.hpp
 * @brief 执行编排入口：按语言规格编译并运行用户程序。
 */

#pragma once

#include <filesystem>
#include <string>
#include <unordered_map>

#include "spark_sandbox/types.hpp"

namespace spark {

/**
 * @brief 执行一次完整流程（可选编译 + 运行）。
 * @param request 工作区、源码、限制与隔离等请求
 * @param languages 语言 id → 规格表
 * @return 含编译/运行明细的总结果
 */
JudgeResult judge(
    const JudgeRequest& request,
    const std::unordered_map<std::string, LanguageSpec>& languages);

/**
 * @brief 由 CLI 参数组装 JudgeRequest（读入源码文件内容）。
 */
JudgeRequest make_cli_request(
    const std::string& language,
    const std::filesystem::path& source_path,
    const std::filesystem::path& workspace,
    const std::filesystem::path& stdin_path,
    const std::filesystem::path& stdout_path,
    const std::filesystem::path& stderr_path,
    const Limits& limits,
    const RunUser& user,
    const IsolationConfig& isolation,
    const CgroupConfig& cgroup,
    bool allow_file_io);

}  // namespace spark
