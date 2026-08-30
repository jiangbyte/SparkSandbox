/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file register_all.cpp
 * @brief 汇总注册全部内置 seccomp 语言族配置。
 */

#include "spark_sandbox/seccomp/profiles.hpp"
#include "spark_sandbox/seccomp/registry.hpp"

namespace spark::seccomp {

void register_builtin_profiles() {
    // "none" 在 load_profile 中特殊处理，不在此注册
    register_c_cpp_profiles();
    register_general_profiles();
    register_golang_profiles();
    register_node_profiles();
    register_sql_client_profiles();
}


}  // namespace spark::seccomp
