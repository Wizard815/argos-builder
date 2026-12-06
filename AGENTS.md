# Argos Builder agent guide

Argos Builder is the profile builder from Argos, on its own: it reads GGUF headers in a models folder (and the model lists of OpenAI-compatible servers), builds llama-server launch profiles, and exports them for llama-swap/Argos, llama-server presets, LiteLLM, Open WebUI, Ollama, compose or a shell. Go 1.24, one module, no build step for the page (`internal/web/page.html` is embedded).

| Path | What |
|---|---|
| `cmd/argos-builder` | config from `AB_*`, startup, shutdown |
| `internal/gguf` | GGUF header reader, KV cache estimate, fake files for tests and the demo |
| `internal/command` | llama-server flag list and the command parser/writer |
| `internal/models` | folder scan, OpenAI-compatible sources |
| `internal/profile` | profiles, settings, the JSON file store |
| `internal/export` | every export format and the importer |
| `internal/web` | routes, preview checks, the page |
| `demo/` | `go run ./demo`: made-up models and a stand-in source |

## Rules

- **Read only outside `/data`.** The builder reads model headers and never writes to the models folder. It never starts models; it only writes text.
- **No shell, no model calls.** It parses commands; it never runs them.
- **Exports must parse.** YAML goes through `yaml.v3` nodes, never string building; every format has a test that reads its output back.
- **Settings and profile fields are one line.** A newline could inject YAML or INI into an export; `Validate` and `SaveSettings` refuse them.
- **Keep keys out of exports.** LiteLLM keys default to `none`; suggest `os.environ/NAME`.
- Flag changes: keep `internal/command/flags.go` in step with Argos's `builder/src/flaglib.py` and `command.py` where they overlap.
- A new format: add it to `Formats`, write its renderer, add a test that parses the output, and add a row to the README table.
- Secrets in env vars only. Dependencies pinned, at least two weeks old.
- New behaviour gets a test (`go test ./...`). Test names: `TestGGUF_*`, `TestCommand_*`, `TestModels_*`, `TestStore_*`, `TestExport_*`, `TestServer_*`.
- Run `gofmt -w .` and `go vet ./...` before committing.
