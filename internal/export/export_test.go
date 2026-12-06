package export

import (
	"encoding/json"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Wizard815/argos-builder/internal/command"
	"github.com/Wizard815/argos-builder/internal/profile"
)

func testEnv() Env {
	s := profile.DefaultSettings()
	s.ServerModelsDir = "/app/models"
	s.APIKey = "os.environ/SWAP_KEY"
	return Env{Settings: s, ModelsDir: "/models", Sources: map[string]string{"argos": "http://argos:8080/v1"}}
}

func arg(n, v string) command.Arg { return command.Arg{Name: n, Value: v, HasValue: true} }

func sample() []profile.Profile {
	return []profile.Profile{
		{
			Name: "qwen3-8b-fast", Model: "/models/qwen/Qwen3-8B-Q4_K_M.gguf", Aliases: []string{"qwen"},
			Description: "fast chat", TTL: 300, Group: "chat",
			Env:    []command.Env{{Key: "HIP_VISIBLE_DEVICES", Value: "0"}},
			Args:   []command.Arg{arg("ctx-size", "16384"), arg("n-gpu-layers", "99"), {Name: "jinja"}, arg("temp", "0.6"), arg("top-k", "20"), arg("port", "9000"), arg("mmproj", "/models/qwen/mmproj.gguf")},
			System: "Be brief.", Vision: true, Tools: true,
		},
		{Name: "remote-big", Source: "argos", Upstream: "big/model", Args: []command.Arg{arg("temp", "0.2")}},
	}
}

func TestExport_LlamaSwap(t *testing.T) {
	r, err := Render("llama-swap", sample(), testEnv())
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Models map[string]struct {
			Cmd     string   `yaml:"cmd"`
			Env     []string `yaml:"env"`
			Aliases []string `yaml:"aliases"`
			TTL     int      `yaml:"ttl"`
		} `yaml:"models"`
		Groups map[string]struct {
			Members []string `yaml:"members"`
		} `yaml:"groups"`
	}
	if err := yaml.Unmarshal([]byte(r.Text), &cfg); err != nil {
		t.Fatalf("not YAML: %v\n%s", err, r.Text)
	}
	m, ok := cfg.Models["qwen3-8b-fast"]
	if !ok || len(cfg.Models) != 1 {
		t.Fatalf("models: %+v", cfg.Models)
	}
	for _, want := range []string{"--model /app/models/qwen/Qwen3-8B-Q4_K_M.gguf", "--port ${PORT}", "--mmproj /app/models/qwen/mmproj.gguf", "-c 16384"} {
		if !strings.Contains(m.Cmd, want) {
			t.Errorf("cmd lacks %q:\n%s", want, m.Cmd)
		}
	}
	if strings.Contains(m.Cmd, "9000") || strings.Contains(m.Cmd, "HIP_VISIBLE_DEVICES") {
		t.Errorf("port 9000 and env must not be in cmd:\n%s", m.Cmd)
	}
	if len(m.Env) != 1 || m.Env[0] != "HIP_VISIBLE_DEVICES=0" || m.TTL != 300 || m.Aliases[0] != "qwen" {
		t.Errorf("entry: %+v", m)
	}
	if cfg.Groups["chat"].Members[0] != "qwen3-8b-fast" {
		t.Errorf("groups: %+v", cfg.Groups)
	}
	if len(r.Notes) != 1 || !strings.Contains(r.Notes[0], "remote-big") {
		t.Errorf("notes: %v", r.Notes)
	}
	// the command llama-swap gets must parse back to the same flags
	c, err := command.Parse(m.Cmd)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := c.Get("temp"); v != "0.6" {
		t.Errorf("temp lost: %+v", c.Args)
	}
}

