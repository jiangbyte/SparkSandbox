//go:build linux

package integration_test

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type caseLine struct {
	ID         string `json:"id"`
	Status     string `json:"status"`
	StdoutFile string `json:"stdout_file"`
	StderrFile string `json:"stderr_file"`
}

// seedCaseDir 在 e2e WorkDir/cases 下写入测点目录。
func seedCaseDir(t *testing.T, rel string, inputs map[string]string) {
	t.Helper()
	dir := filepath.Join(sandboxWorkDir, "cases", rel)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range inputs {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func readCasesJSONL(t *testing.T, rel string) []caseLine {
	t.Helper()
	path := filepath.Join(sandboxWorkDir, "outputs", rel)
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []caseLine
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var c caseLine
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			t.Fatalf("jsonl: %v line=%s", err, line)
		}
		out = append(out, c)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func readOutputFile(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(sandboxWorkDir, "outputs", rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestOJMultiCaseCompileOnce：编译一次，按目录测点多次运行；明细落盘。
func TestOJMultiCaseCompileOnce(t *testing.T) {
	t.Run("http_cpp_three_cases", func(t *testing.T) {
		seedCaseDir(t, "e2e/cpp3", map[string]string{
			"1.in": "1 2\n",
			"2.in": "10 20\n",
			"3.in": "100 1\n",
		})
		body := cppHTTP(`#include <iostream>
using namespace std;
int main(){ long long a,b; if(cin>>a>>b) cout<<a+b<<endl; }
`, limitsOK())
		body["test_case_dir"] = "e2e/cpp3"
		res := httpRun(t, body)
		if res.Status != "Accepted" {
			t.Fatalf("status=%s msg=%q err=%q", res.Status, res.Message, lastStderr(res))
		}
		if res.CaseCount != 3 || res.CaseFinished != 3 || res.CasesFile == "" {
			t.Fatalf("summary count=%d finished=%d file=%q", res.CaseCount, res.CaseFinished, res.CasesFile)
		}
		if len(lastCases(res)) != 0 {
			t.Fatalf("多测 cases 应为空, got %d", len(lastCases(res)))
		}
		lines := readCasesJSONL(t, res.CasesFile)
		if len(lines) != 3 {
			t.Fatalf("jsonl lines=%d", len(lines))
		}
		want := []string{"3", "30", "101"}
		for i, c := range lines {
			if c.Status != "Accepted" {
				t.Fatalf("case %s status=%s", c.ID, c.Status)
			}
			if strings.TrimSpace(readOutputFile(t, c.StdoutFile)) != want[i] {
				t.Fatalf("case %s stdout want %q", c.ID, want[i])
			}
		}
		if lastWallMs(res) > 5000 {
			t.Fatalf("疑似每测重编译 wall=%dms", lastWallMs(res))
		}
		t.Logf("cpp multicase ok wall=%dms cases_file=%s", lastWallMs(res), res.CasesFile)
	})

	t.Run("http_c_eight_cases_fast", func(t *testing.T) {
		inputs := map[string]string{}
		for i := 1; i <= 8; i++ {
			inputs[itoa(i)+".in"] = "3 4\n"
		}
		seedCaseDir(t, "e2e/c8", inputs)
		body := cHTTP(`#include <stdio.h>
int main(){int a,b; if(scanf("%d%d",&a,&b)==2) printf("%d\n",a+b); return 0;}
`, limitsOK())
		body["test_case_dir"] = "e2e/c8"
		res := httpRun(t, body)
		if res.Status != "Accepted" || res.CaseFinished != 8 {
			t.Fatalf("status=%s finished=%d msg=%q", res.Status, res.CaseFinished, res.Message)
		}
		for _, c := range readCasesJSONL(t, res.CasesFile) {
			if strings.TrimSpace(readOutputFile(t, c.StdoutFile)) != "7" {
				t.Fatalf("case %s out bad", c.ID)
			}
		}
		if lastWallMs(res) > 8000 {
			t.Fatalf("8 测墙钟过高 wall=%dms，可能重复编译", lastWallMs(res))
		}
		t.Logf("c x8 wall=%dms", lastWallMs(res))
	})

	t.Run("http_stop_on_fail", func(t *testing.T) {
		seedCaseDir(t, "e2e/stop", map[string]string{
			"1.in": "1",
			"2.in": "2",
			"3.in": "3",
		})
		body := pyHTTP("import sys\nx=int(sys.stdin.read() or 0)\nraise SystemExit(1 if x==2 else 0)\n", limitsOK())
		body["test_case_dir"] = "e2e/stop"
		body["stop_on_fail"] = true
		res := httpRun(t, body)
		if res.Status == "Accepted" {
			t.Fatal("应在失败点停止")
		}
		if res.CaseCount != 3 || res.CaseFinished != 2 {
			t.Fatalf("count=%d finished=%d", res.CaseCount, res.CaseFinished)
		}
		lines := readCasesJSONL(t, res.CasesFile)
		if len(lines) != 2 || lines[0].Status != "Accepted" || lines[1].Status != "NonZeroExit" {
			t.Fatalf("lines=%+v", lines)
		}
	})

	t.Run("grpc_java_multicase", func(t *testing.T) {
		seedCaseDir(t, "e2e/java2", map[string]string{
			"1.in": "1 1\n",
			"2.in": "2 3\n",
		})
		cli := grpcClient(t)
		req := langPB("java", `import java.util.*;
public class Main {
  public static void main(String[] a){
    Scanner sc=new Scanner(System.in);
    System.out.println(sc.nextInt()+sc.nextInt());
  }
}
`, map[string]any{"cpu_ms": 10000, "clock_ms": 20000, "memory_kb": 512000, "output_kb": 1024, "proc": 128, "stack_kb": 65536, "file_size_kb": 65536})
		req.TestCaseDir = "e2e/java2"
		res, err := cli.Run(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		if res.Status != "Accepted" || res.CaseFinished != 2 || len(pbCases(res)) != 0 {
			t.Fatalf("status=%s finished=%d cases=%d msg=%q", res.Status, res.CaseFinished, len(pbCases(res)), res.Message)
		}
		lines := readCasesJSONL(t, res.CasesFile)
		if len(lines) != 2 {
			t.Fatalf("jsonl=%d", len(lines))
		}
		if strings.TrimSpace(readOutputFile(t, lines[0].StdoutFile)) != "2" ||
			strings.TrimSpace(readOutputFile(t, lines[1].StdoutFile)) != "5" {
			t.Fatalf("stdout mismatch: %+v", lines)
		}
	})

	t.Run("grpc_cpp_multicase_stop", func(t *testing.T) {
		seedCaseDir(t, "e2e/cppstop", map[string]string{
			"1.in": "4 5\n",
			"2.in": "-1 0\n",
			"3.in": "8 1\n",
		})
		cli := grpcClient(t)
		req := langPB("cpp", `#include <iostream>
using namespace std;
int main(){ long long a,b; if(!(cin>>a>>b)) return 2; if(a<0) return 1; cout<<a+b<<endl; }
`, map[string]any{"cpu_ms": 5000, "clock_ms": 10000, "memory_kb": 262144, "output_kb": 1024, "proc": 64, "stack_kb": 65536, "file_size_kb": 32768})
		req.TestCaseDir = "e2e/cppstop"
		req.StopOnFail = true
		res, err := cli.Run(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		if res.Status == "Accepted" {
			t.Fatal("第 2 点应失败")
		}
		if res.CaseFinished != 2 {
			t.Fatalf("finished=%d want 2", res.CaseFinished)
		}
		lines := readCasesJSONL(t, res.CasesFile)
		if len(lines) != 2 || lines[0].Status != "Accepted" || lines[1].Status != "NonZeroExit" {
			t.Fatalf("lines=%+v", lines)
		}
		if strings.TrimSpace(readOutputFile(t, lines[0].StdoutFile)) != "9" {
			t.Fatalf("case1 stdout bad")
		}
	})
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [16]byte
	n := len(b)
	for i > 0 {
		n--
		b[n] = byte('0' + i%10)
		i /= 10
	}
	return string(b[n:])
}
