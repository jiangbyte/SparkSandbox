# SparkSandbox

[![Version](https://img.shields.io/badge/version-0.1.0-blue)](./spark_sandbox/__init__.py)
[![License](https://img.shields.io/badge/license-MIT-green)](./LICENSE)
[![Platform](https://img.shields.io/badge/platform-Linux-lightgrey)](#)
[![C++](https://img.shields.io/badge/C%2B%2B-20-00599C?logo=cplusplus)](#)
[![Python](https://img.shields.io/badge/Python-3.10%2B-3776AB?logo=python&logoColor=white)](#)
[![FastAPI](https://img.shields.io/badge/FastAPI-0.110%2B-009688?logo=fastapi&logoColor=white)](#)

隔离执行用户代码的 HTTP 沙箱：编译 / 运行，返回 stdout、stderr、资源用量与执行状态；支持多测例、checker、interactive pipeline、文件仓与 SSE 流式输出。

| 层 | 实现 | 职责 |
|----|------|------|
| 引擎 | C++20 `sparksandbox`（`src/`） | namespaces、cgroup、seccomp、fork/wait、状态分类、interactive |
| 编排 | FastAPI `spark_sandbox` | HTTP、语言表、worker 池、CompileCache、FileStore、多测例并行 |

运行时路径：`routes` → `Orchestrator.run_limited` → `SandboxWorkerPool.borrow` → 常驻 `sparksandbox worker`（NDJSON：`judge` / `interactive`）。

## 执行状态

与 `spark_sandbox.types.Status` / 引擎分类一致：

| 值 | 含义 |
|----|------|
| `succeeded` | 正常结束 |
| `compile_failed` | 编译失败 |
| `runtime_error` | 运行异常 |
| `time_limit_exceeded` | 超时 |
| `memory_limit_exceeded` | 超内存 |
| `output_limit_exceeded` | 输出超限 |
| `security_violation` | seccomp / 安全策略拦截 |
| `internal_error` | 内部错误 |

进程结果另含 `stage`：`none` / `compile` / `run`。

## 语言

命令、环境变量与 seccomp 名在 [`configs/languages.yaml`](configs/languages.yaml)；对外暴露由各服务 YAML 的 `enabled_languages` 决定。

| 配置 | 启用 KEY |
|------|----------|
| `default.yaml` / `dev.yaml` / 代码默认 | `c11` `cpp17` `python3` `java17` `go` `nodejs` |
| `docker.yaml`（容器默认） | 上述 + `rust` `sql_sqlite` |
| YAML 已定义、默认未启用 | `sql_mysql` `sql_sqlserver`（需客户端；请求 `variables` 注入连接参数） |

引擎已注册 seccomp 名：`none`、`c_cpp`、`c_cpp_file_io`、`general`、`golang`、`node`、`sql_client`（`none` 表示不装过滤器）。

### 添加语言

1. 在 `languages.yaml` 增加条目，`compile.seccomp` / `run.seccomp` 填已注册名。
2. 不够则按 [`docs/seccomp.md`](docs/seccomp.md) 在 `src/seccomp/profiles/` 注册新族并重编引擎。
3. 把 KEY 写入目标配置的 `enabled_languages`；主机或 base 镜像安装对应工具链。

远程 SQL 语言设 `isolate_network: false`；连接用请求体 `variables`：`db_host` `db_port` `db_user` `db_password` `db_name`。

## Docker

两层镜像：工具链在 **base**，日常改代码只重建 **server**。

```bash
# 一次：python3 / gcc / g++ / jdk17 / go / node / rustc / sqlite3 / libseccomp2
bash scripts/build_base.sh
# 默认标签 spark-sandbox:base；覆盖：BASE_IMAGE=my/base:1 bash scripts/build_base.sh

docker build --pull=false --build-arg BASE_IMAGE=spark-sandbox:base \
  -f scripts/Dockerfile.server -t spark-sandbox:server .

# 生产隔离需要特权 + 宿主机 cgroup 命名空间
docker run --rm --privileged --cgroupns=host -p 8080:8080 spark-sandbox:server
```

镜像内：`SPARK_SANDBOX_BINARY=/usr/local/bin/sparksandbox`，`SPARK_SANDBOX_CONFIG=/app/configs/docker.yaml`。

一键 e2e（无 base 时会先构建）：

```bash
bash scripts/docker_e2e.sh
```

## 本地开发

依赖：Linux（推荐 WSL）+ `g++`（C++20）+ `libseccomp` + `pkg-config` + Python 3.10+。

```bash
make
python3 -m venv .venv && .venv/bin/pip install -r requirements.txt
export SPARK_SANDBOX_BINARY=./build/sparksandbox
export SPARK_SANDBOX_CONFIG=configs/dev.yaml
export PYTHONPATH=.
.venv/bin/python -m spark_sandbox --host 127.0.0.1 --port 8080
```

或 `make run`（默认 `configs/dev.yaml`）。

`dev.yaml` 关闭 `isolation.enable_namespaces` 与 `cgroup.enabled`，便于无特权开发；引擎仍可按语言安装 seccomp。也可用 `SPARK_SANDBOX_DISABLE_ISOLATION=1` 强制关隔离。

内置客户端：`spark_sandbox.client.SparkSandboxClient`（同步 / 异步）。

## API

约定：**仅 GET / POST**（删除文件用 `POST /v1/files/delete`）。配置了 `auth_token` 或 `SPARK_SANDBOX_AUTH_TOKEN` 时，**写接口**需 `Authorization: Bearer <token>`；`/health` `/version` `/languages` `/metrics` 不鉴权。

| 方法 | 路径 | 作用 |
|------|------|------|
| GET | `/v1/health` | 健康；含 `pool`、`compile_cache` 统计 |
| GET | `/v1/version` | `name` + `version` |
| GET | `/v1/languages` | `keys` + 公开元数据 |
| GET | `/v1/metrics` | Prometheus 文本（`enable_metrics=false` 时 404） |
| POST | `/v1/run` | 单次编译运行（字段 `code`） |
| POST | `/v1/run/stream` | SSE 流式（见下） |
| POST | `/v1/run_cases` | 多测例（字段 `source`；可选 `checker`） |
| POST | `/v1/run_cases/batch` | `submissions[]` 提交级有界并行 |
| POST | `/v1/run_pipeline` | `mode=checker` \| `interactive` |
| POST | `/v1/exec` | 底层顺序执行多条命令 |
| GET | `/v1/files` | 文件仓元数据列表 |
| POST | `/v1/files` | 单文件上传 |
| POST | `/v1/files/batch` | 批量上传 |
| POST | `/v1/files/bundle` | 测例包 zip/tar → 解包入库 |
| GET | `/v1/files/{file_id}` | 下载 |
| POST | `/v1/files/delete` | 删除（body: `file_id`） |

多数执行接口支持 JSON 或 **multipart**（表单字段 `payload` = JSON + 文件字段）。

### `/v1/run`

主要请求字段：`language` `code` `stdin` `files` `fetch_files` `limits` `compile_limits` `result_policy` `output_mode` `max_stdout_bytes` `max_stderr_bytes` `session_id` `variables`。

响应含 `status`、`compile` / `run`（`ProcessResult`）、stdout/stderr（或 `*_file_id` / `*_preview`）、`feedback`、`session_id`。

### `/v1/run/stream`（SSE）

事件名（`event:`）：`compile_start` → `compile_done` → 运行中 `stdout` / `stderr` → `metrics` → `done`；失败可为 `error`。与 `/run` 共享准入 Semaphore。

### 多测例 / pipeline

- 测例字段：`stdin` `stdin_file_id` `input_file_id` `answer_file_id` `files`；也可 `case_bundle_file_id`
- `result_policy`：`auto` \| `inline` \| `file_id` \| `summary`（大输出可进 FileStore；响应路径脱敏）
- `checker` / `interactor`：按规格编译运行，返回进程结果与原始 `exit_code`
- `interactive`：引擎双向 pipe，两侧结果一并返回

```bash
curl -s http://127.0.0.1:8080/v1/run -H 'Content-Type: application/json' \
  -d '{"language":"python3","code":"print(input())","stdin":"hi"}'
```

## 配置

| 文件 | 用途 |
|------|------|
| [`configs/default.yaml`](configs/default.yaml) | 完整默认（注释最全；隔离开） |
| [`configs/dev.yaml`](configs/dev.yaml) | 本机 / WSL（关 namespaces / cgroup） |
| [`configs/docker.yaml`](configs/docker.yaml) | 容器（隔离开；多启用 rust / sql_sqlite） |
| [`configs/languages.yaml`](configs/languages.yaml) | 语言编译 / 运行命令与 seccomp |

环境变量（见 `spark_sandbox/config.py`，覆盖 YAML）：

| 变量 | 含义 |
|------|------|
| `SPARK_SANDBOX_CONFIG` | 服务 YAML 路径 |
| `SPARK_SANDBOX_BINARY` | 引擎二进制 |
| `SPARK_SANDBOX_HOST` / `SPARK_SANDBOX_PORT` | 监听地址 |
| `SPARK_SANDBOX_AUTH_TOKEN` | Bearer token |
| `SPARK_SANDBOX_DISABLE_ISOLATION` | `1` 关 namespaces + cgroup |
| `SPARK_SANDBOX_MAX_CONCURRENCY` | HTTP 准入并发 |
| `SPARK_SANDBOX_WORKER_POOL_SIZE` | 常驻 worker 数 |
| `SPARK_SANDBOX_CASE_PARALLELISM` | 单次多测例并行上限 |
| `SPARK_SANDBOX_BATCH_PARALLELISM` | batch 提交并行 |
| `SPARK_SANDBOX_ALLOW_EMERGENCY_WORKER` | 池耗尽时是否临时拉起 worker |
| `SPARK_SANDBOX_MAX_QUEUE_WAIT_SECONDS` | 借 worker 排队硬超时 |
| `SPARK_SANDBOX_ENABLE_METRICS` | 是否暴露 `/v1/metrics` |

## 测试

```bash
export SPARK_SANDBOX_BINARY=./build/sparksandbox
PYTHONPATH=. .venv/bin/python -m pytest tests/ -q

# 多语言 / 文件 / 并发
PYTHONPATH=. .venv/bin/python -m pytest tests/test_capability_suite.py -v

# TLE/OLE、路径穿越、fork/网络/写盘等
PYTHONPATH=. .venv/bin/python -m pytest tests/test_security_boundaries.py -v

# 对已启动服务
SPARK_SANDBOX_BASE_URL=http://127.0.0.1:8080 PYTHONPATH=. \
  .venv/bin/python scripts/smoke_languages.py
SPARK_SANDBOX_BASE_URL=http://127.0.0.1:8080 PYTHONPATH=. \
  .venv/bin/python scripts/bench_languages.py --out /tmp/bench_langs.json
PYTHONPATH=. .venv/bin/python scripts/bench_http.py \
  --base-url http://127.0.0.1:8080 --out /tmp/bench.json
```

`make test`：编译引擎 + 单元测试 + smoke + HTTP 集成。

## 目录

```
configs/           服务与语言 YAML
include/ src/      C++ 引擎、seccomp profiles
spark_sandbox/     server / orchestrator / engine / client
scripts/           Dockerfile.base|server、e2e、smoke、bench
tests/             pytest 与能力 / 安全套件
docs/seccomp.md    seccomp 组织说明
```

## License

MIT
