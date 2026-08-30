# SparkSandbox HTTP API

独立部署的 **HTTP 执行服务**接口说明：传参、出参、状态码与服务配置。  
对接方用任意语言自行发 HTTP；开启验签时须**自行实现** HMAC（本仓库不提供对外客户端/SDK）。  
返回编译/运行状态、stdout/stderr、资源用量以及进程的原始 `exit_code`（含 checker / interactor）。

- 协议：HTTP/1.1，JSON（`application/json`）或 multipart
- 方法约定：**仅 GET / POST**（删除用 `POST /v1/files/delete`）
- 前缀：`/v1`
- 交互式文档：服务启动后访问 `/docs`（OpenAPI）

---

## 1. 鉴权（HMAC 验签）

由 `signing_enabled` 控制（默认关闭）。开启后，受保护接口必须带三个头，否则 **401**。

| Header | 含义 |
|--------|------|
| `X-Spark-Timestamp` | Unix 秒；须在 `auth_skew_seconds`（默认 300）内 |
| `X-Spark-Nonce` | 一次性随机串；TTL 内不可复用 |
| `X-Spark-Signature` | `hex(HMAC-SHA256(secret, canonical))` |

Canonical（`\n` 分隔，仅两行）：

```
{timestamp}
{nonce}
```

证明持有密钥 + 新鲜度/防重放；**不绑定** METHOD、PATH、body。

| 须验签 | 公开（永不要求验签） |
|--------|----------------------|
| `POST /v1/run` | `GET /` |
| `POST /v1/run/stream` | `GET /v1/health` |
| `POST /v1/run_cases` | `GET /v1/version` |
| `POST /v1/run_cases/batch` | `GET /v1/languages` |
| `POST /v1/run_pipeline` | `GET /v1/metrics` |
| `POST /v1/exec` | |
| `GET/POST /v1/files*` | |

