/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file json_io_status.cpp
 * @brief Status / Stage 字符串互转。
 */

#include "spark_sandbox/json_io.hpp"

#include <fstream>
#include <iostream>
#include <stdexcept>
#include <string_view>

#include <nlohmann/json.hpp>

namespace spark {
std::string to_string(Status status) {
    switch (status) {
        case Status::Succeeded: return "succeeded";
        case Status::CompileFailed: return "compile_failed";
        case Status::RuntimeError: return "runtime_error";
        case Status::TimeLimitExceeded: return "time_limit_exceeded";
        case Status::MemoryLimitExceeded: return "memory_limit_exceeded";
        case Status::OutputLimitExceeded: return "output_limit_exceeded";
        case Status::SecurityViolation: return "security_violation";
        case Status::InternalError: return "internal_error";
    }
    return "security_violation";
}

/**
 * @brief 将 Stage 枚举转为字符串（none/compile/run）。
 * @param stage 阶段枚举
 */
std::string to_string(Stage stage) {
    switch (stage) {
        case Stage::None: return "none";
        case Stage::Compile: return "compile";
        case Stage::Run: return "run";
    }
    return "none";
}

/**
 * @brief 由状态字符串解析 Status 枚举。
 * @param value 状态字符串
 * @return 对应 Status；未知则抛异常
 */
Status status_from_string(const std::string& value) {
    if (value == "succeeded") return Status::Succeeded;
    if (value == "compile_failed") return Status::CompileFailed;
    if (value == "runtime_error") return Status::RuntimeError;
    if (value == "time_limit_exceeded") return Status::TimeLimitExceeded;
    if (value == "memory_limit_exceeded") return Status::MemoryLimitExceeded;
    if (value == "output_limit_exceeded") return Status::OutputLimitExceeded;
    if (value == "security_violation") return Status::SecurityViolation;
    if (value == "internal_error") return Status::InternalError;
    throw std::runtime_error("unknown status: " + value);
}

/**
 * @brief 以二进制方式读取整个文本/数据文件。
 * @param path 文件路径
 * @return 文件内容
 */

}  // namespace spark