func TestExport_Presets(t *testing.T) {
	r, _ := Render("presets", sample(), testEnv())
	for _, want := range []string{"[qwen3-8b-fast]", "model = /app/models/qwen/Qwen3-8B-Q4_K_M.gguf", "ctx-size = 16384", "gpu-layers = 99", "jinja = true", "temp = 0.6"} {
		if !strings.Contains(r.Text, want) {
			t.Errorf("presets lack %q:\n%s", want, r.Text)
		}
	}
	if strings.Contains(r.Text, "port") {
		t.Errorf("the router assigns ports:\n%s", r.Text)
	}
}

func TestExport_LiteLLM(t *testing.T) {
	r, err := Render("litellm", sample(), testEnv())
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		ModelList []struct {
			ModelName string         `yaml:"model_name"`
			Params    map[string]any `yaml:"litellm_params"`
			Info      map[string]any `yaml:"model_info"`
		} `yaml:"model_list"`
	}
	if err := yaml.Unmarshal([]byte(r.Text), &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.ModelList) != 3 { // name, alias, remote
		t.Fatalf("entries: %+v", cfg.ModelList)
	}
	first := cfg.ModelList[0]
	if first.ModelName != "qwen3-8b-fast" || first.Params["model"] != "openai/qwen3-8b-fast" || first.Params["api_base"] != "http://llama-swap:8080/v1" ||
		first.Params["api_key"] != "os.environ/SWAP_KEY" || first.Params["temperature"] != 0.6 || first.Info["max_input_tokens"] != 16384 {
		t.Fatalf("first: %+v", first)
	}
	if _, ok := first.Params["top_k"]; ok {
		t.Error("top_k isn't an OpenAI field LiteLLM forwards")
	}
	remote := cfg.ModelList[2]
	if remote.Params["model"] != "openai/big/model" || remote.Params["api_base"] != "http://argos:8080/v1" {
		t.Fatalf("remote: %+v", remote)
	}
}

func TestExport_OpenWebUI(t *testing.T) {
	r, err := Render("openwebui", sample(), testEnv())
	if err != nil {
		t.Fatal(err)
	}
	var list []map[string]any
	if err := json.Unmarshal([]byte(r.Text), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("models: %d", len(list))
	}
	m := list[0]
	params := m["params"].(map[string]any)
	if m["id"] != "qwen3-8b-fast" || m["base_model_id"] != nil || params["system"] != "Be brief." || params["temperature"] != 0.6 || params["top_k"] != 20.0 || params["function_calling"] != "native" {
		t.Fatalf("model: %+v", m)
	}
	if m["meta"].(map[string]any)["capabilities"].(map[string]any)["vision"] != true {
		t.Fatal("vision capability")
	}
	if list[1]["base_model_id"] != "big/model" {
		t.Fatalf("remote base model: %+v", list[1])
	}
}

