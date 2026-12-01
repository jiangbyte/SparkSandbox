//go:build linux

package integration_test

import "github.com/jiangbyte/light-sandbox/pb"

// pyHTTP 构造 python3 运行请求（HTTP JSON）。
func pyHTTP(code string, lim map[string]any) map[string]any {
	return map[string]any{
		"files":  []map[string]any{{"path": "main.py", "content": code}},
		"steps":  []map[string]any{{"command": []string{"python3", "-u", "main.py"}}},
		"limits": lim,
	}
}

// cHTTP 构造 C 编译运行请求。
func cHTTP(code string, lim map[string]any) map[string]any {
	return map[string]any{
		"language":  "c",
		"files":     []map[string]any{{"path": "main.c", "content": code}},
		"steps":     []map[string]any{{"name": "compile", "command": []string{"gcc", "-O2", "main.c", "-o", "main"}}, {"name": "run", "command": []string{"./main"}}},
		"artifacts": []string{"main"},
		"limits":    lim,
	}
}

// cppHTTP 构造 C++ 编译运行请求。
func cppHTTP(code string, lim map[string]any) map[string]any {
	return map[string]any{
		"language":  "cpp",
		"files":     []map[string]any{{"path": "main.cpp", "content": code}},
		"steps":     []map[string]any{{"name": "compile", "command": []string{"g++", "-O2", "-std=c++17", "main.cpp", "-o", "main"}}, {"name": "run", "command": []string{"./main"}}},
		"artifacts": []string{"main"},
		"limits":    lim,
	}
}

// goHTTP 构造 Go 编译运行请求。
func goHTTP(code string, lim map[string]any) map[string]any {
	return map[string]any{
		"language": "go",
		"files":    []map[string]any{{"path": "main.go", "content": code}},
		"steps": []map[string]any{
			{"name": "compile", "command": []string{"go", "build", "-p", "1", "-o", "main", "main.go"}, "env": []string{"CGO_ENABLED=0", "GOCACHE=.gocache", "GOPATH=.gopath", "GOTOOLCHAIN=local", "GOTELEMETRY=off", "GOMAXPROCS=2"}},
			{"name": "run", "command": []string{"./main"}},
		},
		"artifacts": []string{"main"},
		"limits":    lim,
	}
}

// javaHTTP 构造 Java 编译运行请求。
func javaHTTP(code string, lim map[string]any) map[string]any {
	return map[string]any{
		"language":  "java",
		"files":     []map[string]any{{"path": "Main.java", "content": code}},
		"steps":     []map[string]any{{"name": "compile", "command": []string{"javac", "Main.java"}}, {"name": "run", "command": []string{"java", "-Xss256k", "-Xmx128m", "Main"}}},
		"artifacts": []string{"Main.class"},
		"limits":    lim,
	}
}

func langHTTP(lang, code string, lim map[string]any) map[string]any {
	switch lang {
	case "python3", "python", "py":
		return pyHTTP(code, lim)
	case "c":
		return cHTTP(code, lim)
	case "cpp", "c++":
		return cppHTTP(code, lim)
	case "go", "golang":
		return goHTTP(code, lim)
	case "java":
		return javaHTTP(code, lim)
	default:
		return map[string]any{"files": []map[string]any{{"path": "main.txt", "content": code}}, "steps": []map[string]any{{"command": []string{"false"}}}, "limits": lim}
	}
}

func pbLimits(m map[string]any) *pb.Limits {
	get := func(k string) int64 {
		if v, ok := m[k].(int); ok {
			return int64(v)
		}
		if v, ok := m[k].(int64); ok {
			return v
		}
		return 0
	}
	return &pb.Limits{
		CpuMs: get("cpu_ms"), ClockMs: get("clock_ms"), MemoryKb: get("memory_kb"),
		StackKb: get("stack_kb"), OutputKb: get("output_kb"), Proc: get("proc"), FileSizeKb: get("file_size_kb"),
	}
}

