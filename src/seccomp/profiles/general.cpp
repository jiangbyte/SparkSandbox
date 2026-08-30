/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file general.cpp
 * @brief 通用脚本族 seccomp（如 Python）：默认允许 + 基础拒绝层。
 */

#include "spark_sandbox/seccomp/context.hpp"
#include "spark_sandbox/seccomp/layers.hpp"
#include "spark_sandbox/seccomp/registry.hpp"

namespace spark::seccomp {
namespace {

/**
 * @brief general 配置：禁网、禁建进程、禁 kill、限制 execve 与写打开。
 */
int profile_general(const std::string& executable_path) {
    Context ctx(SCMP_ACT_ALLOW);
    apply_deny_network(ctx);
    apply_deny_process_create(ctx, /*deny_clone=*/true);
    apply_deny_kill(ctx);
    apply_deny_execveat(ctx);
    apply_execve_path_guard(ctx, executable_path);
    apply_deny_write_open(ctx);
    ctx.load();
    return 0;
}

}  // namespace

void register_general_profiles() {
    register_profile("general", profile_general);
}

}  // namespace spark::seccomp
