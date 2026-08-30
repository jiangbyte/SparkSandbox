# SparkSandbox

Linux HTTP 代码沙箱：隔离编译/运行，返回 stdout/stderr、资源用量与执行状态。  
不做 OJ 判题（AC/WA）；比对与得分由业务层完成。

| 层 | 技术 |
|----|------|
| 引擎 | C++ `sparksandbox`（namespace / cgroup / seccomp） |
| 编排 | FastAPI + worker 进程池 |
| 语言 | [`configs/languages.yaml`](configs/languages.yaml) 配置驱动 |

## 职责边界

| 沙箱 | 业务层 |
|------|--------|
| 编译 / 运行 / checker·interactor | 答案比对与得分 |
| 资源限制与隔离 | 题目与测例管理 |
| 执行状态与原始 `exit_code` | 特判结论映射 |

## 执行状态

| 值 | 含义 |
|----|------|
| `succeeded` | 正常结束 |
| `compile_failed` | 编译失败 |
| `runtime_error` | 运行异常 |
| `time_limit_exceeded` | 超时 |
| `memory_limit_exceeded` | 超内存 |
| `output_limit_exceeded` | 输出超限 |
| `security_violation` | 安全拦截 |
| `internal_error` | 内部错误 |

## 语言

命令与 seccomp 名写在 `configs/languages.yaml`；服务配置里 `enabled_languages` 决定对外启用。

Docker 默认启用：`c11` `cpp17` `python3` `java17` `go` `nodejs` `rust` `sql_sqlite`。  
YAML 中另有 `sql_mysql` / `sql_sqlserver`（默认不启用；需客户端 + 请求 `variables`）。

已注册 seccomp：`none` `c_cpp` `c_cpp_file_io` `general` `golang` `node` `sql_client`。

### 添加语言

1. 在 `languages.yaml` 增加条目，`run.seccomp` / `compile.seccomp` 填已注册名。
2. 不够则按 [`docs/seccomp.md`](docs/seccomp.md) 在 `src/seccomp/profiles/` 加族、重编引擎。
3. 写入 `enabled_languages`；base/镜像安装对应编译器或客户端。

远程 SQL：`isolate_network: false`，连接参数用请求 `variables`：`db_host` `db_port` `db_user` `db_password` `db_name`。

## Docker

两层镜像：语言工具链在 **base**，日常改代码只重建 **server**。

```bash
# 一次：语言环境（gcc/g++/jdk/go/node/rustc/sqlite3/python）
bash scripts/build_base.sh
# 标签默认 spark-sandbox:base

# 日常：引擎 + Python 编排 + 配置
docker build --pull=false --build-arg BASE_IMAGE=spark-sandbox:base \
  -f scripts/Dockerfile.server -t spark-sandbox:server .

docker run --rm --privileged --cgroupns=host -p 8080:8080 spark-sandbox:server
```

容器需 `--privileged --cgroupns=host`（namespace + cgroup）。配置默认 [`configs/docker.yaml`](configs/docker.yaml)。

一键 e2e（无 base 时会先构建）：

```bash
bash scripts/docker_e2e.sh
```

## 本地开发

要求：Linux（推荐 WSL Debian）+ 已编引擎。

```bash
make
python3 -m venv .venv && .venv/bin/pip install -r requirements.txt
export SPARK_SANDBOX_BINARY=./build/sparksandbox
export SPARK_SANDBOX_CONFIG=configs/dev.yaml
export PYTHONPATH=.
.venv/bin/python -m spark_sandbox --host 127.0.0.1 --port 8080
```

`configs/dev.yaml` 关闭 namespace/cgroup，便于无特权开发；seccomp 仍由引擎安装。

## API

仅 GET / POST。鉴权：配置 `auth_token` 或环境变量 `SPARK_SANDBOX_AUTH_TOKEN`（Bearer）。

| 方法 | 路径 | 作用 |
|------|------|------|
| GET | `/v1/health` | 健康 / 池状态 |
| GET | `/v1/version` | 版本 |
| GET | `/v1/languages` | 已启用语言 |
| GET | `/v1/metrics` | Prometheus |
| POST | `/v1/run` | 单次编译运行 |
| POST | `/v1/run/stream` | SSE（`compile_start` / `stdout` / `stderr` / `done`） |
| POST | `/v1/run_cases` | 多测例 |
| POST | `/v1/run_cases/batch` | 批量多测例 |
| POST | `/v1/run_pipeline` | `checker` / `interactive` |
| POST | `/v1/exec` | 底层命令序列 |
| GET/POST | `/v1/files`… | 文件仓；删除用 `POST /v1/files/delete` |

常用字段：

- 测例：`stdin` / `stdin_file_id` / `files` / `case_bundle_file_id`
- 结果：`result_policy` = `auto` \| `inline` \| `file_id` \| `summary`；路径脱敏
- 上传：multipart = `payload`（JSON）+ 文件字段
- LLM：`feedback`、`session_id`；pipeline 返回 checker/interactor 的原始 `exit_code`

```bash
curl -s http://127.0.0.1:8080/v1/run -H 'Content-Type: application/json' \
  -d '{"language":"python3","code":"print(input())","stdin":"hi"}'
```

## 配置

| 文件 | 用途 |
|------|------|
| `configs/default.yaml` | 完整默认 |
| `configs/dev.yaml` | 本机开发（隔离关） |
| `configs/docker.yaml` | 容器（隔离开） |
| `configs/languages.yaml` | 语言命令与 seccomp |

| 环境变量 | 含义 |
|----------|------|
| `SPARK_SANDBOX_CONFIG` | 服务 YAML |
| `SPARK_SANDBOX_BINARY` | 引擎路径 |
| `SPARK_SANDBOX_AUTH_TOKEN` | Bearer token |
| `SPARK_SANDBOX_DISABLE_ISOLATION` | `1` 关闭 isolation |
| `SPARK_SANDBOX_MAX_CONCURRENCY` | HTTP 准入 |
| `SPARK_SANDBOX_WORKER_POOL_SIZE` | worker 数 |
| `SPARK_SANDBOX_CASE_PARALLELISM` | 测例并行上限 |
| `SPARK_SANDBOX_BATCH_PARALLELISM` | batch 并行 |

## 测试

```bash
export SPARK_SANDBOX_BINARY=./build/sparksandbox
PYTHONPATH=. .venv/bin/python -m pytest tests/ -q

# HTTP 能力（多语言 / 文件 / 并发）
PYTHONPATH=. .venv/bin/python -m pytest tests/test_capability_suite.py -v

# 边界与危害行为（TLE/OLE、路径穿越、fork/网络/写盘）
PYTHONPATH=. .venv/bin/python -m pytest tests/test_security_boundaries.py -v

# 对已启动服务：全语言冒烟 + 按语言性能 + HTTP 基准
SPARK_SANDBOX_BASE_URL=http://127.0.0.1:8080 PYTHONPATH=. \
  .venv/bin/python scripts/smoke_languages.py
SPARK_SANDBOX_BASE_URL=http://127.0.0.1:8080 PYTHONPATH=. \
  .venv/bin/python scripts/bench_languages.py --out /tmp/bench_langs.json
PYTHONPATH=. .venv/bin/python scripts/bench_http.py \
  --base-url http://127.0.0.1:8080 --out /tmp/bench.json
```

## 目录速览

```
configs/           服务与语言 YAML
include/ src/      C++ 引擎与 seccomp
spark_sandbox/     FastAPI 编排
scripts/           Dockerfile.base / Dockerfile.server / e2e / bench
tests/             单测与能力 / 安全套件
docs/seccomp.md    seccomp 族说明
```

## License

MIT