func pyPB(code string, lim map[string]any) *pb.RunRequest {
	return &pb.RunRequest{
		Files:  []*pb.FileContent{{Path: "main.py", Content: []byte(code)}},
		Steps:  []*pb.Step{{Command: []string{"python3", "-u", "main.py"}}},
		Limits: pbLimits(lim),
	}
}

func langPB(lang, code string, lim map[string]any) *pb.RunRequest {
	switch lang {
	case "python3", "python", "py":
		return pyPB(code, lim)
	case "c":
		return &pb.RunRequest{
			Language: "c",
			Files:    []*pb.FileContent{{Path: "main.c", Content: []byte(code)}},
			Steps: []*pb.Step{
				{Name: "compile", Command: []string{"gcc", "-O2", "main.c", "-o", "main"}},
				{Name: "run", Command: []string{"./main"}},
			},
			Artifacts: []string{"main"},
			Limits:    pbLimits(lim),
		}
	case "cpp", "c++":
		return &pb.RunRequest{
			Language: "cpp",
			Files:    []*pb.FileContent{{Path: "main.cpp", Content: []byte(code)}},
			Steps: []*pb.Step{
				{Name: "compile", Command: []string{"g++", "-O2", "-std=c++17", "main.cpp", "-o", "main"}},
				{Name: "run", Command: []string{"./main"}},
			},
			Artifacts: []string{"main"},
			Limits:    pbLimits(lim),
		}
	case "go", "golang":
		return &pb.RunRequest{
			Language: "go",
			Files:    []*pb.FileContent{{Path: "main.go", Content: []byte(code)}},
			Steps: []*pb.Step{
				{Name: "compile", Command: []string{"go", "build", "-p", "1", "-o", "main", "main.go"}, Env: []string{"CGO_ENABLED=0", "GOCACHE=.gocache", "GOPATH=.gopath", "GOTOOLCHAIN=local", "GOTELEMETRY=off", "GOMAXPROCS=2"}},
				{Name: "run", Command: []string{"./main"}},
			},
			Artifacts: []string{"main"},
			Limits:    pbLimits(lim),
		}
	case "java":
		return &pb.RunRequest{
			Language: "java",
			Files:    []*pb.FileContent{{Path: "Main.java", Content: []byte(code)}},
			Steps: []*pb.Step{
				{Name: "compile", Command: []string{"javac", "Main.java"}},
				{Name: "run", Command: []string{"java", "-Xss256k", "-Xmx128m", "Main"}},
			},
			Artifacts: []string{"Main.class"},
			Limits:    pbLimits(lim),
		}
	default:
		return pyPB(code, lim)
	}
}

// lastStep 取 HTTP 响应流水线最后一步（通常为 run）。
func lastStep(r runResp) stepResp {
	if len(r.Steps) == 0 {
		return stepResp{Cases: []execResp{}}
	}
	return r.Steps[len(r.Steps)-1]
}

func lastStdout(r runResp) string     { return lastStep(r).Stdout }
func lastStderr(r runResp) string     { return lastStep(r).Stderr }
func lastTimeMs(r runResp) int64      { return lastStep(r).TimeMs }
func lastWallMs(r runResp) int64      { return lastStep(r).WallTimeMs }
func lastMemKb(r runResp) int64       { return lastStep(r).MemoryKb }
func lastOOM(r runResp) bool          { return lastStep(r).OomKilled }
func lastCases(r runResp) []execResp  { return lastStep(r).Cases }
func lastExitCode(r runResp) int      { return lastStep(r).ExitCode }

// pbLastStep 取 gRPC RunResponse 最后一步。
func pbLastStep(r *pb.RunResponse) *pb.StepResult {
	if r == nil || len(r.Steps) == 0 {
		return &pb.StepResult{}
	}
	return r.Steps[len(r.Steps)-1]
}

func pbStdout(r *pb.RunResponse) string { return pbLastStep(r).GetStdout() }
func pbStderr(r *pb.RunResponse) string { return pbLastStep(r).GetStderr() }
func pbExitCode(r *pb.RunResponse) int32 {
	return pbLastStep(r).GetExitCode()
}
func pbCases(r *pb.RunResponse) []*pb.ExecResult {
	return pbLastStep(r).GetCases()
}
