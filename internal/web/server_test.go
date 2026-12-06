package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Wizard815/argos-builder/internal/gguf"
	"github.com/Wizard815/argos-builder/internal/models"
	"github.com/Wizard815/argos-builder/internal/profile"
)

func newServer(t *testing.T, token string) (*Server, string) {
	t.Helper()
	root := t.TempDir()
	gguf.WriteFake(filepath.Join(root, "Qwen3-8B-Q4_K_M.gguf"), gguf.FakeModel("qwen3", "Qwen3", 36, 32, 8, 4096, 40960, 15), 4096)
	gguf.WriteFake(filepath.Join(root, "mmproj.gguf"), []gguf.KV{{Key: "general.architecture", Value: "clip"}}, 0)
	store, err := profile.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &Server{Store: store, Scanner: &models.Scanner{Root: root}, Token: token, Client: http.DefaultClient}, root
}

func do(t *testing.T, h http.Handler, method, path, token string, body any) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w, out
}

func TestServer_BuildSaveAndExport(t *testing.T) {
	s, root := newServer(t, "")
	h := s.Handler()
	w, _ := do(t, h, "GET", "/", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Argos Builder") {
		t.Fatal("page")
	}
	w, m := do(t, h, "GET", "/api/models", "", nil)
	if w.Code != 200 || len(m["files"].([]any)) != 1 {
		t.Fatalf("models: %s", w.Body)
	}
	p := map[string]any{"name": "qwen", "model": filepath.Join(root, "Qwen3-8B-Q4_K_M.gguf"),
		"args": []map[string]any{{"name": "ctx-size", "value": "65536", "has_value": true}, {"name": "cache-type-v", "value": "q8_0", "has_value": true}}}
	w, pv := do(t, h, "POST", "/api/preview", "", p)
	if w.Code != 200 {
		t.Fatal(w.Body)
	}
	warn := strings.Join(toStrings(pv["warnings"]), "\n")
	for _, want := range []string{"flash attention", "longer than the model was trained", "vision projector"} {
		if !strings.Contains(warn, want) {
			t.Errorf("warnings lack %q: %s", want, warn)
		}
	}
	if est := pv["estimate"].(map[string]any); est["kv"].(float64) <= 0 {
		t.Errorf("estimate: %+v", est)
	}
	w, saved := do(t, h, "POST", "/api/profiles", "", p)
	if w.Code != 200 {
		t.Fatal(w.Body)
	}
	w, _ = do(t, h, "POST", "/api/profiles", "", map[string]any{"name": "qwen"})
	if w.Code != 409 {
		t.Fatalf("duplicate name: %d", w.Code)
	}
	w, ex := do(t, h, "POST", "/api/export", "", map[string]any{"format": "llama-swap", "ids": []string{saved["id"].(string)}})
	if w.Code != 200 || !strings.Contains(ex["text"].(string), "qwen:") {
		t.Fatalf("export: %s", w.Body)
	}
	w, _ = do(t, h, "POST", "/api/export", "", map[string]any{"format": "nope"})
	if w.Code != 400 {
		t.Fatal("unknown format")
	}
	w, im := do(t, h, "POST", "/api/import", "", map[string]any{"text": "llama-server -m /x/y.gguf -c 2048", "save": true})
	if w.Code != 200 || len(im["profiles"].([]any)) != 1 {
		t.Fatalf("import: %s", w.Body)
	}
	w, _ = do(t, h, "DELETE", "/api/profiles/"+saved["id"].(string), "", nil)
	if w.Code != 200 {
		t.Fatal("delete")
	}
}

func TestServer_TokenAndJSONOnly(t *testing.T) {
	s, _ := newServer(t, "secret")
	h := s.Handler()
	if w, _ := do(t, h, "GET", "/api/profiles", "", nil); w.Code != 401 {
		t.Fatalf("no token: %d", w.Code)
	}
	if w, _ := do(t, h, "GET", "/api/profiles", "wrong", nil); w.Code != 401 {
		t.Fatalf("wrong token: %d", w.Code)
	}
	if w, info := do(t, h, "GET", "/api/info", "", nil); w.Code != 200 || info["login"] != true {
		t.Fatal("info is open so the page knows to ask")
	}
	if w, _ := do(t, h, "GET", "/api/profiles", "secret", nil); w.Code != 200 {
		t.Fatal("right token")
	}
	req := httptest.NewRequest("POST", "/api/profiles", strings.NewReader("name=x"))
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("form posts must be refused: %d", w.Code)
	}
}

func toStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}
