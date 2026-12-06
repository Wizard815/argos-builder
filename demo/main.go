// Command demo runs Argos Builder against made-up model files (headers
// only, no weights) and a stand-in OpenAI server, for trying the page and
// taking screenshots:
//
//	go run ./demo            # then open http://localhost:8082
package main

import (
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"

	"github.com/Wizard815/argos-builder/internal/gguf"
	"github.com/Wizard815/argos-builder/internal/models"
	"github.com/Wizard815/argos-builder/internal/profile"
	"github.com/Wizard815/argos-builder/internal/web"
)

func main() {
	dir := os.Getenv("AB_DEMO_DIR") // a fixed folder makes tidier screenshots
	var err error
	if dir == "" {
		if dir, err = os.MkdirTemp("", "argos-builder-demo-"); err != nil {
			log.Fatal(err)
		}
	}
	root := filepath.Join(dir, "models")
	must := func(err error) {
		if err != nil {
			log.Fatal(err)
		}
	}
	for _, d := range []string{"qwen3", "gemma3", "qwen3-moe", "embed"} {
		must(os.MkdirAll(filepath.Join(root, d), 0o755))
	}
	withKV := func(base []gguf.KV, extra ...gguf.KV) []gguf.KV {
		tok := base[len(base)-1]
		return append(append(base[:len(base)-1], extra...), tok)
	}
	// sizes are padded so the list shows something like the real files' sizes (sparse, no disk used)
	type fake struct {
		path string
		kv   []gguf.KV
	}
	files := []fake{
		{"qwen3/Qwen3-8B-Q4_K_M.gguf", withKV(gguf.FakeModel("qwen3", "Qwen3 8B", 36, 32, 8, 4096, 40960, 15),
			gguf.KV{Key: "qwen3.attention.key_length", Value: uint32(128)}, gguf.KV{Key: "general.size_label", Value: "8B"})},
		{"gemma3/gemma-3-27b-it-Q4_K_M.gguf", withKV(gguf.FakeModel("gemma3", "Gemma 3 27B", 62, 32, 16, 5376, 131072, 15),
			gguf.KV{Key: "gemma3.attention.key_length", Value: uint32(128)}, gguf.KV{Key: "gemma3.attention.sliding_window", Value: uint32(1024)}, gguf.KV{Key: "general.size_label", Value: "27B"})},
		{"gemma3/mmproj-gemma-3-27b-F16.gguf", []gguf.KV{{Key: "general.architecture", Value: "clip"}}},
		{"qwen3-moe/Qwen3-30B-A3B-Q8_0-00001-of-00002.gguf", withKV(gguf.FakeModel("qwen3moe", "Qwen3 30B A3B", 48, 32, 4, 2048, 40960, 7),
			gguf.KV{Key: "qwen3moe.attention.key_length", Value: uint32(128)}, gguf.KV{Key: "qwen3moe.expert_count", Value: uint32(128)},
			gguf.KV{Key: "qwen3moe.expert_used_count", Value: uint32(8)}, gguf.KV{Key: "general.size_label", Value: "30B-A3B"})},
		{"embed/nomic-embed-text-v1.5.f16.gguf", gguf.FakeModel("nomic-bert", "nomic-embed-text-v1.5", 12, 12, 12, 768, 2048, 1)},
	}
	sizes := map[string]int64{
		"qwen3/Qwen3-8B-Q4_K_M.gguf": 5_030_000_000, "gemma3/gemma-3-27b-it-Q4_K_M.gguf": 16_500_000_000,
		"gemma3/mmproj-gemma-3-27b-F16.gguf": 858_000_000, "qwen3-moe/Qwen3-30B-A3B-Q8_0-00001-of-00002.gguf": 16_000_000_000,
		"embed/nomic-embed-text-v1.5.f16.gguf": 274_000_000,
	}
	for _, f := range files {
		p := filepath.Join(root, f.path)
		must(gguf.WriteFake(p, f.kv, 0))
		must(os.Truncate(p, sizes[f.path]))
	}
	part2 := filepath.Join(root, "qwen3-moe/Qwen3-30B-A3B-Q8_0-00002-of-00002.gguf")
	must(os.WriteFile(part2, nil, 0o644))
	must(os.Truncate(part2, 16_400_000_000))

	// a stand-in for Argos's /v1/models
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(err)
	go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":[{"id":"llamacpp-rocm/qwen3/fast","owned_by":"argos"},{"id":"llamacpp-rocm/gemma3/vision","owned_by":"argos"},{"id":"whisper-large-v3","owned_by":"argos"}]}`))
	}))

	store, err := profile.Open(filepath.Join(dir, "data"))
	must(err)
	set := store.Settings()
	if set.ServerModelsDir == "" {
		set.ServerModelsDir = "/app/models" // as Argos's container sees the folder
		must(store.SaveSettings(set))
	}
	sources, _ := models.ParseSources("argos=http://"+ln.Addr().String()+"/v1", func(string) string { return "" })
	s := &web.Server{Store: store, Scanner: &models.Scanner{Root: root}, Sources: sources, Version: "demo", Client: http.DefaultClient}
	addr := os.Getenv("AB_ADDR")
	if addr == "" {
		addr = ":8082"
	}
	log.Printf("demo models in %s; open http://localhost%s", root, addr)
	log.Fatal(http.ListenAndServe(addr, s.Handler()))
}
