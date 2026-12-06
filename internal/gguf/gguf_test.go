package gguf

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGGUF_ReadsShapeAndQuant(t *testing.T) {
	p := filepath.Join(t.TempDir(), "m.gguf")
	kvs := FakeModel("qwen3", "Qwen3 8B", 36, 32, 8, 4096, 40960, 15)
	kvs = append(kvs[:len(kvs)-1], KV{"qwen3.attention.key_length", uint32(128)}, KV{"general.size_label", "8B"}, kvs[len(kvs)-1])
	if err := WriteFake(p, kvs, 1024); err != nil {
		t.Fatal(err)
	}
	info, err := Read(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Arch != "qwen3" || info.Layers != 36 || info.KVHeads != 8 || info.KeyLen != 128 || info.TrainCtx != 40960 {
		t.Fatalf("shape: %+v", info)
	}
	if info.Quant != "Q4_K_M" || info.SizeLabel != "8B" || info.Name != "Qwen3 8B" {
		t.Fatalf("labels: %+v", info)
	}
	// 36 layers * 8192 tokens * 8 heads * (128+128) * 2 bytes
	if got, want := info.KVBytes(8192, "f16", "f16"), int64(36*8192*8*256*2); got != want {
		t.Fatalf("kv f16 = %d, want %d", got, want)
	}
	if info.KVBytes(8192, "q8_0", "q8_0") >= info.KVBytes(8192, "f16", "f16") {
		t.Fatal("q8_0 cache should be smaller than f16")
	}
}

func TestGGUF_SlidingWindowAndHybrid(t *testing.T) {
	p := filepath.Join(t.TempDir(), "g.gguf")
	kvs := FakeModel("gemma3", "g", 12, 8, 4, 2048, 131072, 7)
	kvs = append(kvs[:len(kvs)-1], KV{"gemma3.attention.sliding_window", uint32(1024)}, kvs[len(kvs)-1])
	if err := WriteFake(p, kvs, 0); err != nil {
		t.Fatal(err)
	}
	info, err := Read(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.SWAWindow != 1024 || info.SWALayers != 10 { // 12 - 12/6
		t.Fatalf("swa: %+v", info)
	}
	full := info.KVBytes(32768, "", "")
	noSWA := info
	noSWA.SWAWindow, noSWA.SWALayers = 0, 0
	if full >= noSWA.KVBytes(32768, "", "") {
		t.Fatal("sliding-window layers should keep a smaller cache")
	}

	h := filepath.Join(t.TempDir(), "h.gguf")
	kvs = FakeModel("qwen3next", "h", 8, 16, 2, 2048, 4096, 1)
	kvs = append(kvs[:len(kvs)-1], KV{"qwen3next.full_attention_interval", uint32(4)}, kvs[len(kvs)-1])
	if err := WriteFake(h, kvs, 0); err != nil {
		t.Fatal(err)
	}
	info, _ = Read(h)
	if info.AttnLayers != 2 {
		t.Fatalf("hybrid attn layers = %d, want 2", info.AttnLayers)
	}
}

func TestGGUF_ProjectorAndJunk(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "mmproj.gguf")
	if err := WriteFake(p, []KV{{"general.architecture", "clip"}}, 0); err != nil {
		t.Fatal(err)
	}
	info, err := Read(p)
	if err != nil || !info.Projector {
		t.Fatalf("projector: %+v %v", info, err)
	}
	junk := filepath.Join(dir, "junk.gguf")
	os.WriteFile(junk, []byte("not a model"), 0o644)
	if _, err := Read(junk); err != ErrNotGGUF {
		t.Fatalf("junk: %v", err)
	}
	trunc := filepath.Join(dir, "trunc.gguf")
	os.WriteFile(trunc, []byte("GGUF\x03\x00\x00\x00\x00"), 0o644)
	if _, err := Read(trunc); err == nil {
		t.Fatal("a truncated header should fail")
	}
}

func TestGGUF_SplitParts(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"big-00001-of-00002.gguf", "big-00002-of-00002.gguf"} {
		os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644)
	}
	if got := Parts(filepath.Join(dir, "big-00001-of-00002.gguf")); len(got) != 2 {
		t.Fatalf("parts: %v", got)
	}
	if part, total, ok := SplitPart("big-00002-of-00002.gguf"); !ok || part != 2 || total != 2 {
		t.Fatal("split part")
	}
}