func TestExport_OllamaComposeShellBackup(t *testing.T) {
	ps := sample()
	r, _ := Render("ollama", ps, testEnv())
	for _, want := range []string{"FROM /app/models/qwen/Qwen3-8B-Q4_K_M.gguf", "PARAMETER num_ctx 16384", "PARAMETER num_gpu 99", "PARAMETER temperature 0.6", `SYSTEM """Be brief."""`} {
		if !strings.Contains(r.Text, want) {
			t.Errorf("Modelfile lacks %q:\n%s", want, r.Text)
		}
	}
	r, err := Render("compose", ps, testEnv())
	if err != nil {
		t.Fatal(err)
	}
	var cf struct {
		Services map[string]struct {
			Command []string          `yaml:"command"`
			Ports   []string          `yaml:"ports"`
			Env     map[string]string `yaml:"environment"`
			Volumes []string          `yaml:"volumes"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(r.Text), &cf); err != nil {
		t.Fatal(err)
	}
	svc := cf.Services["qwen3-8b-fast"]
	if svc.Ports[0] != "8001:8080" || svc.Env["HIP_VISIBLE_DEVICES"] != "0" || svc.Volumes[0] != "${MODELS_DIR:-./models}:/app/models:ro" {
		t.Fatalf("service: %+v", svc)
	}
	joined := strings.Join(svc.Command, " ")
	if !strings.Contains(joined, "--port 8080") || strings.Contains(joined, "9000") {
		t.Fatalf("command: %v", svc.Command)
	}
	r, _ = Render("shell", ps[:1], testEnv())
	if !strings.HasPrefix(r.Text, "HIP_VISIBLE_DEVICES=0 llama-server") || !strings.Contains(r.Text, "--port 9000") {
		t.Fatalf("shell:\n%s", r.Text)
	}
	r, _ = Render("json", ps, testEnv())
	back, notes, err := Import(r.Text, testEnv())
	if err != nil || len(back) != 2 || len(notes) != 0 || back[0].System != "Be brief." {
		t.Fatalf("backup round trip: %v %v %+v", err, notes, back)
	}
}

func TestExport_ImportLlamaSwapConfig(t *testing.T) {
	cfg := `
macros:
  srv: /app/llama-server
models:
  "qwen":
    cmd: |
      ${srv} -m /app/models/q.gguf
      --port ${PORT} -ngl 99 -c 8192
    env: ["CUDA_VISIBLE_DEVICES=1"]
    aliases: [q]
    ttl: 60
  "embed":
    cmd: ${srv} -m /app/models/e.gguf --embedding --port ${PORT}
groups:
  g:
    members: [qwen]
`
	ps, notes, err := Import(cfg, testEnv())
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 2 || len(notes) != 0 {
		t.Fatalf("%d profiles, notes %v", len(ps), notes)
	}
	q := ps[1]
	if q.Name != "qwen" || q.Model != "/models/q.gguf" || q.Program != "/app/llama-server" || q.TTL != 60 || q.Group != "g" ||
		len(q.Env) != 1 || q.Env[0].Value != "1" || q.Aliases[0] != "q" {
		t.Fatalf("qwen: %+v", q)
	}
	if _, ok := q.Arg("port"); ok {
		t.Fatal("port should be dropped")
	}
	// and back out: the same model path the config had
	r, _ := Render("llama-swap", ps, testEnv())
	if !strings.Contains(r.Text, "--model /app/models/q.gguf") {
		t.Fatalf("re-export:\n%s", r.Text)
	}
}

func TestExport_ImportCommandAndPresets(t *testing.T) {
	ps, _, err := Import("llama-server -m /models/Llama-3.2-3B-Instruct-Q8_0.gguf -c 4096 --port 8080", testEnv())
	if err != nil || len(ps) != 1 || ps[0].Name != "llama-3.2-3b-instruct-q8_0" {
		t.Fatalf("%v %+v", err, ps)
	}
	ini := "[*]\nmmap = 1\n\n[a]\nmodel = /app/models/a.gguf\nctx-size = 4096\njinja = true\nno-mmap = false\n"
	ps, _, err = Import(ini, testEnv())
	if err != nil || len(ps) != 1 || ps[0].Model != "/models/a.gguf" {
		t.Fatalf("%v %+v", err, ps)
	}
	if _, ok := ps[0].Arg("no-mmap"); ok {
		t.Fatal("a false bool should be left out")
	}
	if _, ok := ps[0].Arg("mmap"); !ok {
		t.Fatal("the [*] section applies to every preset")
	}
	if _, _, err := Import("model_list:\n  - model_name: x\n", testEnv()); err == nil {
		t.Fatal("a LiteLLM list has no commands to import")
	}
}

func TestExport_ServerPathStaysInside(t *testing.T) {
	e := testEnv()
	if got := e.ServerPath("/models/../etc/x.gguf"); got != "/models/../etc/x.gguf" {
		t.Fatalf("a path outside the folder must not be rewritten: %s", got)
	}
	if got := e.ServerPath("/other/x.gguf"); got != "/other/x.gguf" {
		t.Fatal(got)
	}
}
