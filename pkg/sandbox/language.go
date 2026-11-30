package sandbox

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Step 表示编译或运行中的一步命令。
type Step struct {
	Name    string
	Command []string
	Env     []string // 步骤附加环境变量
	Limits  *Limits
}

// LanguagePlan 语言预设：先编译后运行。
type LanguagePlan struct {
	Name      string
	SourceExt string
	Build     []Step
	Run       Step
}

// ResolveLanguage 根据 language / code / files / command 生成可执行步骤。
func ResolveLanguage(req *RunRequest) ([]Step, error) {
	if len(req.Command) > 0 {
		cmd := append(append([]string{}, req.Command...), req.Args...)
		cmd, err := resolveCmdPath(cmd)
		if err != nil {
			return nil, err
		}
		return []Step{{Name: "run", Command: cmd}}, nil
	}

	lang := strings.ToLower(strings.TrimSpace(req.Language))
	if lang == "" {
		return nil, fmt.Errorf("language 或 command 必须提供其一")
	}

	files := req.Files
	if req.Code != "" {
		srcName, err := defaultSourceName(lang)
		if err != nil {
			return nil, err
		}
		files = append([]FileContent{{Path: srcName, Content: []byte(req.Code)}}, files...)
		req.Files = files
	}

	plan, err := languagePlan(lang)
	if err != nil {
		return nil, err
	}

	steps := make([]Step, 0, len(plan.Build)+1)
	for _, b := range plan.Build {
		cmd, err := resolveCmdPath(b.Command)
		if err != nil {
			return nil, err
		}
		b.Command = cmd
		steps = append(steps, b)
	}
	run := plan.Run
	run.Command = append(append([]string{}, run.Command...), req.Args...)
	cmd, err := resolveCmdPath(run.Command)
	if err != nil {
		return nil, err
	}
	run.Command = cmd
	steps = append(steps, run)
	return steps, nil
}

func defaultSourceName(lang string) (string, error) {
	switch lang {
	case "python", "python3", "py":
		return "main.py", nil
	case "c++", "cpp", "cxx":
		return "main.cpp", nil
	case "c":
		return "main.c", nil
	case "java":
		return "Main.java", nil
	case "go", "golang":
		return "main.go", nil
	case "node", "nodejs", "js", "javascript":
		return "main.js", nil
	default:
		return "", fmt.Errorf("不支持的语言: %s", lang)
	}
}

func mustTool(names ...string) (string, error) {
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			if abs, err := filepath.Abs(p); err == nil {
				return abs, nil
			}
			return p, nil
		}
	}
	return "", fmt.Errorf("未找到工具: %s", strings.Join(names, "/"))
}

func languagePlan(lang string) (LanguagePlan, error) {
	switch lang {
	case "python", "python3", "py":
		py, err := mustTool("python3", "python")
		if err != nil {
			return LanguagePlan{}, err
		}
		return LanguagePlan{
			Name: "python3", SourceExt: ".py",
			Run: Step{Name: "run", Command: []string{py, "-u", "main.py"}},
		}, nil
	case "c++", "cpp", "cxx":
		cxx, err := mustTool("g++")
		if err != nil {
			return LanguagePlan{}, err
		}
		return LanguagePlan{
			Name: "cpp", SourceExt: ".cpp",
			Build: []Step{{Name: "compile", Command: []string{cxx, "-O2", "-std=c++17", "main.cpp", "-o", "main"}}},
			Run:   Step{Name: "run", Command: []string{"./main"}},
		}, nil
	case "c":
		cc, err := mustTool("gcc")
		if err != nil {
			return LanguagePlan{}, err
		}
		return LanguagePlan{
			Name: "c", SourceExt: ".c",
			Build: []Step{{Name: "compile", Command: []string{cc, "-O2", "main.c", "-o", "main"}}},
			Run:   Step{Name: "run", Command: []string{"./main"}},
		}, nil
	case "java":
		javac, err := mustTool("javac")
		if err != nil {
			return LanguagePlan{}, err
		}
		java, err := mustTool("java")
		if err != nil {
			return LanguagePlan{}, err
		}
		javaHome := os.Getenv("JAVA_HOME")
		if javaHome == "" {
			// .../bin/javac -> 上级为 JAVA_HOME
			javaHome = filepath.Dir(filepath.Dir(javac))
		}
		return LanguagePlan{
			Name: "java", SourceExt: ".java",
			Build: []Step{{
				Name: "compile", Command: []string{javac, "Main.java"},
				Env: []string{"JAVA_HOME=" + javaHome},
			}},
			Run: Step{
				Name: "run", Command: []string{java, "-Xss256k", "-Xmx128m", "Main"},
				Env: []string{"JAVA_HOME=" + javaHome},
			},
		}, nil
	case "go", "golang":
		goc, err := mustTool("go")
		if err != nil {
			return LanguagePlan{}, err
		}
		return LanguagePlan{
			Name: "go", SourceExt: ".go",
			Build: []Step{{
				Name: "compile",
				// -p 1：串行编译包，避免并行 fork 打满 pids/nproc
				Command: []string{goc, "build", "-p", "1", "-o", "main", "main.go"},
				Env: []string{
					"CGO_ENABLED=0",
					// cache 落在 workdir（磁盘），勿用 32m /tmp tmpfs
					"GOCACHE=.gocache",
					"GOPATH=.gopath",
					"GOTOOLCHAIN=local",
					"GOTELEMETRY=off",
					"GOMAXPROCS=2",
				},
			}},
			Run: Step{Name: "run", Command: []string{"./main"}},
		}, nil
	case "node", "nodejs", "js", "javascript":
		node, err := mustTool("node")
		if err != nil {
			return LanguagePlan{}, err
		}
		return LanguagePlan{
			Name: "node", SourceExt: ".js",
			Run: Step{Name: "run", Command: []string{node, "main.js"}},
		}, nil
	default:
		return LanguagePlan{}, fmt.Errorf("不支持的语言: %s", lang)
	}
}

func resolveCmdPath(cmd []string) ([]string, error) {
	if len(cmd) == 0 {
		return cmd, nil
	}
	out := append([]string{}, cmd...)
	if strings.HasPrefix(out[0], "./") || strings.Contains(out[0], "/") {
		return out, nil
	}
	p, err := exec.LookPath(out[0])
	if err != nil {
		return nil, fmt.Errorf("未找到命令 %s: %w", out[0], err)
	}
	abs, err := filepath.Abs(p)
	if err == nil {
		out[0] = abs
	} else {
		out[0] = p
	}
	return out, nil
}

// SafeJoin 将相对路径限制在 root 下，防止路径穿越。
func SafeJoin(root, rel string) (string, error) {
	if rel == "" || strings.Contains(rel, "\x00") || filepath.IsAbs(rel) {
		return "", fmt.Errorf("非法路径")
	}
	rel = filepath.Clean("/" + rel)
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", fmt.Errorf("非法路径")
	}
	full := filepath.Join(root, rel)
	cleanRoot := filepath.Clean(root)
	if full != cleanRoot && !strings.HasPrefix(full, cleanRoot+string(filepath.Separator)) {
		return "", fmt.Errorf("非法路径")
	}
	return full, nil
}
