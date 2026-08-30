/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file profiles.hpp
 * @brief 各语言族 seccomp 配置的注册入口声明。
 *
 * 新增语言族时：实现 register_xxx_profiles()，并在 register_all.cpp 中调用。
 */

#pragma once

namespace spark::seccomp {

/** @brief 注册 C/C++ 族配置：c_cpp、c_cpp_file_io。 */
void register_c_cpp_profiles();

/** @brief 注册通用脚本族配置：general。 */
void register_general_profiles();

/** @brief 注册 Go 运行时配置：golang。 */
void register_golang_profiles();

/** @brief 注册 Node.js 运行时配置：node。 */
void register_node_profiles();

/** @brief 注册 SQL 客户端族配置：sql_client。 */
void register_sql_client_profiles();

}  // namespace spark::seccomp

