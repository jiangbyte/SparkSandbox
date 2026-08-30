/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file context.cpp
 * @brief seccomp Context 的实现。
 */

#include "spark_sandbox/seccomp/context.hpp"

#include <cerrno>
#include <stdexcept>

namespace spark::seccomp {

Context::Context(uint32_t default_action) : ctx_(seccomp_init(default_action)) {
    if (!ctx_) {
        throw std::runtime_error("seccomp_init failed");
    }
}

Context::~Context() {
    if (ctx_) {
        seccomp_release(ctx_);
        ctx_ = nullptr;
    }
}

void Context::allow(int syscall) {
    if (seccomp_rule_add(ctx_, SCMP_ACT_ALLOW, syscall, 0) != 0) {
        throw std::runtime_error("seccomp_rule_add allow failed");
    }
}

void Context::kill(int syscall) {
    if (seccomp_rule_add(ctx_, SCMP_ACT_KILL_PROCESS, syscall, 0) != 0) {
        throw std::runtime_error("seccomp_rule_add kill failed");
    }
}

void Context::deny_errno(int syscall, int err) {
    if (seccomp_rule_add(ctx_, SCMP_ACT_ERRNO(err), syscall, 0) != 0) {
        throw std::runtime_error("seccomp_rule_add deny failed");
    }
}

void Context::load() {
    if (seccomp_load(ctx_) != 0) {
        throw std::runtime_error("seccomp_load failed");
    }
}

}  // namespace spark::seccomp
