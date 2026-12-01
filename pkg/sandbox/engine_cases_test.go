package sandbox

import "testing"

func TestNormalizeTestCases(t *testing.T) {
	got, err := normalizeTestCases(&RunRequest{Stdin: "a"})
	if err != nil || len(got) != 1 || got[0].Stdin != "a" {
		t.Fatalf("stdin fallback: %#v err=%v", got, err)
	}
	got, err = normalizeTestCases(&RunRequest{
		Stdin: "ignored",
		TestCases: []TestCase{
			{Stdin: "1"},
			{ID: "x", Stdin: "2"},
		},
	})
	if err != nil || len(got) != 2 || got[0].ID != "1" || got[1].ID != "x" {
		t.Fatalf("test_cases: %#v err=%v", got, err)
	}
	_, err = normalizeTestCases(&RunRequest{TestCases: make([]TestCase, MaxTestCases+1)})
	if err == nil {
		t.Fatal("应拒绝过多测试点")
	}
}

func TestAggregateRunStep(t *testing.T) {
	all := aggregateRunStep(1, "run", []ExecResult{
		{ID: "1", Status: StatusAccepted, TimeMs: 10, WallTimeMs: 5, MemoryKb: 100, Stdout: "a"},
		{ID: "2", Status: StatusAccepted, TimeMs: 30, WallTimeMs: 7, MemoryKb: 80, Stdout: "b"},
	})
	if all.Status != StatusAccepted || all.TimeMs != 30 || all.MemoryKb != 100 || all.WallTimeMs != 12 {
		t.Fatalf("agg ok: %+v", all)
	}
	if len(all.Cases) != 2 || all.Message != "" || all.Cases == nil {
		t.Fatalf("cases 应完整且无判题 message: %+v", all)
	}
	fail := aggregateRunStep(1, "run", []ExecResult{
		{ID: "1", Status: StatusAccepted, TimeMs: 1, WallTimeMs: 1},
		{ID: "2", Status: StatusTLE, TimeMs: 9, WallTimeMs: 2, Message: "超时"},
	})
	if fail.Status != StatusTLE || fail.Message != "超时" {
		t.Fatalf("agg fail: %+v", fail)
	}
	single := aggregateRunStep(0, "run", []ExecResult{
		{ID: "1", Status: StatusAccepted, TimeMs: 3, Stdout: "x"},
	})
	if len(single.Cases) != 1 || single.Stdout != "x" || single.Cases[0].Stdout != "x" {
		t.Fatalf("single: %+v", single)
	}
}

func TestCachedStepResultShape(t *testing.T) {
	s := cachedStepResult(0, "compile")
	if !s.Cached || s.Status != StatusAccepted || s.Cases == nil || len(s.Cases) != 0 {
		t.Fatalf("cached shape: %+v", s)
	}
}
