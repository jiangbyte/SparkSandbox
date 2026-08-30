/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file runner.hpp
 * @brief 受控进程执行：fork、rlimit、seccomp、namespace、cgroup 与结果分类。
 */

#pragma once

#include "spark_sandbox/types.hpp"

namespace spark {

/**
 * @brief 按 ProcessSpec 启动子进程并等待结束，返回计量与状态分类。
 * @param spec 命令行、环境、限制、隔离与 seccomp 等
 */
RunResult run_process(const ProcessSpec& spec);

/**
 * @brief 用户程序与交互器通过双向 pipe 同时运行（只执行，不解释退出码含义）。
 *
 * 交互模式建议关闭 namespace 隔离（enable_namespaces=false），以便 pipe 与 cwd 行为可预期。
 * 墙钟超时取两侧 limits.real_time_ms 的较大者（或未限制则不限）。
 */
InteractiveResult run_interactive(ProcessSpec user, ProcessSpec interactor);

}  // namespace spark
