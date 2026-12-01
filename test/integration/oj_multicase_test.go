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
		body := cppHTTP(`#include <iostream>
using namespace std;
int main(){ long long a,b; if(cin>>a>>b) cout<<a+b<<endl; }
`, limitsOK())
		body["test_cases"] = []map[string]any{
			{"id": "1", "stdin": "1 2\n"},
			{"id": "2", "stdin": "10 20\n"},
			{"id": "3", "stdin": "100 1\n"},
		}
		res := httpRun(t, body)
		if res.Status != "Accepted" {
			t.Fatalf("status=%s msg=%q err=%q", res.Status, res.Message, lastStderr(res))
		}
		if len(lastCases(res)) != 3 {
			t.Fatalf("cases=%d want 3: %+v", len(lastCases(res)), lastCases(res))
		}
		want := []string{"3", "30", "101"}
		for i, c := range lastCases(res) {
			if c.Status != "Accepted" {
				t.Fatalf("case %s status=%s err=%q", c.Id, c.Status, c.Stderr)
			}
			if strings.TrimSpace(c.Stdout) != want[i] {
				t.Fatalf("case %s stdout=%q want %q", c.Id, c.Stdout, want[i])
			}
		}
		// 一条龙墙钟应接近「1 次编译 + 3 次运行」，远小于 3 次完整编译
		if lastWallMs(res) > 5000 {
			t.Fatalf("疑似每测重编译 wall=%dms", lastWallMs(res))
		}
		t.Logf("cpp multicase ok wall=%dms cpu_peak=%d mem_peak=%d msg=%q", lastWallMs(res), lastTimeMs(res), lastMemKb(res), res.Message)
	})

	t.Run("http_c_eight_cases_fast", func(t *testing.T) {
		cases := make([]map[string]any, 0, 8)
		for i := 0; i < 8; i++ {
			cases = append(cases, map[string]any{
				"id":    string(rune('a' + i)),
				"stdin": "3 4\n",
			})
		}
		body := cHTTP(`#include <stdio.h>
int main(){int a,b; if(scanf("%d%d",&a,&b)==2) printf("%d\n",a+b); return 0;}
`, limitsOK())
		body["test_cases"] = cases
		res := httpRun(t, body)
		if res.Status != "Accepted" || len(lastCases(res)) != 8 {
			t.Fatalf("status=%s cases=%d msg=%q", res.Status, len(lastCases(res)), res.Message)
		}
		for _, c := range lastCases(res) {
			if strings.TrimSpace(c.Stdout) != "7" {
				t.Fatalf("case %s out=%q", c.Id, c.Stdout)
			}
		}
		// 8 次若每次重编译，通常会明显更慢；阈值应稳在数秒内
		if lastWallMs(res) > 8000 {
			t.Fatalf("8 测墙钟过高 wall=%dms，可能重复编译", lastWallMs(res))
		}
		t.Logf("c x8 wall=%dms", lastWallMs(res))
	})

	t.Run("http_stop_on_fail", func(t *testing.T) {
		body := pyHTTP("import sys\nx=int(sys.stdin.read() or 0)\nraise SystemExit(1 if x==2 else 0)\n", limitsOK())
		body["test_cases"] = []map[string]any{
			{"id": "ok1", "stdin": "1"},
			{"id": "bad", "stdin": "2"},
			{"id": "ok2", "stdin": "3"},
		}
		body["stop_on_fail"] = true
		res := httpRun(t, body)
		if res.Status == "Accepted" {
			t.Fatal("应在失败点停止")
		}
		if len(lastCases(res)) != 2 {
			t.Fatalf("stop_on_fail 应只跑到失败点, cases=%d", len(lastCases(res)))
		}
		if lastCases(res)[0].Status != "Accepted" || lastCases(res)[1].Status != "NonZeroExit" {
			t.Fatalf("cases=%+v", lastCases(res))
		}
	})

	t.Run("grpc_java_multicase", func(t *testing.T) {
		cli := grpcClient(t)
		req := langPB("java", `import java.util.*;
public class Main {
  public static void main(String[] a){
    Scanner sc=new Scanner(System.in);
    System.out.println(sc.nextInt()+sc.nextInt());
  }
}
`, map[string]any{"cpu_ms": 10000, "clock_ms": 20000, "memory_kb": 512000, "output_kb": 1024, "proc": 128, "stack_kb": 65536, "file_size_kb": 65536})
		req.TestCases = []*pb.TestCase{
			{Id: "1", Stdin: "1 1\n"},
			{Id: "2", Stdin: "2 3\n"},
		}
		res, err := cli.Run(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		cases := pbCases(res)
		if res.Status != "Accepted" || len(cases) != 2 {
			t.Fatalf("status=%s cases=%d msg=%q err=%q", res.Status, len(cases), res.Message, pbStderr(res))
		}
		if strings.TrimSpace(cases[0].Stdout) != "2" || strings.TrimSpace(cases[1].Stdout) != "5" {
			t.Fatalf("cases out=%q / %q", cases[0].Stdout, cases[1].Stdout)
		}
	})

	t.Run("grpc_cpp_multicase_stop", func(t *testing.T) {
		cli := grpcClient(t)
		req := langPB("cpp", `#include <iostream>
using namespace std;
int main(){ long long a,b; if(!(cin>>a>>b)) return 2; if(a<0) return 1; cout<<a+b<<endl; }
`, map[string]any{"cpu_ms": 5000, "clock_ms": 10000, "memory_kb": 262144, "output_kb": 1024, "proc": 64, "stack_kb": 65536, "file_size_kb": 32768})
		req.TestCases = []*pb.TestCase{
			{Id: "1", Stdin: "4 5\n"},
			{Id: "2", Stdin: "-1 0\n"},
			{Id: "3", Stdin: "8 1\n"},
		}
		req.StopOnFail = true
		res, err := cli.Run(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		if res.Status == "Accepted" {
			t.Fatal("第 2 点应失败")
		}
		cases := pbCases(res)
		if len(cases) != 2 {
			t.Fatalf("stop_on_fail cases=%d want 2", len(cases))
		}
		if strings.TrimSpace(cases[0].Stdout) != "9" || cases[0].Status != "Accepted" {
			t.Fatalf("case1=%+v", cases[0])
		}
		if cases[1].Status != "NonZeroExit" {
			t.Fatalf("case2 status=%s", cases[1].Status)
		}
	})
}
