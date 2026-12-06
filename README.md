# Argos Builder

[![License: PolyForm Shield 1.0.0](https://img.shields.io/badge/license-PolyForm%20Shield%201.0.0-blue)](LICENSE)

Argos Builder is the profile builder from [Argos](https://github.com/Wizard815/argos), on its own. It looks at your models, lets you build a launch profile for each one flag by flag, and writes the result in the format the next program wants. You copy it and paste it into the file. No more editing YAML in nano or vim.

![Builder](docs/shots/builder.png)

## What it does

- **Sees your models.** It scans a models folder for GGUF files and reads their headers: architecture, size, quant, trained context, layers, experts. Split models show once. Vision projectors (`mmproj`) are found next to their model. It can also list the models of any OpenAI-compatible server (Argos, llama-swap, Ollama, LiteLLM).
- **Builds profiles.** Every common `llama-server` flag, grouped and explained, plus any flag it doesn't know. Environment variables, aliases, ttl, groups, a system prompt and sampling. As many profiles per model as you like.
- **Checks them.** A rough VRAM and RAM estimate (weights plus KV cache for your context and cache type), and warnings: a quantized V cache without flash attention, a context longer than the model was trained for, a projector you didn't set, a MoE model you might offload.
- **Exports them.** One profile, the ones you tick, or all of them:

| Format | Where it goes |
|---|---|
| llama-swap / Argos | `models:` entries for `config.yaml`, with `--port ${PORT}`, `env:`, `aliases:`, `ttl:` and `groups:` |
| llama-server presets | `models.ini` for llama-server's router mode (`--models-preset`) |
| LiteLLM | `model_list:` entries pointing at llama-swap or Argos |
| Open WebUI | a JSON file for Workspace > Models > Import: system prompt, sampling, vision and tools |
| Ollama Modelfile | `FROM`, `PARAMETER` and `SYSTEM` lines |
| Docker compose | one llama.cpp server container per profile (CUDA, ROCm, Vulkan or CPU image) |
| llama-server command | the command to type, or to paste into Argos's or Odysseus's builder |
| Argos Builder backup | every setting, to import into another Argos Builder |

- **Imports what you have.** Paste a `llama-server` command, a llama-swap or Argos `config.yaml`, a `models.ini` or a backup, and it becomes profiles.

![Open WebUI export](docs/shots/export-openwebui.png)

## Run it

```sh
git clone https://github.com/Wizard815/argos-builder
cd argos-builder
MODELS_DIR=/mnt/user/models docker compose up -d --build
```

Open **http://localhost:8082**. The compose file joins the `ai_net` network the other homelab apps use; remove that block if you don't have it. The `data` folder must be writable by the container's user (`PUID`/`PGID`, 1000 by default; 99:100 on Unraid).

Without Docker: `go run ./cmd/argos-builder` with `AB_MODELS_DIR` and `AB_DATA` set. To try it with made-up models: `go run ./demo`.

### Settings from the environment

| Variable | What | Default |
|---|---|---|
| `AB_ADDR` | listen address | `:8082` |
| `AB_MODELS_DIR` | models folder to scan (mount it read-only) | `/models` |
| `AB_DATA` | where profiles and settings are kept | `/data` |
| `AB_SOURCES` | servers to list, `name=url,…`, e.g. `argos=http://argos:8080/v1` | none |
| `AB_SOURCE_<NAME>_KEY` | API key for one source | none |
| `AB_TOKEN` | a token the page asks for | none (open) |

### Settings in the page

The **Settings** button holds what the exports need to know about the world outside this container:

- **Models folder on the server.** The builder sees your models at `/models`; llama-swap or Argos may see them at `/app/models`. Set this and every path in the exports is rewritten. Imports map them back.
- **Program**: `llama-server`, or its full path on the server.
- **API base** for LiteLLM and Open WebUI, e.g. `http://llama-swap:8080/v1` or `http://argos:8080/v1`.
- **LiteLLM api_key**: use `os.environ/NAME` so the real key never lands in the file.
- **Docker image** and **first port** for compose.

## What goes wrong

- **Empty model list.** The models folder isn't mounted at `AB_MODELS_DIR`, or the files aren't `.gguf`. The list says which folder it looked in.
- **A source shows an error.** The URL must end in `/v1` and be reachable from the container. A 401 means it needs `AB_SOURCE_<NAME>_KEY`.
- **"Save" refuses a name.** Model ids can't have spaces, and two profiles can't share a name or alias.
- **llama-swap won't start the model.** Check the path: the exports write the server's path from Settings. Run the llama-server command by hand to see llama.cpp's own error.
- **Presets ignore a flag.** llama-server presets only take options that build knows. Environment variables can't go in a preset; the export lists what it left out.
- **Open WebUI import says the id is taken.** A model with that id already exists and you can't edit it. Delete it or rename the profile.
- **The estimate is off.** It is weights plus KV cache only. Compute buffers, the projector and a draft model add more. Argos's Schedule measures the real number.
- Flags change between llama.cpp builds. The list here is a guide; `llama-server --help` is the truth for your build.

## Development

Go 1.24, one module, one dependency (`gopkg.in/yaml.v3`). The page is one embedded file (`internal/web/page.html`), no build step. See [AGENTS.md](AGENTS.md).

```sh
go test ./...
go run ./demo
```

## License

Argos Builder is source-available under the
[PolyForm Shield License 1.0.0](LICENSE). You can read, run, change and share
it for free, including at work. You can't sell it or offer it as a competing
product or hosted service without permission: open an issue titled
"License request" to ask. [docs/LICENSING.md](docs/LICENSING.md) explains it
in plain English.
