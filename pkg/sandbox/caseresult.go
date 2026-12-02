package sandbox

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jiangbyte/light-sandbox/pkg/sandbox/linux"
)

// prepareOutputDir 在 OutputRoot 下创建本次运行目录，返回绝对路径与相对 output_dir。
func (e *Engine) prepareOutputDir() (absDir, relDir string, err error) {
	root := e.cfg.OutputRoot
	if root == "" {
		return "", "", fmt.Errorf("未配置 OutputRoot")
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", "", fmt.Errorf("创建 OutputRoot 失败")
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", "", fmt.Errorf("生成输出目录失败")
	}
	relDir = "run-" + hex.EncodeToString(b[:])
	absDir, err = linux.SafeJoin(root, relDir)
	if err != nil {
		return "", "", fmt.Errorf("非法输出目录")
	}
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return "", "", fmt.Errorf("创建输出目录失败")
	}
	return absDir, relDir, nil
}

// writeCaseOutputs 将单点 stdout/stderr 落到输出目录，并回填相对路径字段。
func writeCaseOutputs(outputRoot, relOutDir, absOutDir string, c *ExecResult) error {
	safeID := sanitizeCaseFileID(c.ID)
	stdoutName := safeID + ".stdout"
	stderrName := safeID + ".stderr"
	if err := os.WriteFile(filepath.Join(absOutDir, stdoutName), []byte(c.Stdout), 0o644); err != nil {
		return fmt.Errorf("写入 stdout 失败")
	}
	if err := os.WriteFile(filepath.Join(absOutDir, stderrName), []byte(c.Stderr), 0o644); err != nil {
		return fmt.Errorf("写入 stderr 失败")
	}
	c.StdoutFile = filepath.ToSlash(filepath.Join(relOutDir, stdoutName))
	c.StderrFile = filepath.ToSlash(filepath.Join(relOutDir, stderrName))
	c.Stdout = ""
	c.Stderr = ""
	_ = outputRoot
	return nil
}

// writeCasesJSONL 将已跑测点明细写成 cases.jsonl（相对 OutputRoot 的路径）。
func writeCasesJSONL(absOutDir, relOutDir string, cases []ExecResult) (relFile string, err error) {
	path := filepath.Join(absOutDir, "cases.jsonl")
	f, err := os.Create(path)
	if err != nil {
		return "", fmt.Errorf("创建 cases.jsonl 失败")
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, c := range cases {
		rec := caseFileRecord{
			ID: c.ID, Status: c.Status, ExitCode: c.ExitCode, Signal: c.Signal,
			TimeMs: c.TimeMs, WallTimeMs: c.WallTimeMs, MemoryKb: c.MemoryKb,
			StdoutFile: c.StdoutFile, StderrFile: c.StderrFile,
			Message: c.Message, OOMKilled: c.OOMKilled,
		}
		if err := enc.Encode(&rec); err != nil {
			return "", fmt.Errorf("写入 cases.jsonl 失败")
		}
	}
	return filepath.ToSlash(filepath.Join(relOutDir, "cases.jsonl")), nil
}

// sanitizeCaseFileID 去掉路径分隔等危险字符，避免落盘文件名逃逸。
func sanitizeCaseFileID(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return "case"
	}
	var b strings.Builder
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "." || out == ".." || out == "" {
		return "case"
	}
	return out
}
