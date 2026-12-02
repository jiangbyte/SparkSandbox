package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/jiangbyte/light-sandbox/pkg/auth"
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/zrpc"
)

// Config 单应用配置：HTTP + gRPC + 沙箱引擎。
type Config struct {
	rest.RestConf
	RpcServerConf zrpc.RpcServerConf `json:",optional"`
	Http          Toggle             `json:",optional"`
	Grpc          Toggle             `json:",optional"`
	Sandbox   SandboxConf
	Auth      AuthConf
	Callbacks []CallbackConf `json:",optional"` // 多出站目标；空则不回调
}

// Toggle 协议开关。
type Toggle struct {
	Enabled bool `json:",default=true"`
}

// SandboxConf 执行引擎配置。
type SandboxConf struct {
	PoolSize       int              `json:",default=4"`
	MaxConcurrent  int              `json:",default=8"`
	WorkDir        string           `json:",default=/var/tmp/light-sandbox"`
	CgroupRoot     string           `json:",optional"`
	Seccomp        bool             `json:",default=true"`
	NetworkDefault bool             `json:",default=false"`
	RequireCgroup  bool             `json:",default=true"`
	TaskTTLSeconds int              `json:",default=604800"` // 默认 7 天，终态后仍可查询
	CompileCache   CompileCacheConf `json:",optional"`
	DefaultLimits  LimitsConf       `json:",optional"` // 运行步默认
	CompileLimits  LimitsConf       `json:",optional"` // 编译步默认（与运行分离）
	MaxTestCases   int              `json:",default=2048"` // 单次多测上限
	TestCaseRoot   string           `json:",optional"`     // 运维同步测点根；空则 WorkDir/cases
	OutputRoot     string           `json:",optional"`     // 多测结果落盘根；空则 WorkDir/outputs
}

// CompileCacheConf 编译产物磁盘缓存。
type CompileCacheConf struct {
	Enabled    bool   `json:",default=true"`
	TTLSeconds int    `json:",default=604800"` // 默认 7 天
	MaxEntries int    `json:",default=1024"`
	Dir        string `json:",optional"` // 空则 WorkDir/compile-cache
}

// LimitsConf 默认资源限额。
type LimitsConf struct {
	CpuMs      int64 `json:",default=1000"`
	ClockMs    int64 `json:",default=3000"`
	MemoryKb   int64 `json:",default=262144"`
	StackKb    int64 `json:",default=65536"`
	OutputKb   int64 `json:",default=16384"`
	Proc       int64 `json:",default=64"`
	FileSizeKb int64 `json:",default=49152"`
}

// AccessKeyConf 一对公开 Id + 服务端 Secret。
type AccessKeyConf struct {
	Id     string `json:",optional"`
	Secret string `json:",optional"`
}

// AuthConf 类微信签名鉴权（禁止 Bearer）；生产默认开启。
type AuthConf struct {
	Enabled     bool            `json:",default=true"`
	SkewSeconds int             `json:",default=300"`
	AccessKeys  []AccessKeyConf `json:",optional"`
	NonceMax    int             `json:",default=100000"`
}

// CallbackConf 单个出站回调目标（URL 仅 yaml；与入站同一套 HMAC，密钥可按目标独立）。
type CallbackConf struct {
	Name           string `json:",optional"` // 日志名，可空
	URL            string `json:",optional"` // 空则跳过该项
	TimeoutMs      int    `json:",default=3000"`
	MaxRetries     int    `json:",default=3"`
	RetryBackoffMs int    `json:",default=500"`
	AllowPrivateIP bool   `json:",default=false"`
	SignSecret     string `json:",optional"` // URL 非空时必填
	AccessKeyId    string `json:",optional"` // 出站 X-Access-Key，可空默认 sandbox
}

// Validate 启动校验。
func (c *Config) Validate() error {
	if c.Sandbox.WorkDir == "" {
		return fmt.Errorf("Sandbox.WorkDir 不能为空")
	}
	if c.Auth.Enabled {
		keys := c.ResolveAccessKeys()
		if len(keys) == 0 {
			return fmt.Errorf("Auth.Enabled 时必须配置 AccessKeys 或环境变量 SANDBOX_ACCESS_KEYS")
		}
	}
	if c.Auth.SkewSeconds < 0 {
		return fmt.Errorf("Auth.SkewSeconds 非法")
	}
	for i, cb := range c.Callbacks {
		name := strings.TrimSpace(cb.Name)
		if name == "" {
			name = fmt.Sprintf("#%d", i)
		}
		if cb.MaxRetries < 0 || cb.TimeoutMs < 0 || cb.RetryBackoffMs < 0 {
			return fmt.Errorf("Callbacks[%s] 重试/超时参数非法", name)
		}
		if strings.TrimSpace(cb.URL) != "" && strings.TrimSpace(cb.SignSecret) == "" {
			return fmt.Errorf("Callbacks[%s].URL 非空时必须配置 SignSecret", name)
		}
	}
	if c.MaxBytes < 0 {
		return fmt.Errorf("MaxBytes 非法")
	}
	if c.Sandbox.CompileCache.TTLSeconds < 0 || c.Sandbox.CompileCache.MaxEntries < 0 {
		return fmt.Errorf("CompileCache TTL/MaxEntries 非法")
	}
	if c.Sandbox.MaxTestCases < 0 {
		return fmt.Errorf("Sandbox.MaxTestCases 非法")
	}
	return nil
}

// ResolveAccessKeys 合并 yaml 与环境变量（环境变量优先覆盖同 Id）。
func (c *Config) ResolveAccessKeys() map[string]string {
	out := make(map[string]string)
	for _, k := range c.Auth.AccessKeys {
		id := strings.TrimSpace(k.Id)
		secret := strings.TrimSpace(k.Secret)
		if id != "" && secret != "" {
			out[id] = secret
		}
	}
	for id, secret := range auth.ParseAccessKeysEnv(os.Getenv("SANDBOX_ACCESS_KEYS")) {
		out[id] = secret
	}
	return out
}
