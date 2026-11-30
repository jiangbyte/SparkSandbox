//go:build linux

package integration_test

import (
	"context"
	"strings"
	"testing"

	pb "github.com/jiangbyte/light-sandbox/pb"
)

// TestOJMultiCaseCompileOnce：编译一次，按测试点多次运行（不再每测重编译）。
func TestOJMultiCaseCompileOnce(t *testing.T) {
	t.Run("http_cpp_three_cases", func(t *testing.T) {
		res := httpRun(t, map[string]any{
			"language": "cpp",
			"code": `#include <iostream>
using namespace std;
int main(){ long long a,b; if(cin>>a>>b) cout<<a+b<<endl; }
`,
			"test_cases": []map[string]any{
				{"id": "1", "stdin": "1 2\n"},
				{"id": "2", "stdin": "10 20\n"},
				{"id": "3", "stdin": "100 1\n"},
			},
			"limits": limitsOK(),
		})
		if res.Status != "Accepted" {
			t.Fatalf("status=%s msg=%q err=%q", res.Status, res.Message, res.Stderr)
		}
		if len(res.Cases) != 3 {
			t.Fatalf("cases=%d want 3: %+v", len(res.Cases), res.Cases)
		}
		want := []string{"3", "30", "101"}
		for i, c := range res.Cases {
			if c.Status != "Accepted" {
				t.Fatalf("case %s status=%s err=%q", c.Id, c.Status, c.Stderr)
			}
			if strings.TrimSpace(c.Stdout) != want[i] {
				t.Fatalf("case %s stdout=%q want %q", c.Id, c.Stdout, want[i])
			}
		}
		// 一条龙墙钟应接近「1 次编译 + 3 次运行」，远小于 3 次完整编译
		if res.WallTimeMs > 5000 {
			t.Fatalf("疑似每测重编译 wall=%dms", res.WallTimeMs)
		}
		t.Logf("cpp multicase ok wall=%dms cpu_peak=%d mem_peak=%d msg=%q", res.WallTimeMs, res.TimeMs, res.MemoryKb, res.Message)
	})

	t.Run("http_c_eight_cases_fast", func(t *testing.T) {
		cases := make([]map[string]any, 0, 8)
		for i := 0; i < 8; i++ {
			cases = append(cases, map[string]any{
				"id":    string(rune('a' + i)),
				"stdin": "3 4\n",
			})
		}
		res := httpRun(t, map[string]any{
			"language": "c",
			"code": `#include <stdio.h>
int main(){int a,b; if(scanf("%d%d",&a,&b)==2) printf("%d\n",a+b); return 0;}
`,
			"test_cases": cases,
			"limits":     limitsOK(),
		})
		if res.Status != "Accepted" || len(res.Cases) != 8 {
			t.Fatalf("status=%s cases=%d msg=%q", res.Status, len(res.Cases), res.Message)
		}
		for _, c := range res.Cases {
			if strings.TrimSpace(c.Stdout) != "7" {
				t.Fatalf("case %s out=%q", c.Id, c.Stdout)
			}
		}
		// 8 次若每次重编译，通常会明显更慢；阈值应稳在数秒内
		if res.WallTimeMs > 8000 {
			t.Fatalf("8 测墙钟过高 wall=%dms，可能重复编译", res.WallTimeMs)
		}
		t.Logf("c x8 wall=%dms", res.WallTimeMs)
	})

	t.Run("http_stop_on_fail", func(t *testing.T) {
		res := httpRun(t, map[string]any{
			"language": "python3",
			"code":     "import sys\nx=int(sys.stdin.read() or 0)\nraise SystemExit(1 if x==2 else 0)\n",
			"test_cases": []map[string]any{
				{"id": "ok1", "stdin": "1"},
				{"id": "bad", "stdin": "2"},
				{"id": "ok2", "stdin": "3"},
			},
			"stop_on_fail": true,
			"limits":       limitsOK(),
		})
		if res.Status == "Accepted" {
			t.Fatal("应在失败点停止")
		}
		if len(res.Cases) != 2 {
			t.Fatalf("stop_on_fail 应只跑到失败点, cases=%d", len(res.Cases))
		}
		if res.Cases[0].Status != "Accepted" || res.Cases[1].Status != "NonZeroExit" {
			t.Fatalf("cases=%+v", res.Cases)
		}
	})

	t.Run("grpc_java_multicase", func(t *testing.T) {
		cli := grpcClient(t)
		res, err := cli.Run(context.Background(), &pb.RunRequest{
			Language: "java",
			Code: `import java.util.*;
public class Main {
  public static void main(String[] a){
    Scanner sc=new Scanner(System.in);
    System.out.println(sc.nextInt()+sc.nextInt());
  }
}
`,
			TestCases: []*pb.TestCase{
				{Id: "1", Stdin: "1 1\n"},
				{Id: "2", Stdin: "2 3\n"},
			},
			Limits: &pb.Limits{CpuMs: 10000, ClockMs: 20000, MemoryKb: 512000, OutputKb: 1024, Proc: 128, StackKb: 65536, FileSizeKb: 65536},
		})
		if err != nil {
			t.Fatal(err)
		}
		if res.Status != "Accepted" || len(res.Cases) != 2 {
			t.Fatalf("status=%s cases=%d msg=%q err=%q", res.Status, len(res.Cases), res.Message, res.Stderr)
		}
		if strings.TrimSpace(res.Cases[0].Stdout) != "2" || strings.TrimSpace(res.Cases[1].Stdout) != "5" {
			t.Fatalf("cases out=%q / %q", res.Cases[0].Stdout, res.Cases[1].Stdout)
		}
	})

	t.Run("grpc_cpp_multicase_stop", func(t *testing.T) {
		cli := grpcClient(t)
		res, err := cli.Run(context.Background(), &pb.RunRequest{
			Language: "cpp",
			Code: `#include <iostream>
using namespace std;
int main(){ long long a,b; if(!(cin>>a>>b)) return 2; if(a<0) return 1; cout<<a+b<<endl; }
`,
			TestCases: []*pb.TestCase{
				{Id: "1", Stdin: "4 5\n"},
				{Id: "2", Stdin: "-1 0\n"},
				{Id: "3", Stdin: "8 1\n"},
			},
			StopOnFail: true,
			Limits:     &pb.Limits{CpuMs: 5000, ClockMs: 10000, MemoryKb: 262144, OutputKb: 1024, Proc: 64, StackKb: 65536, FileSizeKb: 32768},
		})
		if err != nil {
			t.Fatal(err)
		}
		if res.Status == "Accepted" {
			t.Fatal("第 2 点应失败")
		}
		if len(res.Cases) != 2 {
			t.Fatalf("stop_on_fail cases=%d want 2", len(res.Cases))
		}
		if strings.TrimSpace(res.Cases[0].Stdout) != "9" || res.Cases[0].Status != "Accepted" {
			t.Fatalf("case1=%+v", res.Cases[0])
		}
		if res.Cases[1].Status != "NonZeroExit" {
			t.Fatalf("case2 status=%s", res.Cases[1].Status)
		}
	})
}
