/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file node.cpp
 * @brief Node.js / V8 运行时 seccomp：允许 clone，拒绝网络与 fork。
 */

#include "spark_sandbox/seccomp/context.hpp"
#include "spark_sandbox/seccomp/layers.hpp"
#include "spark_sandbox/seccomp/registry.hpp"

namespace spark::seccomp {
namespace {

/**
 * @brief node 配置。
 * @note V8 需要 clone 建线程，故 deny_clone=false。
 */
int profile_node(const std::string& /*executable_path*/) {
    Context ctx(SCMP_ACT_ALLOW);
    apply_deny_network(ctx);
    apply_deny_process_create(ctx, /*deny_clone=*/false);
    apply_deny_kill(ctx);
    apply_deny_execveat(ctx);
    ctx.load();
    return 0;
}

}  // namespace

void register_node_profiles() {
    register_profile("node", profile_node);
}

}  // namespace spark::seccomp
