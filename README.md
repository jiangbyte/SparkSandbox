<div align="center">

# light-sandbox

**基于 go-zero 的 Linux 代码沙箱**

Linux 代码沙箱 · HTTP + gRPC 单二进制

> 本仓库 `main` 为 Go 重写版。旧版（Python 编排 + C++ 引擎 FastAPI 服务）保留在 [`py-version`](https://github.com/jiangfolio/light-sandbox/tree/py-version) 分支，仅供参考，不再作为默认开发线。

[![Go](https://img.shields.io/badge/Go-1.27+-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![go-zero](https://img.shields.io/badge/go--zero-1.9.2-blue)](https://go-zero.dev/)
[![gRPC](https://img.shields.io/badge/gRPC-supported-244c5a?logo=grpc&logoColor=white)](https://grpc.io/)
[![Platform](https://img.shields.io/badge/Platform-Linux-FCC624?logo=linux&logoColor=black)](https://kernel.org/)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](./LICENSE)

</div>

---

## 特性

| 能力 | 说明 |
| --- | --- |
| 强隔离 | user / mount / pid / ipc / uts / net namespace + cgroup v1/v2/hybrid + rlimit + seccomp |
| 双协议 | HTTP `/api/v1/*` + gRPC `sandbox.Sandbox`，同一引擎 |
| 同步 / 异步 | `POST /run` 同步；`POST /tasks` 轮询（默认保留 7 天可查）；终态按 yaml `Callbacks` 并行推送 |
| 多语言 | 无语言硬编码；请求传 `files` + `steps`（镜像内置 gcc/g++/go） |
| 多测点 | `test_case_dir` 指向运维同步目录；编译一次按点跑，明细落盘；`stop_on_fail` 可短路 |
| 编译缓存 | 按语言/编译命令/源码哈希复用产物；默认 TTL 7 天，yaml 可配 |
| 签名鉴权 | 出入站统一类微信 HMAC；入站 `Auth.AccessKeys`，出站 `Callback` 独立密钥；禁 Bearer |
| 可观测 | Prometheus 指标；统一 JSON 包络；请求体上限 / 超时可配 |

## 技术选型

- 运行时：Go 1.27 · [go-zero](https://github.com/zeromicro/go-zero) · gRPC
- 隔离：`pkg/sandbox/linux`（namespaces / cgroup / mount mask / seccomp）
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
├── demo/             浏览器 demo 静态页（原生 HTML）
├── deploy/           Docker / cgroup 检查脚本
└── test/
    ├── security/     安全回归（交付必过）
    └── integration/  HTTP/gRPC · 多测 · 鉴权回调 e2e
```

## 环境要求

| 项 | 说明 |
| --- | --- |
| OS | Linux（推荐 x86_64）；需可用 user namespace |
| cgroup | v1 / v2 / hybrid 自动探测；对应控制器目录需可写 |
| Go | 1.27+（编译本项目） |
| 语言工具链 | `gcc` / `g++` / `go`（运行镜像内置） |

```bash
make check-cgroup   # 检查本机 cgroup 是否可用
```

无 cgroup 写权限时，安全测试会**失败**（不会静默跳过）。容器内建议 `--privileged` + `--cgroupns=host`。

## 开箱体验

一条命令拉起带页面的 demo（需 Linux + Docker；必须 `--privileged --cgroupns=host`）：

```bash
DEMO=registry.cn-beijing.aliyuncs.com/jiangbytecr/light-sandbox-demo:latest
docker pull "$DEMO"
docker run --rm --privileged --cgroupns=host \
  -p 8880:8880 -p 8888:8888 -p 8889:8889 \
  "$DEMO"
```

浏览器打开 [http://127.0.0.1:8880](http://127.0.0.1:8880)，选择 C / C++ / Go 后点「运行」即可。也可直接调 HTTP `8888` / gRPC `8889`（与页面同源反代共用同一沙箱进程）。demo 镜像**关闭鉴权**，仅用于演示；生产请用纯沙箱镜像并开启 `Auth`。

| 镜像 | 用途 | 端口 |
| --- | --- | --- |
| `light-sandbox-demo` | 页面 + 沙箱 HTTP / gRPC | `8880` / `8888` / `8889` |
| `light-sandbox` | 仅沙箱 API / gRPC | `8888` / `8889` |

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

```bash
# 健康检查
curl -s localhost:8888/api/v1/health

# 同步执行（C：files + steps）
curl -s localhost:8888/api/v1/run -H 'Content-Type: application/json' -d '{
  "language": "c",
  "files": [{"path": "main.c", "content": "#include <stdio.h>\nint main(){printf(\"%d\\n\",1+1);}\n"}],
  "steps": [
    {"name": "compile", "command": ["gcc", "-O2", "main.c", "-o", "main"]},
    {"name": "run", "command": ["./main"]}
  ],
  "artifacts": ["main"],
  "limits": {"cpu_ms": 1000, "clock_ms": 2000, "memory_kb": 65536, "output_kb": 1024, "proc": 16}
}'
```

## API 约定

### 统一包络（仅 HTTP）

所有 HTTP 业务接口（含鉴权失败、参数错误、404/405）均走 `{ code, message, data }` 包络；成功与业务失败 HTTP 状态多为 `200`，以包络里的 `code` 为准（路由不存在/方法不允许仍为 404/405 状态码 + 同结构 JSON）。

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `code` | int | `0` 成功；`400` 参数错误；`401` 未授权；`404` 任务/路由不存在；`429` 繁忙；`-1` 未映射内部错误等 |
| `message` | string | 提示文案 |
| `data` | object \| null | 成功时的业务体；失败时通常省略 |

```json
{ "code": 0, "message": "成功", "data": { } }
```

实现：`common/response.Setup()` + handler 侧 `OkJsonCtx` / `ErrorCtx`；解析失败经 `response.Parse` 固定为 `code=400`。

gRPC **无**该包络，直接返回 protobuf 消息；错误用 gRPC status（如 `Unauthenticated` / `NotFound` / `ResourceExhausted`）。

### 接口一览

| 协议 | 方法 | 路径 / RPC | 鉴权 | 说明 |
| --- | --- | --- | --- | --- |
| HTTP | GET | `/api/v1/health` | 否 | 健康与池状态 |
| HTTP | POST | `/api/v1/run` | Auth 开启时 | 同步执行 |
| HTTP | POST | `/api/v1/tasks` | Auth 开启时 | 异步提交 |
| HTTP | GET | `/api/v1/tasks/:id` | Auth 开启时 | 查询任务 |
| gRPC | — | `sandbox.Sandbox/Health` | 否 | 同健康检查 |
| gRPC | — | `sandbox.Sandbox/Run` | Auth 开启时 | 同步执行 |
| gRPC | — | `sandbox.Sandbox/Submit` | Auth 开启时 | 异步提交 |
| gRPC | — | `sandbox.Sandbox/GetTask` | Auth 开启时 | 查询任务 |

HTTP JSON 字段名与下表一致；gRPC 为同义 snake_case（见 [`pb/sandbox.proto`](pb/sandbox.proto)）。`FileContent.content`：HTTP 为字符串，gRPC 为 `bytes`。

### 公共类型

#### `Limits`（**运行步**资源限额；`0` / 省略表示用服务端 `DefaultLimits`）

编译步（`steps` 除最后一步外）**不使用**请求里的 `limits`，而使用 yaml `Sandbox.CompileLimits`（默认更宽：60s CPU / 120s 墙钟 / 1GiB / 256 进程等），避免过紧的运行题限把 `gcc`/`go build` 卡死。编译仍走命名空间 + seccomp + 默认禁网。

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `cpu_ms` | int64 | 否 | CPU 时间上限（毫秒） |
| `clock_ms` | int64 | 否 | 墙钟时间上限（毫秒） |
| `memory_kb` | int64 | 否 | 内存上限（KiB） |
| `stack_kb` | int64 | 否 | 栈上限（KiB） |
| `output_kb` | int64 | 否 | stdout+stderr 捕获上限（KiB） |
| `proc` | int64 | 否 | 进程数上限 |
| `network` | bool | 否 | 是否允许网络（仅运行步；编译步始终禁网） |
| `file_size_kb` | int64 | 否 | 单文件大小上限（KiB） |

#### `FileContent`

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `path` | string | 是 | 相对工作目录的路径 |
| `content` | string / bytes | 是 | 文件内容 |

#### 多测点（`test_case_dir`）

运维将测点同步到节点 `Sandbox.TestCaseRoot`（默认 `WorkDir/cases`），请求只传相对路径目录，**不传**上千条清单：

```text
TestCaseRoot/contest-a/p100/
  info.json   # 可选
  1.in
  2.in
```

- 有 `info.json`：按 `cases[].id` + `input` 顺序跑。
- 无则：扫 `{数字}.in` 与其余 `*.in`，按数字序再名字序；`id` 为去后缀文件名。
- 上限：`Sandbox.MaxTestCases`（默认 2048）。
- 明细写入 `Sandbox.OutputRoot`（默认 `WorkDir/outputs`）：`{output_dir}/cases.jsonl` 与各点 `*.stdout` / `*.stderr`。

#### 响应结构（统一 `steps[]`，无顶层计量）

`RunResult`：流水线结论 + 逐步结果；多测另带汇总字段。计量在 `steps[i]`。

沙箱**不做判题**：对错由业务根据落盘 stdout / status 自行判定。

```text
RunResult:  status, message, steps[],
            case_count?, case_finished?, cases_file?, output_dir?   # 仅多测
StepResult: index, name, cached, + ExecResult 同名字段平铺, cases[]
ExecResult: id, status, exit_code, signal, time_ms, wall_time_ms,
            memory_kb, stdout, stderr, message, oom_killed
```

| 场景 | step 平铺计量 | `cases` | 其它 |
| --- | --- | --- | --- |
| 编译 / 非最后一步 | 该次执行实测 | 恒为 `[]` | |
| 编译缓存命中 | 全 0，`status=Accepted`，`cached=true` | `[]` | |
| 单测（仅 `stdin`） | 该次运行实测 | **固定 1 条** | |
| 多测（`test_case_dir`） | 各点汇总（CPU/内存峰值、墙钟求和） | **恒 `[]`** | 读 `cases_file` / `output_dir` |

#### `ExecResult` 字段

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `id` | string | 测点 ID；step 平铺处恒为空串 |
| `status` | string | 见下方状态枚举 |
| `exit_code` | int | 进程退出码 |
| `signal` | int | 终止信号（若有） |
| `time_ms` | int64 | CPU 时间（ms）；多测汇总为各点峰值 |
| `wall_time_ms` | int64 | 墙钟时间（ms）；多测汇总为各点之和 |
| `memory_kb` | int64 | 峰值内存（KiB）；多测汇总为各点峰值 |
| `stdout` | string | 标准输出 |
| `stderr` | string | 标准错误 |
| `message` | string | 补充说明 |
| `oom_killed` | bool | 是否因 cgroup OOM 被杀 |

#### `status` 枚举

| 值 | 含义 |
| --- | --- |
| `Accepted` | 正常结束（exit 0，未超限） |
| `TimeLimitExceeded` | CPU 或墙钟超时 |
| `MemoryLimitExceeded` | 内存超限 / OOM |
| `OutputLimitExceeded` | 输出超限 |
| `NonZeroExit` | 非零退出 |
| `Signalled` | 被信号终止 |
| `DangerousSyscall` | seccomp 拦截危险调用 |
| `FileError` | 文件/路径类错误 |
| `InternalError` | 内部错误 |

### `GET /api/v1/health`

请求：无 query / body。

响应 `data`：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `ok` | bool | 服务是否可用 |
| `cgroup` | bool | cgroup 是否可用 |
| `cgroup_version` | string | 可选，cgroup 版本信息 |
| `cgroup_root` | string | 可选，cgroup 根路径 |
| `pool_size` | int | 工作池大小 |
| `max_concurrent` | int | 最大并发 |
| `in_flight` | int64 | 当前进行中任务数 |
| `seccomp` | bool | 是否启用 seccomp |
| `cache_enabled` | bool | 编译缓存是否开启 |
| `cache_hits` | int64 | 编译缓存命中次数 |
| `cache_misses` | int64 | 编译缓存未命中次数 |

### `POST /api/v1/run`（同步）

请求 body：

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `steps` | `Step[]` | 是 | 执行步骤；**最后一步为运行**，前面为编译（可为空） |
| `files` | `FileContent[]` | 否 | 写入工作目录的文件（源码等） |
| `language` | string | 否 | 仅作编译缓存命名空间，不解析工具链 |
| `artifacts` | string[] | 否 | 编译成功后写入缓存的相对路径；空则不缓存 |
| `stdin` | string | 否 | 单测标准输入（无 `test_case_dir` 时） |
| `test_case_dir` | string | 否 | 多测目录，相对 `TestCaseRoot`；与清单式 `test_cases` 已移除 |
| `stop_on_fail` | bool | 否 | 多测时遇非 Accepted 是否停止后续测点 |
| `env` | string[] | 否 | 请求级环境变量，与步骤 `env` 合并 |
| `limits` | `Limits` | 否 | **仅运行步**资源限额；编译步使用服务端 `Sandbox.CompileLimits` |

#### `Step`

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `command` | string[] | 是 | argv；`command[0]` 会 `LookPath`（`./` 或含 `/` 不解析） |
| `name` | string | 否 | 缺省时编译步为 `compile`，运行步为 `run` |
| `env` | string[] | 否 | 该步附加环境变量 |

响应 `data`：`status` + `message` + `steps[]`；多测另含 `case_count` / `case_finished` / `cases_file` / `output_dir`。计量只在各 `steps[i]` 内。

示例（多测；需先把测点放到 `TestCaseRoot/contest-a/p100/`）：

```bash
curl -s localhost:8888/api/v1/run -H 'Content-Type: application/json' -d '{
  "language": "cpp",
  "files": [{"path": "main.cpp", "content": "#include <bits/stdc++.h>\nusing namespace std;int main(){long long a,b;cin>>a>>b;cout<<a+b<<endl;}\n"}],
  "steps": [
    {"name": "compile", "command": ["g++", "-O2", "-std=c++17", "main.cpp", "-o", "main"]},
    {"name": "run", "command": ["./main"]}
  ],
  "artifacts": ["main"],
  "test_case_dir": "contest-a/p100",
  "stop_on_fail": true,
  "limits": {"cpu_ms": 2000, "clock_ms": 5000, "memory_kb": 262144}
}'
```

响应 `data` 形状（多测时运行步 `cases=[]`，明细在 `cases_file`）：

```json
{
  "status": "Accepted",
  "message": "",
  "case_count": 2,
  "case_finished": 2,
  "cases_file": "run-7f3a2c/cases.jsonl",
  "output_dir": "run-7f3a2c",
  "steps": [
    {
      "index": 0, "name": "compile", "cached": false,
      "status": "Accepted", "exit_code": 0, "signal": 0,
      "time_ms": 180, "wall_time_ms": 210, "memory_kb": 120000,
      "stdout": "", "stderr": "", "message": "", "oom_killed": false,
      "cases": []
    },
    {
      "index": 1, "name": "run", "cached": false,
      "status": "Accepted", "exit_code": 0, "signal": 0,
      "time_ms": 12, "wall_time_ms": 25, "memory_kb": 9000,
      "stdout": "", "stderr": "", "message": "", "oom_killed": false,
      "cases": []
    }
  ]
}
```

`OutputRoot/run-7f3a2c/cases.jsonl` 每行一条测点计量，并含 `stdout_file` / `stderr_file` 相对路径。

### `POST /api/v1/tasks`（异步提交）

请求 body：与 `POST /run` 相同（**不再**携带回调地址；出站目标仅在 yaml `Callbacks` 配置）。

响应 `data`：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `task_id` | string | 任务 ID |
| `state` | string | 初始一般为 `pending` |

### `GET /api/v1/tasks/:id`（查询任务）

路径参数：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `id` | string | 即 `task_id` |

响应 `data`：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `task_id` | string | 任务 ID |
| `state` | string | `pending` \| `running` \| `done` \| `failed` |
| `error` | string | 失败时的错误信息（可选） |
| `created_at` | int64 | 创建时间 Unix 秒 |
| `updated_at` | int64 | 更新时间 Unix 秒 |
| `result` | object | 终态且成功执行时的运行结果，结构同 `POST /run` 的 `data` |

状态机：`pending` → `running` → `done` \| `failed`。轮询与回调可并存。终态任务默认保留 **7 天**（`Sandbox.TaskTTLSeconds`，默认 `604800`），到期后才 GC，期间 `GET /tasks/:id` 仍可查到结果。

### 异步回调（出站）

任务进入 `done` / `failed` 且 yaml `Callbacks` 中配置了有效目标时，沙箱向**全部**目标并行 `POST`（各目标独立密钥/重试，互不影响）。签名算法与入站相同，密钥与入站 `Auth.AccessKeys` 分离。

全局限制在途投递数（默认 64），避免「任务洪峰 × 多 URL」打满出站连接。

**请求头**

| Header | 说明 |
| --- | --- |
| `Content-Type` | `application/json` |
| `Idempotency-Key` | 等于 `task_id`（业务侧幂等键） |
| `X-Sandbox-Task-Id` | 任务 ID |
| `X-Access-Key` / `X-Timestamp` / `X-Nonce` / `X-Sign` | 该目标的出站 HMAC |

**Body**

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `task_id` | string | 任务 ID |
| `state` | string | `done` 或 `failed` |
| `error` | string | 可选 |
| `result` | object | 可选，结构同运行结果 |

业务侧返回 **2xx** 视为成功；否则按该目标的 `MaxRetries` / `RetryBackoffMs` 退避重试。默认拒私网；本地联调设 `AllowPrivateIP: true`。回调是通知通道，需要强一致时可再 `GET /tasks/:id` 复核。

### gRPC

```bash
# 需 grpcurl；Auth 开启时还须带 metadata 签名
grpcurl -plaintext localhost:8889 list
grpcurl -plaintext -d '{"files":[{"path":"main.c","content":"#include <stdio.h>\nint main(){puts(\"hi\");}\n"}],"steps":[{"name":"compile","command":["gcc","-O2","main.c","-o","main"]},{"name":"run","command":["./main"]}],"artifacts":["main"]}' \
  localhost:8889 sandbox.Sandbox/Run
```

字段与 HTTP 一致（`GetTask` 返回 `created_at` / `updated_at`）。完整定义见 [`pb/sandbox.proto`](pb/sandbox.proto)。

## 签名鉴权（类微信）

**默认开启**：`Auth.Enabled: true`。开启后 `/run`、`/tasks` 与对应 gRPC 必须带签；**不支持** `Authorization: Bearer`。`/health` 始终免鉴权。本地可显式 `Auth.Enabled: false`。

**Header（推荐）**，也可用 query / JSON body 同名字段（Header 优先）：

| 含义 | Header | Body / query |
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

```yaml
# 入站：业务 → 沙箱
Auth:
  Enabled: true
  SkewSeconds: 300
  AccessKeys:
    - Id: demo
      Secret: "change-me"

# 出站：沙箱 → 业务（可多个；终态并行扇出，密钥可各不相同）
Callbacks:
  - Name: primary
    URL: "https://biz.example/sandbox/hook"
    AccessKeyId: sandbox-out
    SignSecret: "outbound-secret"
    AllowPrivateIP: false
  - Name: audit
    URL: "https://audit.example/hook"
    AccessKeyId: sandbox-audit
    SignSecret: "audit-secret"
```

或入站密钥环境变量（同 Id 时覆盖 yaml）：

```bash
export SANDBOX_ACCESS_KEYS='demo:change-me,app2:secret2'
```

## 主要配置

见 [`etc/sandbox.yaml`](etc/sandbox.yaml)。

| 段 | 关键项 |
| --- | --- |
| `Sandbox` | `PoolSize` / `MaxConcurrent` / `WorkDir` / `Seccomp` / `RequireCgroup` / `TaskTTLSeconds`（默认 `604800`=7d）/ `MaxTestCases`（默认 2048）/ `TestCaseRoot`（空则 `WorkDir/cases`）/ `OutputRoot`（空则 `WorkDir/outputs`）/ `CompileCache` / `DefaultLimits`（运行）/ `CompileLimits`（编译） |
| `Sandbox.CompileCache` | `Enabled`（默认 true）/ `TTLSeconds`（默认 `604800`=7d）/ `MaxEntries`（默认 1024）/ `Dir`（空则 `WorkDir/compile-cache`） |
| `Auth` | `Enabled`（默认 true）/ `SkewSeconds` / `AccessKeys` / `NonceMax` |
| `Callbacks[]` | `Name` / `URL` / `AccessKeyId` / `SignSecret` / `TimeoutMs` / `MaxRetries` / `RetryBackoffMs` / `AllowPrivateIP` |
| 全局 | `MaxBytes`（默认 16MB）· `Timeout` · `Prometheus` · `Http`/`Grpc` 开关 |

启动时会 `Validate()`：`Auth.Enabled=true` 时至少一把 AccessKey；任一 `Callbacks[].URL` 非空时必须配置对应 `SignSecret`，否则进程退出。
## Docker

镜像内置 gcc / g++ / Go（仅 C / C++ / Go）。运行必须加 `--privileged --cgroupns=host`，否则 cgroup 不可用。

仓库：`registry.cn-beijing.aliyuncs.com/jiangbytecr/`。

| 镜像 | 说明 |
| --- | --- |
| `light-sandbox` | 纯沙箱；默认开鉴权（`etc/sandbox.yaml`） |
| `light-sandbox-demo` | 沙箱 + [`demo/index.html`](demo/index.html) + nginx；关鉴权（`etc/sandbox.demo.yaml`） |

带页面体验见上文 [开箱体验](#开箱体验)。纯 API：

```bash
IMG=registry.cn-beijing.aliyuncs.com/jiangbytecr/light-sandbox:latest
docker pull "$IMG"
docker run --rm --privileged --cgroupns=host \
  -p 8888:8888 -p 8889:8889 \
  "$IMG"
curl -s localhost:8888/api/v1/health
```

| 端口 | 用途 |
| --- | --- |
| `8880` | demo 页面 + `/api` 反代（仅 demo 镜像） |
| `8888` | HTTP `/api/v1/*`（demo / 纯沙箱均暴露） |
| `8889` | gRPC `sandbox.Sandbox`（demo / 纯沙箱均暴露） |

也可按版本拉取：`v0.2.2` · `v0.2.1` · `v0.2.0` 等（两镜像共用同一 tag）。

### 自行构建 / 推送

```bash
# 一次构建两个镜像（统一 IMAGE_TAG，默认 latest）
make docker-build
# 推送到阿里云仓库（需先 docker login registry.cn-beijing.aliyuncs.com）
make docker-push

# 指定版本
make docker-build IMAGE_TAG=v0.2.3
make docker-push IMAGE_TAG=v0.2.3
```

本地跑 demo：

```bash
docker run --rm --privileged --cgroupns=host \
  -p 8880:8880 -p 8888:8888 -p 8889:8889 \
  light-sandbox-demo:local
```

跑安全 + e2e 测试镜像：

```bash
docker build -f deploy/docker/Dockerfile.test -t light-sandbox:test .
docker run --rm --privileged --cgroupns=host \
  -e LIGHT_SANDBOX_BIN=/src/bin/light-sandbox \
  light-sandbox:test \
  go test ./test/security/ ./test/integration/ -count=1 -timeout 400s -v
```

## 测试

```bash
make test                  # 普通单测（auth / callback / 引擎等）
make test-security         # 安全回归（需可写 cgroup）
make test-security-verbose
make test-e2e              # 真实 HTTP/gRPC + 多语言 + 多测 + 鉴权回调
```

安全回归覆盖：CPU/墙钟超时、内存与输出限制、进程数、禁网、文件系统只读、挂载/mknod 逃逸、seccomp（ptrace/unshare/setns/clone 命名空间标志、clone3→ENOSYS）、`/proc` 敏感路径与 `/proc/1/root` 同视图约束、并发闸门与 workdir 清理。

GitHub Actions（[`.github/workflows/ci.yml`](.github/workflows/ci.yml)）：

| Job | 内容 |
| --- | --- |
| `Lint & Unit` | `go vet` · 单测 · build · `govulncheck` · `golangci-lint` |
| `Security & E2E` | privileged 容器跑 `test/security` + `test/integration`（含全接口与鉴权回调） |

## 安全默认值

- 默认禁网、seccomp 开启、cgroup 必需
- `PR_SET_NO_NEW_PRIVS` + 清空 capability；危险 syscall（ptrace / mount / bpf / io_uring / …）KILL
- 系统目录只读、敏感路径 tmpfs 屏蔽、独立 proc（尽量 hidepid=2）、`/proc` 信息面遮盖、最小化 `/dev`
- seccomp：禁止 unshare/setns/mount/ptrace/mknod 等；`clone` 带 `CLONE_NEW*` 直接 KILL；`clone3` 返回 `ENOSYS` 以兼容运行时回退
- 工作目录可写（默认 `/var/tmp/light-sandbox`）；日志不打印完整用户代码

## 资源计量

计量挂在每个 `steps[i]`（及运行步的 `cases[]`）上，含义一致：

| 字段 | 含义 |
| --- | --- |
| `time_ms` | CPU 时间（cgroup `cpu.stat` / v1 `cpuacct.usage`，不足时回退 `rusage`） |
| `wall_time_ms` | 墙钟时间（多测汇总为各点之和） |
| `memory_kb` | 峰值内存（v2 `memory.peak` / v1 `memory.max_usage_in_bytes` + 采样） |
| `oom_killed` | 是否触发 cgroup OOM（用于准确判定 MLE） |

## 代码生成

```bash
make gen-api   # 修改 desc/*.api 后
make gen-rpc   # 修改 pb/sandbox.proto 后（需 PATH 中有 protoc，可用 ~/.goctl/cache/protoc）
```

约定参考 go-zero / [ai-context](https://github.com/zeromicro/ai-context)：改契约 → 生成 → 在 logic / server 写业务。

## 故障排查

1. **启动报 cgroup / RequireCgroup**  
   确认控制器可写：`make check-cgroup`。容器加 `--privileged --cgroupns=host`。

2. **编译 / 运行失败**  
   镜像或宿主机是否具备 `steps[].command[0]` 所需工具；路径是否在沙箱可见只读挂载内。

3. **鉴权一直 401**  
   检查时间窗（`SkewSeconds`）、nonce 是否重放、body 是否与算签时字节一致（含空白）；勿再使用 Bearer。

4. **回调收不到 / 报私网**  
   生产默认拒私网；本地 httptest 设对应项 `AllowPrivateIP: true`。查看日志中的 `name=` / `host=`（不含密钥）。

## License

[Apache License 2.0](LICENSE) · 版权声明见 [NOTICE](NOTICE)

基于 [go-zero](https://github.com/zeromicro/go-zero)
