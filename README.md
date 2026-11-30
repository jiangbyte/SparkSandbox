<div align="center">

# light-sandbox

**基于 go-zero 的自研 Linux 代码沙箱**

OJ 判题 · LLM 代码执行 · HTTP + gRPC 单二进制 · 不依赖 Docker / criyle / 第三方沙箱库

> 本仓库 `main` 为 Go 重写版。旧版（Python 编排 + C++ 引擎 FastAPI 服务）保留在 [`py-version`](https://github.com/jiangfolio/light-sandbox/tree/py-version) 分支，仅供参考，不再作为默认开发线。


[![Go](https://img.shields.io/badge/Go-1.27+-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![go-zero](https://img.shields.io/badge/go--zero-1.9.2-blue)](https://go-zero.dev/)
[![gRPC](https://img.shields.io/badge/gRPC-supported-244c5a?logo=grpc&logoColor=white)](https://grpc.io/)
[![Platform](https://img.shields.io/badge/Platform-Linux-FCC624?logo=linux&logoColor=black)](https://kernel.org/)

</div>

---

## 特性

| 能力 | 说明 |
| --- | --- |
| 强隔离 | user / mount / pid / ipc / uts / net namespace + cgroup v1/v2/hybrid + rlimit + seccomp |
| 双协议 | HTTP `/api/v1/*` + gRPC `sandbox.Sandbox`，同一引擎 |
| 同步 / 异步 | `POST /run` 同步；`POST /tasks` 轮询，可选终态 `callback_url` 推送 |
| 多语言 | python3 / C / C++ / Java / Go / Node；也支持自定义 `command` |
| 多测点 | `test_cases` 编译一次、按点运行；`stop_on_fail` 可短路 |
| 签名鉴权 | 类微信 HMAC（header / body / query）；密钥不出站；禁 Bearer |
| 可观测 | Prometheus 指标；统一 JSON 包络；请求体上限 / 超时可配 |

## 技术选型

- 运行时：Go 1.27 · [go-zero](https://github.com/zeromicro/go-zero) · gRPC
- 隔离：自研 `pkg/sandbox/linux`（namespaces / cgroup / mount mask / seccomp）
- 契约：`desc/*.api`（HTTP）· `pb/sandbox.proto`（gRPC）

```text
.
├── common/           统一错误码与 HTTP 包络
├── desc/             goctl HTTP API 定义
├── pb/               gRPC protobuf
├── etc/              运行配置（sandbox.yaml）
├── internal/         HTTP handler / logic / middleware / gRPC server
├── pkg/
│   ├── auth/         签名验签、密钥表、nonce 防重放
│   └── sandbox/      执行引擎 + linux 隔离实现
├── deploy/           Docker / cgroup 检查脚本
└── test/
    ├── security/     安全回归（交付必过）
    └── integration/  HTTP/gRPC · OJ/LLM · 鉴权回调 e2e
```

## 环境要求

| 项 | 说明 |
| --- | --- |
| OS | Linux（推荐 x86_64）；需可用 user namespace |
| cgroup | v1 / v2 / hybrid 自动探测；对应控制器目录需可写 |
| Go | 1.27+（编译本项目） |
| 语言工具链（可选） | `python3` · `gcc`/`g++` · `javac`/`java` · `go` · `node` |

```bash
make check-cgroup   # 检查本机 cgroup 是否可用
```

无 cgroup 写权限时，安全测试会**失败**（不会静默跳过）。容器内建议 `--privileged` + `--cgroupns=host`。

## 快速开始

```bash
make build
make run
# 等价：./bin/light-sandbox -f etc/sandbox.yaml
```

| 服务 | 默认地址 |
| --- | --- |
| HTTP | `http://127.0.0.1:8888` |
| gRPC | `127.0.0.1:8889` |
| Prometheus（HTTP） | `http://127.0.0.1:9091/metrics` |
| Prometheus（gRPC） | `http://127.0.0.1:9092/metrics` |

配置文件：[`etc/sandbox.yaml`](etc/sandbox.yaml)。更多命令见 `make help`。

### 同步执行

```bash
curl -s localhost:8888/api/v1/run -H 'Content-Type: application/json' -d '{
  "language": "python3",
  "code": "print(1+1)",
  "limits": {"cpu_ms": 1000, "clock_ms": 2000, "memory_kb": 65536, "output_kb": 1024, "proc": 16}
}'
```

多测点（编译一次）：

```bash
curl -s localhost:8888/api/v1/run -H 'Content-Type: application/json' -d '{
  "language": "cpp",
  "code": "#include <bits/stdc++.h>\nusing namespace std;int main(){long long a,b;cin>>a>>b;cout<<a+b<<endl;}",
  "test_cases": [
    {"id": "1", "stdin": "1 2\n"},
    {"id": "2", "stdin": "3 4\n"}
  ],
  "stop_on_fail": true,
  "limits": {"cpu_ms": 2000, "clock_ms": 5000, "memory_kb": 262144}
}'
```

### 异步任务

```bash
# 提交
curl -s localhost:8888/api/v1/tasks -H 'Content-Type: application/json' -d '{
  "language": "python3",
  "code": "print(42)",
  "callback_url": "https://biz.example.com/sandbox/callback"
}'

# 轮询
curl -s localhost:8888/api/v1/tasks/<task_id>
```

状态机：`pending` → `running` → `done` | `failed`。轮询与回调可并存。

### 健康检查

```bash
curl -s localhost:8888/api/v1/health
```

`/api/v1/health` **免鉴权**。

### gRPC

```bash
# 需 grpcurl
grpcurl -plaintext localhost:8889 list
grpcurl -plaintext -d '{"language":"python3","code":"print(\"hi\")"}' \
  localhost:8889 sandbox.Sandbox/Run
```

## HTTP API 一览

统一响应包络：`{ "code": 0, "message": "成功", "data": ... }`。业务失败时 HTTP 仍多为 200，看 `code`。

| 方法 | 路径 | 鉴权 | 说明 |
| --- | --- | --- | --- |
| GET | `/api/v1/health` | 否 | 健康与池状态 |
| POST | `/api/v1/run` | 开启 Auth 时需要 | 同步执行 |
| POST | `/api/v1/tasks` | 开启 Auth 时需要 | 异步提交（可选 `callback_url`） |
| GET | `/api/v1/tasks/:id` | 开启 Auth 时需要 | 查询任务 |

gRPC 方法：`Run` / `Submit` / `GetTask` / `Health`（`Health` 跳过鉴权）。

## 签名鉴权（类微信）

默认关闭：`Auth.Enabled: false`。开启后 `/run`、`/tasks` 必须带签；**不支持** `Authorization: Bearer`。

**Header（推荐）**，也可用 query / JSON body 同名字段（Header 优先）：

| 字段 | Header | Body / query |
| --- | --- | --- |
| 应用 ID | `X-Access-Key` | `access_key` |
| Unix 秒 | `X-Timestamp` | `timestamp` |
| 随机串（建议 ≥16） | `X-Nonce` | `nonce` |
| 签名 hex 小写 | `X-Sign` | `sign` |

待签串（字段名字典序）：

```text
access_key=<id>&body_sha256=<sha256_hex(body)>&nonce=<nonce>&timestamp=<unix_sec>
```

无 body（如 GET）时对**空串**做 sha256。签名：

```text
X-Sign = hex(hmac_sha256(secret, 待签串))   # 小写
```

gRPC 使用同名 **metadata**（小写：`x-access-key` 等）；消息体不参与哈希（与空 body 一致）。

密钥配置：

```yaml
Auth:
  Enabled: true
  SkewSeconds: 300
  AccessKeys:
    - Id: demo
      Secret: "change-me"
```

或环境变量（同 Id 时覆盖 yaml）：

```bash
export SANDBOX_ACCESS_KEYS='demo:change-me,app2:secret2'
```

## 异步回调

任务进入终态后，若提交时带了 `callback_url`，沙箱异步 `POST`：

| 项 | 约定 |
| --- | --- |
| Header | `Content-Type: application/json` · `Idempotency-Key: <task_id>` · `X-Sandbox-Task-Id` · 出站 HMAC 四元组 |
| Body | `{ "task_id", "state", "error", "result" }` |
| 成功 | HTTP 2xx；否则按 `Callback.MaxRetries` / `RetryBackoffMs` 退避重试 |
| SSRF | 仅 `http`/`https`；默认拒私网 / localhost（`Callback.AllowPrivateIP: true` 可放开联调） |

回调签名密钥：`Callback.SignSecret`；空则回退到 AccessKeys 中的密钥。`Callback.AccessKeyId` 写入出站 `X-Access-Key`。

## 主要配置

见 [`etc/sandbox.yaml`](etc/sandbox.yaml)。

| 段 | 关键项 |
| --- | --- |
| `Sandbox` | `PoolSize` / `MaxConcurrent` / `WorkDir` / `Seccomp` / `RequireCgroup` / `TaskTTLSeconds` / `DefaultLimits` |
| `Auth` | `Enabled` / `SkewSeconds` / `AccessKeys` / `NonceMax` |
| `Callback` | `TimeoutMs` / `MaxRetries` / `RetryBackoffMs` / `AllowPrivateIP` / `SignSecret` |
| 全局 | `MaxBytes`（默认 16MB）· `Timeout` · `Prometheus` · `Http`/`Grpc` 开关 |

启动时会 `Validate()`：`Auth.Enabled=true` 时至少一把 AccessKey，否则进程退出。

## Docker

镜像基于 `golang:latest`，内置 gcc/g++、python3、OpenJDK 21、Go 工具链：

```bash
make docker-build
# 镜像名：light-sandbox:local

docker run --rm --privileged --cgroupns=host \
  -p 8888:8888 -p 8889:8889 \
  light-sandbox:local
```

在特权容器内跑完整安全 + e2e：

```bash
make docker-test
```

## 测试

```bash
make test                  # 普通单测（auth / callback / 引擎等）
make test-security         # 安全回归（需可写 cgroup）
make test-security-verbose
make test-e2e              # 真实 HTTP/gRPC + 多语言 + OJ/LLM + 鉴权回调
```

安全回归覆盖：CPU/墙钟超时、内存与输出限制、进程数、禁网、文件系统只读、挂载/mknod 逃逸、seccomp（ptrace/unshare）、并发闸门与 workdir 清理。

## 安全默认值

- 默认禁网、seccomp 开启、cgroup 必需
- `PR_SET_NO_NEW_PRIVS` + 清空 capability；危险 syscall（ptrace / mount / bpf / io_uring / …）KILL
- 系统目录只读、敏感路径 tmpfs 屏蔽、独立 proc（尽量 hidepid=2）、最小化 `/dev`
- 工作目录可写（默认 `/var/tmp/light-sandbox`）；日志不打印完整用户代码

## 资源计量

| 字段 | 含义 |
| --- | --- |
| `time_ms` | CPU 时间（cgroup `cpu.stat` / v1 `cpuacct.usage`，不足时回退 `rusage`） |
| `wall_time_ms` | 墙钟时间（多测为各点之和） |
| `memory_kb` | 峰值内存（v2 `memory.peak` / v1 `memory.max_usage_in_bytes` + 采样） |
| `oom_killed` | 是否触发 cgroup OOM（用于准确判定 MLE） |

多测时顶层 `status` 为汇总；各点明细在 `cases`。

## 代码生成

```bash
make gen-api   # 修改 desc/*.api 后
make gen-rpc   # 修改 pb/sandbox.proto 后（需 PATH 中有 protoc，可用 ~/.goctl/cache/protoc）
```

约定参考 go-zero / [ai-context](https://github.com/zeromicro/ai-context)：改契约 → 生成 → 在 logic / server 写业务。

## 故障排查

1. **启动报 cgroup / RequireCgroup**  
   确认控制器可写：`make check-cgroup`。容器加 `--privileged --cgroupns=host`。

2. **某语言编译失败**  
   宿主机/镜像是否安装对应工具链；`command` 自定义时路径是否在沙箱可见只读挂载内。

3. **鉴权一直 401**  
   检查时间窗（`SkewSeconds`）、nonce 是否重放、body 是否与算签时字节一致（含空白）；勿再使用 Bearer。

4. **回调收不到 / 报私网**  
   生产默认拒私网；本地 httptest 设 `Callback.AllowPrivateIP: true`。查看日志中的 `host=`（不含密钥）。

## 相关

- 配置：[`etc/sandbox.yaml`](etc/sandbox.yaml)
- HTTP 契约：[`desc/`](desc/)
- gRPC 契约：[`pb/sandbox.proto`](pb/sandbox.proto)
- 基于 [go-zero](https://github.com/zeromicro/go-zero)
