/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file golang.cpp
 * @brief Go 运行时 seccomp：允许 clone（线程），其余沿用基础拒绝层。
 */

#include "spark_sandbox/seccomp/context.hpp"
#include "spark_sandbox/seccomp/layers.hpp"
#include "spark_sandbox/seccomp/registry.hpp"

namespace spark::seccomp {
namespace {

/**
 * @brief golang 配置。
 * @note Go 运行时依赖 clone 创建线程，故 deny_clone=false。
 */
int profile_golang(const std::string& /*executable_path*/) {
    Context ctx(SCMP_ACT_ALLOW);
    apply_deny_network(ctx);
    apply_deny_process_create(ctx, /*deny_clone=*/false);
    apply_deny_kill(ctx);
    apply_deny_execveat(ctx);
    ctx.load();
    return 0;
}

}  // namespace

void register_golang_profiles() {
    register_profile("golang", profile_golang);
}

}  // namespace spark::seccomp
