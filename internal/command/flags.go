// Package command parses and writes llama-server launch commands, and holds
// the reference list of llama-server flags the builder shows. Ported from
// Argos's builder (command.py and flaglib.py).
package command

// Kind says whether a flag takes a value.
type Kind string

const (
	Value    Kind = "value"    // takes one argument
	Bool     Kind = "bool"     // takes none
	Optional Kind = "optional" // takes one only when it is on/off/auto/…
	Unknown  Kind = "unknown"  // not in the list: takes the next token unless it is a flag
)

// Flag is one llama-server flag the builder knows.
type Flag struct {
	Name        string   `json:"name"`      // canonical name, the long form without dashes
	Spellings   []string `json:"spellings"` // every way it can be written
	Kind        Kind     `json:"kind"`
	Category    string   `json:"category"`
	Description string   `json:"description"`
	Note        string   `json:"note,omitempty"`
	Options     []string `json:"options,omitempty"` // known values, for a picker
	Placeholder string   `json:"placeholder,omitempty"`
}

// Flags is the reference list, in the order the builder shows them. Flags
// change between llama.cpp builds: this is a guide, `llama-server --help` is
// the truth for your build. Anything not here can still go in "Other flags".
var Flags = []Flag{
	// model
	{Name: "model", Spellings: []string{"-m", "--model"}, Kind: Value, Category: "Model", Description: "Path of the GGUF file to load.", Note: "A split model is loaded from its first part (…-00001-of-0000N.gguf)."},
	{Name: "hf-repo", Spellings: []string{"-hf", "-hfr", "--hf-repo"}, Kind: Value, Category: "Model", Description: "Download and load a model from Hugging Face (user/model[:quant]).", Placeholder: "user/model-GGUF:Q4_K_M"},
	{Name: "alias", Spellings: []string{"-a", "--alias"}, Kind: Value, Category: "Model", Description: "Name the server reports for the model in its API."},
	{Name: "mmproj", Spellings: []string{"-mm", "--mmproj"}, Kind: Value, Category: "Multimodal", Description: "Vision/audio projector file that goes with the model.", Note: "Without it a multimodal model starts as text-only."},
	{Name: "image-max-tokens", Spellings: []string{"--image-max-tokens"}, Kind: Value, Category: "Multimodal", Description: "Upper limit on tokens used per image.", Note: "Raise for fine detail, lower to save context."},
	// context and memory
	{Name: "ctx-size", Spellings: []string{"-c", "--ctx-size"}, Kind: Value, Category: "Context & memory", Description: "Context window in tokens. The KV cache for all of it is allocated at load.", Note: "With --parallel N each slot gets about ctx/N.", Placeholder: "8192"},
	{Name: "parallel", Spellings: []string{"-np", "--parallel"}, Kind: Value, Category: "Context & memory", Description: "Number of server slots: how many requests are decoded at once.", Note: "Set it to the chats you really run at once."},
	{Name: "cache-type-k", Spellings: []string{"-ctk", "--cache-type-k"}, Kind: Value, Category: "Context & memory", Description: "Data type of the K half of the KV cache.", Options: []string{"f16", "bf16", "q8_0", "q5_1", "q5_0", "q4_1", "q4_0", "iq4_nl", "f32"}},
	{Name: "cache-type-v", Spellings: []string{"-ctv", "--cache-type-v"}, Kind: Value, Category: "Context & memory", Description: "Data type of the V half of the KV cache.", Note: "A quantized V cache needs flash attention.", Options: []string{"f16", "bf16", "q8_0", "q5_1", "q5_0", "q4_1", "q4_0", "iq4_nl", "f32"}},
	{Name: "kv-unified", Spellings: []string{"-kvu", "--kv-unified"}, Kind: Bool, Category: "Context & memory", Description: "Use one shared KV buffer for all slots instead of one per slot."},
	{Name: "no-kv-offload", Spellings: []string{"-nkvo", "--no-kv-offload"}, Kind: Bool, Category: "Context & memory", Description: "Keep the KV cache in system RAM instead of VRAM.", Note: "Saves VRAM at a speed cost."},
	{Name: "swa-full", Spellings: []string{"--swa-full"}, Kind: Bool, Category: "Context & memory", Description: "Keep the full-size cache for sliding-window-attention models.", Note: "Uses more memory; avoids re-processing the prompt."},
	{Name: "no-mmap", Spellings: []string{"--no-mmap"}, Kind: Bool, Category: "Context & memory", Description: "Read the whole model into memory instead of memory-mapping it."},
	{Name: "mlock", Spellings: []string{"--mlock"}, Kind: Bool, Category: "Context & memory", Description: "Lock the model in RAM so the OS cannot swap it out."},
	{Name: "cache-ram", Spellings: []string{"-cram", "--cache-ram"}, Kind: Value, Category: "Context & memory", Description: "Most system RAM, in MiB, kept for processed prompts (-1 no limit, 0 off).", Note: "llama.cpp's default is 8192."},
	{Name: "fit", Spellings: []string{"-fit", "--fit"}, Kind: Optional, Category: "Context & memory", Description: "Shrink unset settings so the model fits in free device memory.", Options: []string{"on", "off"}},
	{Name: "rope-scaling", Spellings: []string{"--rope-scaling"}, Kind: Value, Category: "Context & memory", Description: "RoPE scaling method for longer contexts.", Options: []string{"none", "linear", "yarn"}},
	{Name: "rope-freq-scale", Spellings: []string{"--rope-freq-scale"}, Kind: Value, Category: "Context & memory", Description: "RoPE frequency scaling factor."},
	{Name: "rope-freq-base", Spellings: []string{"--rope-freq-base"}, Kind: Value, Category: "Context & memory", Description: "RoPE base frequency."},
	// GPU and offload
	{Name: "n-gpu-layers", Spellings: []string{"-ngl", "--gpu-layers", "--n-gpu-layers"}, Kind: Value, Category: "GPU & offload", Description: "How many layers go to the GPU. 99 (or all) offloads everything.", Placeholder: "99"},
	{Name: "split-mode", Spellings: []string{"-sm", "--split-mode"}, Kind: Value, Category: "GPU & offload", Description: "How a model is split over several GPUs.", Note: "none keeps it on one card; layer spreads whole layers.", Options: []string{"none", "layer", "row"}},
	{Name: "tensor-split", Spellings: []string{"-ts", "--tensor-split"}, Kind: Value, Category: "GPU & offload", Description: "Share of the model per GPU, e.g. 3,1."},
	{Name: "main-gpu", Spellings: []string{"-mg", "--main-gpu"}, Kind: Value, Category: "GPU & offload", Description: "The GPU used when the model is not split.", Note: "Pinning with HIP_VISIBLE_DEVICES / CUDA_VISIBLE_DEVICES is more airtight."},
	{Name: "device", Spellings: []string{"-dev", "--device"}, Kind: Value, Category: "GPU & offload", Description: "Which devices to use, by name (see llama-server --list-devices)."},
	{Name: "n-cpu-moe", Spellings: []string{"-ncmoe", "--n-cpu-moe"}, Kind: Value, Category: "GPU & offload", Description: "Keep the expert weights of the first N mixture-of-experts layers on the CPU.", Note: "Lets a big MoE model fit with less VRAM."},
	{Name: "cpu-moe", Spellings: []string{"-cmoe", "--cpu-moe"}, Kind: Bool, Category: "GPU & offload", Description: "Keep all mixture-of-experts weights on the CPU."},
	{Name: "override-tensor", Spellings: []string{"-ot", "--override-tensor"}, Kind: Value, Category: "GPU & offload", Description: "Place tensors matching a pattern on a chosen device (pattern=device)."},
	// speed
	{Name: "flash-attn", Spellings: []string{"-fa", "--flash-attn"}, Kind: Optional, Category: "Speed", Description: "Flash attention.", Note: "Needed to quantize the V cache.", Options: []string{"on", "off", "auto"}},
	{Name: "batch-size", Spellings: []string{"-b", "--batch-size"}, Kind: Value, Category: "Speed", Description: "Logical batch size for prompt processing.", Placeholder: "2048"},
	{Name: "ubatch-size", Spellings: []string{"-ub", "--ubatch-size"}, Kind: Value, Category: "Speed", Description: "Physical batch size: tokens through the GPU at a time.", Note: "Bigger can speed up prompt processing and uses more memory.", Placeholder: "512"},
	{Name: "threads", Spellings: []string{"-t", "--threads"}, Kind: Value, Category: "Speed", Description: "CPU threads used for generation."},
	{Name: "threads-batch", Spellings: []string{"-tb", "--threads-batch"}, Kind: Value, Category: "Speed", Description: "CPU threads used for prompt processing."},
	{Name: "cont-batching", Spellings: []string{"-cb", "--cont-batching"}, Kind: Bool, Category: "Speed", Description: "Continuous batching: new requests join batches already running.", Note: "On by default in recent builds."},
	{Name: "no-warmup", Spellings: []string{"--no-warmup"}, Kind: Bool, Category: "Speed", Description: "Skip the warm-up run after loading."},
	// speculative decoding
	{Name: "model-draft", Spellings: []string{"-md", "--model-draft", "--spec-draft-model"}, Kind: Value, Category: "Speculative decoding", Description: "A small draft model that proposes tokens for the main model to check."},
	{Name: "spec-type", Spellings: []string{"--spec-type"}, Kind: Value, Category: "Speculative decoding", Description: "Kind of speculative decoding.", Note: "draft-mtp is for models with an MTP head, in builds that have it."},
	{Name: "draft-max", Spellings: []string{"--draft-max", "--draft", "--draft-n"}, Kind: Value, Category: "Speculative decoding", Description: "Most tokens drafted per step."},
	{Name: "draft-min", Spellings: []string{"--draft-min", "--draft-n-min"}, Kind: Value, Category: "Speculative decoding", Description: "Fewest tokens drafted per step."},
	{Name: "gpu-layers-draft", Spellings: []string{"-ngld", "--gpu-layers-draft", "--n-gpu-layers-draft"}, Kind: Value, Category: "Speculative decoding", Description: "GPU layers for the draft model."},
	// chat and tools
	{Name: "jinja", Spellings: []string{"--jinja"}, Kind: Bool, Category: "Chat & tools", Description: "Use the model's Jinja chat template. Needed for tool calling.", Note: "Recent builds have it on by default; add it if tools are ignored."},
	{Name: "chat-template", Spellings: []string{"--chat-template"}, Kind: Value, Category: "Chat & tools", Description: "Override the chat template (name or text)."},
	{Name: "chat-template-kwargs", Spellings: []string{"--chat-template-kwargs"}, Kind: Value, Category: "Chat & tools", Description: "Extra variables for the template, as JSON.", Placeholder: `{"enable_thinking": false}`},
	{Name: "reasoning-budget", Spellings: []string{"--reasoning-budget"}, Kind: Value, Category: "Chat & tools", Description: "Cap on thinking tokens (0 turns thinking off, -1 unlimited)."},
	// embeddings
	{Name: "embedding", Spellings: []string{"--embedding", "--embeddings"}, Kind: Bool, Category: "Embeddings", Description: "Run as an embeddings server."},
	{Name: "pooling", Spellings: []string{"--pooling"}, Kind: Value, Category: "Embeddings", Description: "How token vectors become one embedding.", Options: []string{"none", "mean", "cls", "last", "rank"}},
	{Name: "reranking", Spellings: []string{"--reranking", "--rerank"}, Kind: Bool, Category: "Embeddings", Description: "Run as a reranker."},
	// server
	{Name: "host", Spellings: []string{"--host"}, Kind: Value, Category: "Server", Description: "Address to listen on. 0.0.0.0 is every interface."},
	{Name: "port", Spellings: []string{"--port"}, Kind: Value, Category: "Server", Description: "Port to listen on.", Note: "llama-swap and Argos fill in ${PORT}; the exports write it for you."},
	{Name: "no-webui", Spellings: []string{"--no-webui"}, Kind: Bool, Category: "Server", Description: "Turn off the built-in web page."},
	{Name: "metrics", Spellings: []string{"--metrics"}, Kind: Bool, Category: "Server", Description: "Expose Prometheus metrics at /metrics."},
	{Name: "verbose", Spellings: []string{"-v", "--verbose", "--log-verbose"}, Kind: Bool, Category: "Server", Description: "More logging."},
	// flags the parser should know but the form keeps elsewhere
	{Name: "mmap", Spellings: []string{"--mmap"}, Kind: Bool, Category: "Context & memory", Description: "Memory-map the model file (the default)."},
	{Name: "no-cont-batching", Spellings: []string{"-nocb", "--no-cont-batching"}, Kind: Bool, Category: "Speed", Description: "Turn continuous batching off."},
	{Name: "load-mode", Spellings: []string{"-lm", "--load-mode"}, Kind: Value, Category: "Context & memory", Description: "How weights are read from disk (custom builds; dio = direct I/O)."},
	{Name: "spec-draft-device", Spellings: []string{"-devd", "--device-draft", "--spec-draft-device"}, Kind: Value, Category: "Speculative decoding", Description: "Devices for the draft model; none keeps it on the CPU."},
	{Name: "moe-cache-mib", Spellings: []string{"--moe-cache-mib"}, Kind: Value, Category: "GPU & offload", Description: "VRAM in MiB that caches CPU-side experts (custom builds)."},
	// sampling: server defaults, also used as client settings by the exports
	{Name: "temp", Spellings: []string{"--temp", "--temperature"}, Kind: Value, Category: "Sampling", Description: "Temperature: higher is more random."},
	{Name: "top-k", Spellings: []string{"--top-k"}, Kind: Value, Category: "Sampling", Description: "Only the K most likely tokens are considered."},
	{Name: "top-p", Spellings: []string{"--top-p"}, Kind: Value, Category: "Sampling", Description: "Smallest set of tokens whose probability adds to P."},
	{Name: "min-p", Spellings: []string{"--min-p"}, Kind: Value, Category: "Sampling", Description: "Drop tokens less likely than P times the best one."},
	{Name: "repeat-penalty", Spellings: []string{"--repeat-penalty"}, Kind: Value, Category: "Sampling", Description: "Penalty on repeating recent tokens (1.0 is off)."},
	{Name: "presence-penalty", Spellings: []string{"--presence-penalty"}, Kind: Value, Category: "Sampling", Description: "Penalty on tokens already present (0 is off)."},
	{Name: "seed", Spellings: []string{"-s", "--seed"}, Kind: Value, Category: "Sampling", Description: "Random seed (-1 picks one)."},
	{Name: "n-predict", Spellings: []string{"-n", "--n-predict"}, Kind: Value, Category: "Sampling", Description: "Most tokens to generate per request (-1 is no limit)."},
}

