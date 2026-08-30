/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file sql_client.cpp
 * @brief SQL 客户端族 seccomp：允许网络与写文件，禁止建进程。
 */

#include "spark_sandbox/seccomp/context.hpp"
#include "spark_sandbox/seccomp/layers.hpp"
#include "spark_sandbox/seccomp/registry.hpp"

namespace spark::seccomp {
namespace {

/**
 * @brief sql_client：sqlite/mysql/sqlserver 等 CLI。
 *
 * 相对 general：不禁网、不禁写打开（本地库文件与 TCP 客户端均需要）。
 */
int profile_sql_client(const std::string& executable_path) {
    Context ctx(SCMP_ACT_ALLOW);
    apply_deny_process_create(ctx, /*deny_clone=*/true);
    apply_deny_kill(ctx);
    apply_deny_execveat(ctx);
    apply_execve_path_guard(ctx, executable_path);
    ctx.load();
    return 0;
}

}  // namespace

void register_sql_client_profiles() {
    register_profile("sql_client", profile_sql_client);
}

}  // namespace spark::seccomp