详细算法与示例见 [README · 请求验签](../README.md#请求验签可选可开关)。

### 1.1 主动心跳上报（出站）

非入站 API。开启后服务按间隔向 `heartbeat_url` 发 `POST`：三个 `X-Spark-*` HMAC 头 + **AES-256-GCM 加密 body**（密钥由 `signing_secret` 派生），与 `signing_enabled` 无关。开启时须配置 `heartbeat_url` + `signing_secret`。

| 键 | 环境变量 | 默认 |
|----|----------|------|
| `heartbeat_enabled` | `SPARK_SANDBOX_HEARTBEAT_ENABLED` | `false` |
| `heartbeat_url` | `SPARK_SANDBOX_HEARTBEAT_URL` | `""` |
| `heartbeat_interval_seconds` | `SPARK_SANDBOX_HEARTBEAT_INTERVAL_SECONDS` | `30`（最小 5） |

线上 body 信封：`{ "v": 1, "alg": "A256GCM", "iv": "<b64>", "ciphertext": "<b64>" }`（无业务明文）。

解密：密钥 `SHA256("spark-sandbox-heartbeat-aes256-v1" || 0x00 || utf8(secret))`；AAD = `utf8(X-Spark-Timestamp)`；AES-GCM 解密后得 JSON 明文。

明文主要字段（解密后完整结构，与加密前一致；文档示例勿当缩减）：

| 字段 | 说明 |
|------|------|
| `service` / `version` / `status` | 服务标识 |
| `started_at` / `sent_at` / `uptime_seconds` | 启动与上报时间 |
| `node` | `hostname` `pid` `platform` `platform_release` `arch` `python` `ips` `primary_ip` |
| `listen` | 配置的监听 `host` / `port` |
| `capacity` | `max_concurrency`、`worker_pool_size` |
| `resources` | `cpu_count`、`load_avg_*`、`memory_*`、`process_rss_bytes` / `process_vms_bytes`（Linux） |
| `pool` / `compile_cache` | 同 `/v1/health` 完整统计 |
| `languages` | 同 `/v1/languages`：`keys` + 公开元数据列表 |

单次超时 5s，失败仅日志，下一轮继续。无密钥无法读明文；推荐先验签再解密。

---

## 2. 通用约定

### 2.1 内容类型

| Content-Type | 用法 |
|--------------|------|
| `application/json` | 请求体为 JSON |
| `multipart/form-data` | 字段 `payload` = JSON 字符串；其余文件字段见 §11 |

### 2.2 HTTP 状态码

| 码 | 含义 |
|----|------|
| 200 | 业务处理完成（**执行失败仍可能是 200**，看响应体 `status`） |
| 400 | 参数非法、路径穿越、SandboxError 等 |
| 401 | 验签失败 / 缺头 / 重放 / 时间戳超窗 |
| 404 | 如 metrics 关闭、文件不存在 |
| 413 | 上传超限 |
| 503 | 编排器未就绪；或 `signing_enabled` 但密钥缺失（运行时） |

### 2.3 执行状态 `status`

顶层或 `compile` / `run` / 测例上的状态字符串：

| 值 | 含义 |
|----|------|
| `succeeded` | 正常结束 |
| `compile_failed` | 编译失败 |
| `runtime_error` | 运行异常（含非零退出、非法 syscall 等，视分类） |
| `time_limit_exceeded` | CPU/墙钟超时 |
| `memory_limit_exceeded` | 超内存 |
| `output_limit_exceeded` | 输出超限 |
| `security_violation` | 安全策略拦截 |
| `internal_error` | 沙箱内部错误 |

`stage`：`none` | `compile` | `run`。

### 2.4 `ProcessResult`（编译/运行进程）

| 字段 | 类型 | 说明 |
|------|------|------|
| `status` | string | 见上表 |
| `stage` | string | `none` / `compile` / `run` |
| `cpu_time_ms` | int | CPU 时间 |
| `real_time_ms` | int | 墙钟时间 |
| `memory_bytes` | int | 峰值内存（实现相关） |
| `signal` | int | 信号；无则 0 |
| `exit_code` | int | 进程退出码 |
| `error_code` | string | 可选机器可读码 |
| `message` | string | 人类可读说明（如 `compile cache hit`） |

### 2.5 `Limits`

请求可省略；省略时用服务端 `default_limits` / `default_compile_limits`。`-1` 表示该项不限制（引擎语义）。

| 字段 | 类型 | 默认（API 模型） | 说明 |
|------|------|------------------|------|
| `cpu_time_ms` | int | 1000 | CPU 时间限制 |
| `real_time_ms` | int | 3000 | 墙钟限制 |
| `memory_bytes` | int | 268435456 (256MiB) | 内存 |
| `stack_bytes` | int | 134217728 (128MiB) | 栈 |
| `processes` | int | 32 | 进程/线程数（NPROC / cgroup pids） |
| `output_bytes` | int | 1048576 (1MiB) | 单文件写出上限（RLIMIT_FSIZE）及输出判定 |

语言 YAML 可为某语言覆盖（如 Java `processes`、Rust 编译 `output_bytes`）。

### 2.6 `result_policy` / 输出字段

| `result_policy` | 行为 |
|-----------------|------|
| `auto` | 小输出内联；超过 `inline_output_limit` 则改存 file_id 或摘要 |
| `inline` | 尽量内联；过大可能截断或转存（实现按配置） |
| `file_id` | 大输出写入 FileStore，响应给 `stdout_file_id` / `stderr_file_id` |
| `summary` | 仅预览：`stdout_preview` / `stderr_preview` + 字节数 |

常见输出相关字段：

| 字段 | 说明 |
|------|------|
| `stdout` / `stderr` | 内联文本（可能为空） |
| `stdout_file_id` / `stderr_file_id` | 文件仓 id，用 `GET /v1/files/{id}` 下载 |
| `stdout_preview` / `stderr_preview` | 摘要预览 |
| `stdout_truncated` / `stderr_truncated` | 是否截断 |
| `stdout_bytes` / `stderr_bytes` | 原始字节长度 |
| `feedback` | 面向 LLM 的摘要：`status` `signal` `exit_code` `stderr_tail` `message` |

路径类字段会做脱敏（工作区、文件仓等替换为占位符）。

### 2.7 `FileRef` / `files`

```json
{
  "files": {
    "data.txt": "hello",
    "bin.dat": { "file_id": "uuid-from-upload" },
    "raw.bin": { "content": "aGVsbG8=", "base64": true }
  }
}
```

| 形式 | 含义 |
|------|------|
| `string` | 工作区内相对路径对应的文本内容 |
| `{ "file_id" }` | 从文件仓拷贝到工作区 |
| `{ "content", "base64"? }` | 内联；`base64=true` 时 content 为 Base64 |

相对路径禁止 `..` 逃逸，否则 400。

---

## 3. `GET /v1/health`

**验签：否**

**响应 200**

```json
{
  "status": "ok",
  "version": "0.1.0",
  "pool": {
    "pool_size": 4,
    "available_count": 4,
    "total_count": 4,
    "active_count": 0,
    "borrow_count": 0,
    "borrow_avg_wait_ms": 0,
    "borrow_last_wait_ms": 0,
    "borrow_max_wait_ms": 0,
    "waiting_count": 0,
    "emergency_count": 0,
    "queue_timeout_count": 0,
    "replaced_count": 0
  },
  "compile_cache": {
    "enabled": true,
    "entries": 0,
    "total_bytes": 0,
    "hits": 0,
    "misses": 0
  }
}
```

---

## 4. `GET /v1/version`

**验签：否**

```json
{ "version": "0.1.0", "name": "SparkSandbox" }
```

---

## 5. `GET /v1/languages`

**验签：否**

返回当前 `enabled_languages` 对应条目（不含密钥类信息）。

```json
{
  "keys": ["c11", "cpp17", "python3", "..."],
  "languages": [
    {
      "id": "python3",
      "label": "Python 3",
      "source_filename": "main.py",
      "exe_filename": "main.py"
    }
  ]
}
```

具体字段以 `languages.list_public()` 为准。

---

## 6. `GET /v1/metrics`

**验签：否**  
`enable_metrics=false` 时 **404**。响应为 Prometheus 文本。

---

## 7. `POST /v1/run`

**验签：是（开启时）**  
单次编译 + 运行。

### 请求体

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `language` | string | 是 | 如 `python3` `cpp17` |
| `code` | string | 是 | 源码 |
| `stdin` | string | 否 | 标准输入 |
| `files` | object | 否 | 附加文件，见 §2.7 |
| `fetch_files` | string[] | 否 | 运行后从工作区取回的相对路径列表 |
| `limits` | Limits | 否 | 运行限制 |
| `compile_limits` | Limits | 否 | 编译限制 |
| `result_policy` | string | 否 | 默认 `auto` |
| `output_mode` | string | 否 | `full` / `preview` / `file_id`（兼容字段，优先配合 policy） |
| `max_stdout_bytes` | int | 否 | 可选输出上限覆盖 |
| `max_stderr_bytes` | int | 否 | 同上 |
| `session_id` | string | 否 | 会话/追踪 id，原样回传 |
| `variables` | object | 否 | 字符串字典；展开进语言命令（如 SQL `db_host`） |

### 响应体

| 字段 | 类型 | 说明 |
|------|------|------|
| `status` | string | 总体状态（多取 compile/run 中更“失败”的一侧） |
| `message` | string | 说明 |
| `compiler_output` | string | 编译器 stdout/stderr 合并文本 |
| `compile` | ProcessResult | 编译阶段 |
| `run` | ProcessResult | 运行阶段 |
| `stdout` / `stderr` | string | 内联输出 |
| `files` | object | `fetch_files` 取回内容 |
| `stdout_file_id` 等 | | 见 §2.6 |
| `feedback` | object | LLM 摘要 |
| `session_id` | string \| null | 回传 |

### 示例

```bash
curl -s http://127.0.0.1:8080/v1/run \
  -H 'Content-Type: application/json' \
  -d '{"language":"python3","code":"print(input())","stdin":"hi"}'
```

```json
{
  "status": "succeeded",
  "message": "",
  "compiler_output": "",
  "compile": { "status": "succeeded", "stage": "compile", "...": "..." },
  "run": { "status": "succeeded", "stage": "run", "exit_code": 0, "...": "..." },
  "stdout": "hi\n",
  "stderr": "",
  "files": {},
  "result_policy": "inline",
  "feedback": {
    "status": "succeeded",
    "signal": 0,
    "exit_code": 0,
    "stderr_tail": "",
    "message": ""
  },
  "session_id": null
}
```

---

## 8. `POST /v1/run/stream`

**验签：是（开启时）**  
请求体与 `/v1/run` 相同（`RunRequest`）。响应：`Content-Type: text/event-stream`。

### SSE 事件

| `event` | `data` 要点 |
|---------|-------------|
| `compile_start` | 开始编译 |
| `compile_done` | 编译结果 |
| `stdout` / `stderr` | 运行中增量或分片 |
| `metrics` | 资源用量片段 |
| `done` | 最终结果（结构接近 RunResponse） |
| `error` | 失败信息 |

与同步 `/run` 共享 HTTP 准入 Semaphore。

---

## 9. `POST /v1/run_cases`

**验签：是（开启时）**  
编译一次，对多组输入分别运行。可选挂 `checker`（返回其进程结果与原始 `exit_code`）。

### 请求体

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `language` | string | 是 | |
| `source` | string | 是 | 源码（注意字段名是 `source` 不是 `code`） |
| `cases` | Case[] | 否* | 测例列表；可与 bundle 二选一或组合 |
| `case_bundle_file_id` | string | 否 | 测例包 file_id（先 `/v1/files/bundle`） |
| `stop_on_first_error` | bool | 否 | 默认 `false` |
| `limits` | Limits | 否 | 默认运行限制 |
| `compile_limits` | Limits | 否 | |
| `case_parallelism` | int | 否 | 测例并行；会 clamp 到池大小 |
| `result_policy` | string | 否 | 默认 `auto` |
| `checker` | CheckerSpec | 否 | 特判程序 |
| `variables` | object | 否 | |

\* 无 `cases` 且无有效 bundle 时通常 400。

### Case 对象

| 字段 | 说明 |
|------|------|
| `case_id` | 可选业务 id |
| `stdin` | 内联标准输入 |
| `stdin_file_id` | 从文件仓读 stdin |
| `input_file_id` / `answer_file_id` | 供 checker 使用的输入/答案文件 |
| `files` | 本测例附加文件（路径 → 内容或约定格式） |
| `limits` | 覆盖本测例限制 |

### CheckerSpec

| 字段 | 说明 |
|------|------|
| `language` / `source` / `source_file_id` | 特判源码 |
| `argv` | 默认 `["./checker","input.txt","output.txt","answer.txt"]` |
| `limits` | 特判限制 |
| `seccomp` | 默认 `c_cpp_file_io` |

### 响应体

| 字段 | 说明 |
|------|------|
| `status` | 总体状态 |
| `message` | |
| `compiler_output` | |
| `compile` | ProcessResult |
| `cases` | `RunCaseResult[]` |
| `wall_time_ms` | 墙钟总耗时 |

### RunCaseResult

| 字段 | 说明 |
|------|------|
| `case_id` / `index` | 标识 |
| `status` / `message` | 本测例状态 |
| `stdout` / `stderr` | |
| `run` | 用户程序 ProcessResult |
| `checker` | 特判 ProcessResult（若有） |
| 输出策略字段 | 同 §2.6 |

---

## 10. `POST /v1/run_cases/batch`

**验签：是（开启时）**

### 请求

```json
{
  "submissions": [ { /* 同 RunCasesRequest */ }, { "...": "..." } ]
}
```

并行度受 `batch_parallelism` 限制。

### 响应

```json
{
  "results": [ { /* 同 RunCasesResponse */ } ]
}
```

顺序与 `submissions` 对齐。

---

## 11. `POST /v1/run_pipeline`

**验签：是（开启时）**

| 字段 | 说明 |
|------|------|
| `mode` | `checker` \| `interactive` |
| 其余 | 同 `run_cases`，另可有 `interactor` |

### InteractorSpec

| 字段 | 说明 |
|------|------|
| `language` / `source` / `source_file_id` | 交互器源码 |
| `argv` | 默认 `["./interactor","input.txt"]` |
| `limits` / `seccomp` | 默认 seccomp `c_cpp_file_io` |

`mode=interactive`：引擎双向 pipe；测例结果中可含 interactor 侧进程信息。  
响应在 `RunCasesResponse` 基础上多 `mode` 字段。

---

## 12. `POST /v1/exec`

**验签：是（开启时）**  
底层顺序执行多条命令（高级接口）。

### 请求

```json
{
  "cmds": [
    {
      "args": ["/usr/bin/python3", "-c", "print(1)"],
      "env": [],
      "stdin": null,
      "copy_in": {},
      "copy_out": [],
      "copy_out_cached": [],
      "limits": null,
      "seccomp": "none",
      "memory_limit_check_only": false,
      "stop_on_fail": true,
      "isolation": null,
      "cgroup": null
    }
  ]
}
```

| ExecCmd 字段 | 说明 |
|--------------|------|
| `args` | argv |
| `env` | `KEY=VALUE` 列表 |
| `stdin` | 字符串或 `{file_id}` 类结构 |
| `copy_in` | 工作区相对路径 → 内容 / FileRef |
| `copy_out` | 执行后读出路径 |
| `copy_out_cached` | 读出并写入文件仓，返回 file_id |
| `limits` | |
| `seccomp` | 已注册 profile 名 |
| `memory_limit_check_only` | 仅检查不设 RLIMIT_AS |
| `stop_on_fail` | 失败是否中止后续命令 |
| `isolation` / `cgroup` | 可选覆盖（对象形态与配置 YAML 对应） |

### 响应

```json
{
  "status": "succeeded",
  "results": [
    {
      "status": "succeeded",
      "message": "",
      "stdout": "1\n",
      "stderr": "",
      "run": { "...": "..." },
      "files": {},
      "file_ids": {}
    }
  ]
}
```

---

## 13. 文件仓

均 **须验签（开启时）**。

### `GET /v1/files`

列出元数据（id、名、大小、过期等，以实现为准）。

### `POST /v1/files`

`multipart/form-data`，字段名 `file`。

**响应**

```json
{ "file_id": "uuid", "name": "stdin.txt" }
```

### `POST /v1/files/batch`

多文件字段；受 `upload_max_batch_files` 限制。返回多个 file_id。

### `POST /v1/files/bundle`

上传 zip/tar 测例包；受 `upload_max_bundle_bytes` 限制。

**响应示例**

```json
{
  "bundle_name": "cases.zip",
  "file_count": 10,
  "cases": [ { "case_id": "...", "stdin_file_id": "...", "...": "..." } ]
}
```

解析出的结构可用于 `run_cases.case_bundle_file_id` 或展开 `cases`。

### `GET /v1/files/{file_id}`

下载原始字节。开启验签时同样只需带合法的 `X-Spark-*` 头。

### `POST /v1/files/delete`

```json
{ "file_id": "uuid" }
```

---

## 14. Multipart 约定

适用于多数执行接口（`/run`、`/run_cases` 等）：

| 表单字段 | 含义 |
|----------|------|
| `payload` | **必填**：JSON 字符串，结构同对应 Request 模型 |
| `file` / `files` | 入库，file_id 进入上传列表 |
| `source` / `code` | 无文件时可读入对应文本字段 |
| `bundle` | 测例包，设置 `case_bundle_file_id` |
| 其它文件字段名 | 作为工作区相对路径 `copy_in` |

上传个数/大小受 `upload_max_multipart_*` 约束。  
开启验签时同样只需带 `X-Spark-*` 头（不哈希 multipart body）。

---

## 15. 服务配置参考

配置文件：`configs/default.yaml` / `dev.yaml` / `docker.yaml`，由 `SPARK_SANDBOX_CONFIG` 指定；环境变量可覆盖部分项。

### 15.1 HTTP 与验签

| 键 | 环境变量 | 说明 |
|----|----------|------|
| `host` | `SPARK_SANDBOX_HOST` | 监听地址 |
| `port` | `SPARK_SANDBOX_PORT` | 端口 |
| `signing_enabled` | `SPARK_SANDBOX_SIGNING_ENABLED` | 是否强制验签 |
| `signing_secret` | `SPARK_SANDBOX_SIGNING_SECRET` | HMAC 密钥 |
| `auth_skew_seconds` | `SPARK_SANDBOX_AUTH_SKEW_SECONDS` | 时间戳偏差 |
| `heartbeat_enabled` | `SPARK_SANDBOX_HEARTBEAT_ENABLED` | 主动心跳开关 |
| `heartbeat_url` | `SPARK_SANDBOX_HEARTBEAT_URL` | 心跳接收 URL |
| `heartbeat_interval_seconds` | `SPARK_SANDBOX_HEARTBEAT_INTERVAL_SECONDS` | 间隔秒（最小 5） |

### 15.2 并发与池

| 键 | 环境变量 | 说明 |
|----|----------|------|
| `max_concurrency` | `SPARK_SANDBOX_MAX_CONCURRENCY` | HTTP 准入 |
| `worker_pool_size` | `SPARK_SANDBOX_WORKER_POOL_SIZE` | 常驻引擎进程 |
| `case_parallelism` | `SPARK_SANDBOX_CASE_PARALLELISM` | 多测例默认并行 |
| `batch_parallelism` | `SPARK_SANDBOX_BATCH_PARALLELISM` | batch 提交并行 |
| `borrow_timeout` | | 借 worker 超时（秒） |
| `max_queue_wait_seconds` | `SPARK_SANDBOX_MAX_QUEUE_WAIT_SECONDS` | 排队硬超时 |
| `allow_emergency_worker` | `SPARK_SANDBOX_ALLOW_EMERGENCY_WORKER` | 是否应急 fork |
| `request_timeout` | | 引擎 RPC 墙钟；0=不额外限制 |

### 15.3 输出与存储

| 键 | 说明 |
|----|------|
| `capture_output_limit` | 读入内存的 stdout/stderr 上限 |
| `inline_output_limit` | auto/inline 转存阈值 |
| `output_preview_bytes` | summary 预览长度 |
| `workspace_root` | 临时工作区根 |
| `file_store_root` / `file_store_max_bytes` / `file_store_ttl_seconds` | 文件仓 |
| `upload_max_file_bytes` 等 | 上传限制 |
| `compile_cache_*` | 编译缓存 |
| `enable_metrics` | `SPARK_SANDBOX_ENABLE_METRICS` |
| `binary` | `SPARK_SANDBOX_BINARY` |
| `enabled_languages` | 对外语言 KEY 列表 |
| `languages_file` | 语言 YAML 路径 |

### 15.4 隔离与 cgroup

| 键 | 说明 |
|----|------|
| `isolation.enable_namespaces` | 总开关 |
| `isolation.isolate_network` 等 | 网络/IPC/UTS 等 |
| `isolation.rootfs_path` / `use_pivot_root` | rootfs |
| `cgroup.enabled` / `version` / `base_path` | cgroup 限制 |

`SPARK_SANDBOX_DISABLE_ISOLATION=1` 强制关闭 namespaces + cgroup（开发用）。

### 15.5 默认 Limits

| 键 | 用途 |
|----|------|
| `default_limits` | 运行默认 |
| `default_compile_limits` | 编译默认（勿误用过短运行限制） |

---

## 16. 语言与 seccomp（摘要）

- 命令表：[`configs/languages.yaml`](../configs/languages.yaml)
- 已注册 seccomp：`none` `c_cpp` `c_cpp_file_io` `general` `golang` `node` `sql_client`
- YAML 只能引用已注册名；新 profile 在 `src/seccomp/profiles/` 实现并注册后重编引擎
- 远程 SQL：`isolate_network: false` + 请求 `variables`：`db_host` `db_port` `db_user` `db_password` `db_name`

---

## 17. 对接说明

本项目是**单独的 HTTP 服务**：部署后只暴露 REST/SSE，**不对外提供客户端库**。  
业务侧需自行：

1. 按本文档构造 JSON / multipart 请求；
2. 若 `signing_enabled=true`，按 §1 自行计算 HMAC 并附加三个 `X-Spark-*` 头；
3. 解析响应中的 `status`、stdout/stderr、`compile`/`run`、资源字段等。

参考实现（任意语言均可照此移植）：

```python
import hashlib
import hmac
import json
import time
import uuid

import httpx

secret = "your-secret"
body = json.dumps({"language": "python3", "code": "print(1)"}).encode()
ts, nonce = str(int(time.time())), uuid.uuid4().hex
canonical = f"{ts}\n{nonce}"
sig = hmac.new(secret.encode(), canonical.encode(), hashlib.sha256).hexdigest()
httpx.post(
    "http://127.0.0.1:8080/v1/run",
    content=body,
    headers={
        "Content-Type": "application/json",
        "X-Spark-Timestamp": ts,
        "X-Spark-Nonce": nonce,
        "X-Spark-Signature": sig,
    },
)
```

关验签时去掉三个 `X-Spark-*` 头即可。仓库内 `spark_sandbox.client` / `signing` 仅供本仓库测试，**不是对外交付物**。
