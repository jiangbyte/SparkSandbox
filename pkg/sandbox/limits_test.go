package sandbox

import "testing"

func TestDefaultCompileLimitsWiderThanRun(t *testing.T) {
	run := DefaultLimits()
	compile := DefaultCompileLimits()
	if compile.CPUMs <= run.CPUMs || compile.ClockMs <= run.ClockMs {
		t.Fatalf("编译时间限额应宽于运行: compile=%+v run=%+v", compile, run)
	}
	if compile.MemoryKb <= run.MemoryKb || compile.Proc <= run.Proc {
		t.Fatalf("编译内存/进程限额应宽于运行: compile=%+v run=%+v", compile, run)
	}
	if compile.Network {
		t.Fatal("编译默认应禁网")
	}
}

func TestMergeLimitsKeepsRunOverride(t *testing.T) {
	got := MergeLimits(DefaultLimits(), Limits{CPUMs: 200, MemoryKb: 4096})
	if got.CPUMs != 200 || got.MemoryKb != 4096 || got.ClockMs != DefaultLimits().ClockMs {
		t.Fatalf("unexpected merge: %+v", got)
	}
}
