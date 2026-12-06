package command

import (
	"reflect"
	"strings"
	"testing"
)

func TestCommand_ParseKeepsFlagsAndEnv(t *testing.T) {
	raw := `# a comment
export HIP_VISIBLE_DEVICES=0
llama-server -m "/models/My Model.gguf" \
  -c 16384 -ngl 99 -fa on --jinja --temp=0.6 --some-new-flag 3 --no-mmap -s -1`
	c, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if c.Program != "llama-server" || len(c.Env) != 1 || c.Env[0] != (Env{"HIP_VISIBLE_DEVICES", "0"}) {
		t.Fatalf("head: %+v", c)
	}
	want := []Arg{
		{Name: "model", Value: "/models/My Model.gguf", HasValue: true},
		{Name: "ctx-size", Value: "16384", HasValue: true},
		{Name: "n-gpu-layers", Value: "99", HasValue: true},
		{Name: "flash-attn", Value: "on", HasValue: true},
		{Name: "jinja"},
		{Name: "temp", Value: "0.6", HasValue: true},
		{Name: "some-new-flag", Value: "3", HasValue: true},
		{Name: "no-mmap"},
		{Name: "seed", Value: "-1", HasValue: true},
	}
	if !reflect.DeepEqual(c.Args, want) {
		t.Fatalf("args:\n got %+v\nwant %+v", c.Args, want)
	}
}

func TestCommand_OptionalFlagWithoutValue(t *testing.T) {
	c, err := Parse("llama-server -fa --jinja")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Args) != 2 || c.Args[0].HasValue {
		t.Fatalf("-fa should take no value here: %+v", c.Args)
	}
}

func TestCommand_RejectsShellOperators(t *testing.T) {
	if _, err := Parse("llama-server -m x.gguf && rm -rf /"); err == nil {
		t.Fatal("&& should be refused")
	}
	if _, err := Parse(`llama-server -m "x.gguf`); err == nil {
		t.Fatal("an open quote should be refused")
	}
}

func TestCommand_RoundTrip(t *testing.T) {
	c, _ := Parse(`CUDA_VISIBLE_DEVICES=1 llama-server -m '/m/a b.gguf' --port ${PORT} --chat-template-kwargs '{"enable_thinking": false}'`)
	out := c.String(true, "  ")
	if !strings.Contains(out, "--port ${PORT}") || !strings.Contains(out, " \\\n  ") {
		t.Fatalf("render: %s", out)
	}
	back, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, c) {
		t.Fatalf("round trip:\n%+v\n%+v", back, c)
	}
}

func TestCommand_SpellingAndCanonical(t *testing.T) {
	if Canonical("-ngl") != "n-gpu-layers" || Canonical("--gpu-layers") != "n-gpu-layers" || Canonical("--made-up") != "made-up" {
		t.Fatal("canonical")
	}
	if Spelling("n-gpu-layers") != "-ngl" || Spelling("cache-type-k") != "--cache-type-k" || Spelling("made-up") != "--made-up" {
		t.Fatal("spelling")
	}
}
