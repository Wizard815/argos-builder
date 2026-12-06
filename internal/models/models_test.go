package models

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Wizard815/argos-builder/internal/gguf"
)

func TestModels_ScanGroupsSplitsAndProjectors(t *testing.T) {
	root := t.TempDir()
	q := filepath.Join(root, "qwen")
	os.MkdirAll(q, 0o755)
	os.MkdirAll(filepath.Join(root, ".cache"), 0o755)
	gguf.WriteFake(filepath.Join(q, "Qwen3-8B-Q4_K_M.gguf"), gguf.FakeModel("qwen3", "Qwen3", 36, 32, 8, 4096, 40960, 15), 100)
	gguf.WriteFake(filepath.Join(q, "mmproj-F16.gguf"), []gguf.KV{{Key: "general.architecture", Value: "clip"}}, 0)
	gguf.WriteFake(filepath.Join(root, "Big-00001-of-00002.gguf"), gguf.FakeModel("llama", "Big", 80, 64, 8, 8192, 131072, 7), 100)
	os.WriteFile(filepath.Join(root, "Big-00002-of-00002.gguf"), make([]byte, 500), 0o644)
	os.WriteFile(filepath.Join(root, ".cache", "hidden.gguf"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(root, "readme.txt"), []byte("x"), 0o644)

	s := &Scanner{Root: root}
	files, projectors, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || len(projectors) != 1 {
		t.Fatalf("files %+v projectors %+v", files, projectors)
	}
	big := files[0]
	if big.Name != "big" || big.Parts != 2 || big.Bytes < 600 || big.Info.Layers != 80 {
		t.Fatalf("split: %+v", big)
	}
	qw := files[1]
	if qw.Rel != "qwen/Qwen3-8B-Q4_K_M.gguf" || qw.Name != "qwen3-8b-q4_k_m" || len(qw.Projectors) != 1 || qw.Info.Quant != "Q4_K_M" {
		t.Fatalf("qwen: %+v", qw)
	}
	if _, ok := s.Describe(filepath.Join(root, "..", "etc", "passwd")); ok {
		t.Fatal("Describe must not read outside the folder")
	}
	if f, ok := s.Describe(qw.Path); !ok || f.Info.Arch != "qwen3" {
		t.Fatal("Describe inside the folder")
	}
}

func TestModels_SourcesAndFetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k" {
			w.WriteHeader(401)
			return
		}
		w.Write([]byte(`{"data":[{"id":"b","owned_by":"argos"},{"id":"a"}]}`))
	}))
	defer srv.Close()
	src, err := ParseSources("argos="+srv.URL+"/,down=http://127.0.0.1:1", func(n string) string {
		if n == "argos" {
			return "k"
		}
		return ""
	})
	if err != nil || len(src) != 2 {
		t.Fatal(err)
	}
	res := Fetch(context.Background(), srv.Client(), src)
	if res[0].Error != "" || len(res[0].Models) != 2 || res[0].Models[0].ID != "a" {
		t.Fatalf("argos: %+v", res[0])
	}
	if res[1].Error == "" {
		t.Fatal("an unreachable source should say so")
	}
	if _, err := ParseSources("nourl", nil); err == nil {
		t.Fatal("a bad source must be refused")
	}
}
