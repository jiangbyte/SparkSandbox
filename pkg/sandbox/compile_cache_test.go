package sandbox

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCompileCacheKeyStable(t *testing.T) {
	files := []FileContent{{Path: "main.c", Content: []byte("int main(){return 0;}")}}
	build := []Step{{Name: "compile", Command: []string{"gcc", "-O2", "main.c", "-o", "main"}}}
	k1 := CompileCacheKey("c", build, files)
	k2 := CompileCacheKey("c", build, files)
	if k1 == "" || k1 != k2 {
		t.Fatalf("key unstable %s %s", k1, k2)
	}
	files2 := []FileContent{{Path: "main.c", Content: []byte("int main(){return 1;}")}}
	if CompileCacheKey("c", build, files2) == k1 {
		t.Fatal("不同源码应不同 key")
	}
}

func TestCompileCachePutGet(t *testing.T) {
	root := t.TempDir()
	cache, err := NewCompileCache(CompileCacheConfig{
		Enabled: true, Dir: filepath.Join(root, "cache"), TTL: time.Hour, MaxEntries: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(root, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(work, "main")
	if err := os.WriteFile(bin, []byte("ELF-fake"), 0o755); err != nil {
		t.Fatal(err)
	}
	key := CompileCacheKey("c", []Step{{Command: []string{"gcc"}}}, []FileContent{{Path: "main.c", Content: []byte("x")}})
	if err := cache.Put(key, "c", work, []string{"main"}); err != nil {
		t.Fatal(err)
	}
	work2 := filepath.Join(root, "work2")
	if err := os.MkdirAll(work2, 0o755); err != nil {
		t.Fatal(err)
	}
	if !cache.Get(key, work2) {
		t.Fatal("should hit")
	}
	got, err := os.ReadFile(filepath.Join(work2, "main"))
	if err != nil || string(got) != "ELF-fake" {
		t.Fatalf("restore failed: %v %q", err, got)
	}
	hits, misses := cache.Stats()
	if hits != 1 || misses != 0 {
		t.Fatalf("stats hits=%d misses=%d", hits, misses)
	}
}

func TestCompileCacheTTLExpire(t *testing.T) {
	root := t.TempDir()
	cache, err := NewCompileCache(CompileCacheConfig{
		Enabled: true, Dir: filepath.Join(root, "cache"), TTL: time.Millisecond, MaxEntries: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(root, "work")
	_ = os.MkdirAll(work, 0o755)
	_ = os.WriteFile(filepath.Join(work, "main"), []byte("x"), 0o755)
	key := "abc"
	if err := cache.Put(key, "c", work, []string{"main"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	work2 := filepath.Join(root, "work2")
	_ = os.MkdirAll(work2, 0o755)
	if cache.Get(key, work2) {
		t.Fatal("expired should miss")
	}
}
