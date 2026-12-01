//go:build linux

package integration_test

import (
	"strings"
	"testing"
)

// ACM / OI / 文件 IO / 交互式（预置 stdin 模拟）等评测形态。
func TestOJStylesACM_OI_Interactive(t *testing.T) {
	t.Run("acm_multicase", func(t *testing.T) {
		// 首行 T，随后 T 组 a b → a+b（经典 ACM 多测）
		body := pyHTTP(`
import sys
it=iter(sys.stdin.read().split())
t=int(next(it))
for _ in range(t):
    a=int(next(it)); b=int(next(it))
    print(a+b)
`, limitsOK())
		body["stdin"] = "3\n1 2\n10 20\n100 1\n"
		res := httpRun(t, body)
		if res.Status != "Accepted" {
			t.Fatalf("status=%s err=%q", res.Status, lastStderr(res))
		}
		got := strings.Fields(lastStdout(res))
		want := []string{"3", "30", "101"}
		if len(got) != len(want) {
			t.Fatalf("stdout=%q want %v", lastStdout(res), want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("stdout=%q want %v", lastStdout(res), want)
			}
		}
	})

	t.Run("acm_cpp_fastio", func(t *testing.T) {
		body := cppHTTP(`#include <iostream>
using namespace std;
int main(){
  ios::sync_with_stdio(false);
  cin.tie(nullptr);
  int T; if(!(cin>>T)) return 0;
  while(T--){ long long a,b; cin>>a>>b; cout<<a+b<<"\n"; }
}
`, limitsOK())
		body["stdin"] = "2\n7 8\n9 10\n"
		res := httpRun(t, body)
		if res.Status != "Accepted" || !strings.Contains(lastStdout(res), "15") || !strings.Contains(lastStdout(res), "19") {
			t.Fatalf("status=%s out=%q err=%q", res.Status, lastStdout(res), lastStderr(res))
		}
	})

	t.Run("oi_single_file_stdin", func(t *testing.T) {
		// OI 常见：单组、较大输入，只输出一个答案
		var b strings.Builder
		b.WriteString("1000\n")
		sum := 0
		for i := 1; i <= 1000; i++ {
			b.WriteString("1\n")
			sum++
		}
		body := pyHTTP(`
import sys
data=sys.stdin.buffer.read().split()
n=int(data[0])
print(sum(map(int, data[1:1+n])))
`, limitsOK())
		body["stdin"] = b.String()
		res := httpRun(t, body)
		if res.Status != "Accepted" || strings.TrimSpace(lastStdout(res)) != "1000" {
			t.Fatalf("status=%s out=%q sum_expect=%d err=%q", res.Status, lastStdout(res), sum, lastStderr(res))
		}
	})

	t.Run("oi_file_io", func(t *testing.T) {
		// OI 文件读写：读 problem.in，写 problem.out，再回显 stdout 便于取结果
		body := pyHTTP(`
a,b=map(int, open('problem.in').read().split())
open('problem.out','w').write(str(a*b)+'\n')
print(open('problem.out').read().strip())
`, limitsOK())
		body["files"] = []map[string]any{
			{"path": "problem.in", "content": "4 5\n"},
			{"path": "main.py", "content": `
a,b=map(int, open('problem.in').read().split())
open('problem.out','w').write(str(a*b)+'\n')
print(open('problem.out').read().strip())
`},
		}
		res := httpRun(t, body)
		if res.Status != "Accepted" || strings.TrimSpace(lastStdout(res)) != "20" {
			t.Fatalf("status=%s out=%q err=%q", res.Status, lastStdout(res), lastStderr(res))
		}
	})

	t.Run("oi_cpp_file_io", func(t *testing.T) {
		// 文件 IO：读 problem.in、写 problem.out，并回显 stdout（沙箱只回传 stdout/stderr）
		body := cppHTTP(`#include <cstdio>
int main(){
  FILE* in=fopen("problem.in","r");
  int a,b; fscanf(in,"%d%d",&a,&b); fclose(in);
  FILE* out=fopen("problem.out","w");
  fprintf(out,"%d\n", a-b); fclose(out);
  printf("%d\n", a-b);
  return 0;
}
`, limitsOK())
		body["files"] = []map[string]any{
			{"path": "problem.in", "content": "6 7\n"},
			{"path": "main.cpp", "content": `#include <cstdio>
int main(){
  FILE* in=fopen("problem.in","r");
  int a,b; fscanf(in,"%d%d",&a,&b); fclose(in);
  FILE* out=fopen("problem.out","w");
  fprintf(out,"%d\n", a-b); fclose(out);
  printf("%d\n", a-b);
  return 0;
}
`},
		}
		res := httpRun(t, body)
		if res.Status != "Accepted" || strings.TrimSpace(lastStdout(res)) != "-1" {
			t.Fatalf("status=%s out=%q err=%q", res.Status, lastStdout(res), lastStderr(res))
		}
	})

	t.Run("interactive_line_flush", func(t *testing.T) {
		// 交互题形态：逐行问询；本沙箱为批量 stdin，用预置应答模拟交互器
		// 协议：程序读 n，再读 n 个提示词，各回复一行
		body := pyHTTP(`
import sys
def out(s):
    print(s, flush=True)
n=int(sys.stdin.readline())
for i in range(n):
    q=sys.stdin.readline().strip()
    out('echo:'+q)
out('done')
`, limitsOK())
		body["stdin"] = "3\nping\npong\nxyz\n"
		res := httpRun(t, body)
		if res.Status != "Accepted" {
			t.Fatalf("status=%s err=%q", res.Status, lastStderr(res))
		}
		lines := strings.Split(strings.TrimSpace(lastStdout(res)), "\n")
		want := []string{"echo:ping", "echo:pong", "echo:xyz", "done"}
		if len(lines) != len(want) {
			t.Fatalf("out=%q", lastStdout(res))
		}
		for i := range want {
			if lines[i] != want[i] {
				t.Fatalf("out=%q", lastStdout(res))
			}
		}
	})

	t.Run("interactive_guess_scripted", func(t *testing.T) {
		// 猜数：预置交互器应答（非自适应特判，验证 flush + 多轮读写）
		body := pyHTTP(`
import sys
def ask(x):
    print('?', x, flush=True)
    return sys.stdin.readline().strip()
# 交互器预置：对 ? 1 / ? 2 / ? 3 的应答已在 stdin
lo,hi=1,3
ans=None
for x in range(lo,hi+1):
    r=ask(x)
    if r=='yes':
        ans=x
        break
print('!', ans, flush=True)
`, limitsOK())
		body["stdin"] = "no\nno\nyes\n"
		res := httpRun(t, body)
		if res.Status != "Accepted" {
			t.Fatalf("status=%s err=%q", res.Status, lastStderr(res))
		}
		if !strings.Contains(lastStdout(res), "! 3") {
			t.Fatalf("stdout=%q", lastStdout(res))
		}
	})

	t.Run("runtime_error", func(t *testing.T) {
		res := httpRun(t, pyHTTP("raise SystemExit(1)\n", limitsOK()))
		if res.Status != "NonZeroExit" {
			t.Fatalf("got %s", res.Status)
		}
	})

	t.Run("empty_stdin", func(t *testing.T) {
		body := pyHTTP("import sys\nprint('EOF' if sys.stdin.read()=='' else 'DATA')\n", limitsOK())
		body["stdin"] = ""
		res := httpRun(t, body)
		if res.Status != "Accepted" || !strings.Contains(lastStdout(res), "EOF") {
			t.Fatalf("status=%s out=%q", res.Status, lastStdout(res))
		}
	})
}

