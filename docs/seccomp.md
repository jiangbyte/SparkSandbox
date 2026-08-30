/**
 * Copyright (c) 2026 SparkSandbox
 * Author: Charlie
 *
 * @file seccomp.md
 * @brief Seccomp 配置组织说明：基础层 + 各语言族独立文件。
 */

# Seccomp 配置说明

配置采用 **基础限制层 + 语言族独立文件**，避免全部堆在单一文件中。

```text
include/spark_sandbox/seccomp/
  context.hpp      libseccomp 上下文 RAII
  layers.hpp       与语言无关的可组合限制层
  registry.hpp     配置名 → 构建函数
  profiles.hpp     各语言族 register_* 声明

src/seccomp/
  context.cpp
  layers.cpp       禁网 / 禁建进程 / open 守卫等
  registry.cpp
  profiles/
    register_all.cpp
    c_cpp.cpp        c_cpp、c_cpp_file_io
    general.cpp      general（Python 等脚本）
    golang.cpp
    node.cpp
    sql_client.cpp   sql_client（sqlite/mysql/sqlserver CLI）
```

## 组合模型

1. **限制层**（`layers.*`）：可复用积木，不含配置名。
2. **配置**（`profiles/<族>.cpp`）：选定默认动作（ALLOW 或 KILL），叠加限制层后 `load()`。
3. **注册表**：在对应族的 `register_*_profiles()` 中调用 `register_profile("名称", 构建函数)`。

`none` 表示不安装过滤器（在 registry 中处理）。

语言命令在 `configs/languages.yaml` 中通过 `run.seccomp` / `compile.seccomp` **引用**上述名称；YAML 不能发明未注册的 profile。

## 新增语言族

1. 新建 `src/seccomp/profiles/<名称>.cpp`。
2. 在 `include/spark_sandbox/seccomp/profiles.hpp` 声明 `register_<名称>_profiles()`。
3. 在 `register_all.cpp` 中调用。
4. 将 `.cpp` 加入 `Makefile` / `CMakeLists.txt`。
5. 在 `configs/languages.yaml` 中设置 `run.seccomp: "<名称>"`。

示例：

```cpp
int profile_ruby(const std::string&) {
    Context ctx(SCMP_ACT_ALLOW);
    apply_deny_network(ctx);
    apply_deny_process_create(ctx, /*deny_clone=*/true);
    apply_deny_kill(ctx);
    ctx.load();
    return 0;
}
```