// preferred is how a newly added flag is written: the short forms Argos and
// Odysseus configs use for these, the first long form for everything else.
var preferred = map[string]string{"n-gpu-layers": "-ngl", "ctx-size": "-c", "flash-attn": "-fa", "load-mode": "-lm"}

var byName = map[string]*Flag{}
var bySpelling = map[string]string{}

func init() {
	for i := range Flags {
		f := &Flags[i]
		byName[f.Name] = f
		for _, s := range f.Spellings {
			bySpelling[s] = f.Name
		}
	}
}

// Lookup returns the flag with this canonical name.
func Lookup(name string) (*Flag, bool) {
	f, ok := byName[name]
	return f, ok
}

// Canonical turns any spelling into the flag's name: "-ngl" -> "n-gpu-layers".
// Unknown flags lose their dashes.
func Canonical(flag string) string {
	if n, ok := bySpelling[flag]; ok {
		return n
	}
	for len(flag) > 0 && flag[0] == '-' {
		flag = flag[1:]
	}
	return flag
}

// Spelling is how a flag with this canonical name is written.
func Spelling(name string) string {
	if s, ok := preferred[name]; ok {
		return s
	}
	if f, ok := byName[name]; ok {
		for _, s := range f.Spellings {
			if len(s) > 2 && s[:2] == "--" {
				return s
			}
		}
		return f.Spellings[0]
	}
	if len(name) > 0 && name[0] == '-' {
		return name
	}
	return "--" + name
}

// KindOf is the kind of a written flag, Unknown when it is not in the list.
func KindOf(flag string) Kind {
	if n, ok := bySpelling[flag]; ok {
		return byName[n].Kind
	}
	return Unknown
}