func TestLLMStylesExtended(t *testing.T) {
	t.Run("repl_multiline_stdin", func(t *testing.T) {
		body := pyHTTP(`
import sys
acc=0
for line in sys.stdin:
    line=line.strip()
    if not line: continue
    if line=='end':
        break
    acc+=int(line)
print(acc)
`, limitsOK())
		body["stdin"] = "10\n20\n30\nend\n"
		res := httpRun(t, body)
		if res.Status != "Accepted" || strings.TrimSpace(lastStdout(res)) != "60" {
			t.Fatalf("status=%s out=%q", res.Status, lastStdout(res))
		}
	})

	t.Run("stderr_separate", func(t *testing.T) {
		res := httpRun(t, pyHTTP("import sys\nprint('OUT')\nprint('ERR', file=sys.stderr)\n", limitsOK()))
		if res.Status != "Accepted" {
			t.Fatalf("status=%s", res.Status)
		}
		if !strings.Contains(lastStdout(res), "OUT") || strings.Contains(lastStdout(res), "ERR") {
			t.Fatalf("stdout 应仅含 OUT: %q", lastStdout(res))
		}
		if !strings.Contains(lastStderr(res), "ERR") {
			t.Fatalf("stderr=%q", lastStderr(res))
		}
	})

	t.Run("write_then_read_artifact", func(t *testing.T) {
		res := httpRun(t, pyHTTP(`
from pathlib import Path
p=Path('artifact.json')
p.write_text('{"ok":true,"n":42}')
print(p.read_text())
`, limitsOK()))
		if res.Status != "Accepted" || !strings.Contains(lastStdout(res), `"n":42`) {
			t.Fatalf("status=%s out=%q err=%q", res.Status, lastStdout(res), lastStderr(res))
		}
	})

	t.Run("java_acm_ab", func(t *testing.T) {
		body := javaHTTP(`import java.util.*;
public class Main {
  public static void main(String[] args){
    Scanner sc=new Scanner(System.in);
    int t=sc.nextInt();
    while(t-->0){
      System.out.println(sc.nextInt()+sc.nextInt());
    }
  }
}
`, limitsOK())
		body["stdin"] = "2\n1 1\n2 3\n"
		res := httpRun(t, body)
		if res.Status != "Accepted" {
			t.Fatalf("status=%s err=%q", res.Status, lastStderr(res))
		}
		fields := strings.Fields(lastStdout(res))
		if len(fields) < 2 || fields[0] != "2" || fields[1] != "5" {
			t.Fatalf("stdout=%q", lastStdout(res))
		}
	})

	t.Run("c_printf_acm", func(t *testing.T) {
		body := cHTTP(`#include <stdio.h>
int main(){
  int T,a,b; if(scanf("%d",&T)!=1) return 0;
  while(T--){ scanf("%d%d",&a,&b); printf("%d\n",a+b); }
  return 0;
}
`, limitsOK())
		body["stdin"] = "2\n4 5\n6 7\n"
		res := httpRun(t, body)
		if res.Status != "Accepted" || !strings.Contains(lastStdout(res), "9") || !strings.Contains(lastStdout(res), "13") {
			t.Fatalf("status=%s out=%q err=%q", res.Status, lastStdout(res), lastStderr(res))
		}
	})

	t.Run("clock_bound_sleep", func(t *testing.T) {
		res := httpRun(t, pyHTTP("import time\ntime.sleep(2)\nprint('late')\n", map[string]any{
			"cpu_ms": 5000, "clock_ms": 500, "memory_kb": 65536,
			"output_kb": 64, "proc": 16,
		}))
		if res.Status != "TimeLimitExceeded" {
			t.Fatalf("墙钟应触发 TLE, got %s", res.Status)
		}
	})
}
