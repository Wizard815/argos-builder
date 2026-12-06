// Package export turns profiles into text another program reads: a
// llama-swap (or Argos) config, llama-server's router presets, LiteLLM's
// model list, Open WebUI's model import, an Ollama Modelfile, a compose file
// or a plain shell command.
package export

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Wizard815/argos-builder/internal/command"
	"github.com/Wizard815/argos-builder/internal/profile"
)

// Format describes one export.
type Format struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Filename string `json:"filename"`
	Lang     string `json:"lang"` // yaml, ini, json, sh, text
	Help     string `json:"help"`
}

// Formats is every export, in the order the page shows them.
var Formats = []Format{
	{ID: "llama-swap", Label: "llama-swap / Argos", Filename: "config.yaml", Lang: "yaml",
		Help: "Paste the entries under models: in llama-swap's (or Argos's) config.yaml. ${PORT} is filled in by llama-swap."},
	{ID: "presets", Label: "llama-server presets", Filename: "models.ini", Lang: "ini",
		Help: "llama-server's router mode: save as models.ini and start llama-server --models-preset models.ini."},
	{ID: "litellm", Label: "LiteLLM", Filename: "litellm_config.yaml", Lang: "yaml",
		Help: "Paste the entries under model_list: in LiteLLM's config.yaml. They point at the API base in Settings."},
	{ID: "openwebui", Label: "Open WebUI", Filename: "openwebui-models.json", Lang: "json",
		Help: "Open WebUI: Workspace > Models > Import, pick this file. It sets each model's system prompt and sampling; the model itself comes from your connection."},
	{ID: "ollama", Label: "Ollama Modelfile", Filename: "Modelfile", Lang: "text",
		Help: "Save as Modelfile and run ollama create <name> -f Modelfile. One Modelfile per model."},
	{ID: "compose", Label: "Docker compose", Filename: "docker-compose.yml", Lang: "yaml",
		Help: "One llama.cpp server container per profile, each on its own port. Set MODELS_DIR to your models folder."},
	{ID: "shell", Label: "llama-server command", Filename: "run.sh", Lang: "sh",
		Help: "The command to type, or to paste into Argos's or Odysseus's builder."},
	{ID: "json", Label: "Argos Builder backup", Filename: "argos-builder-profiles.json", Lang: "json",
		Help: "Every setting of these profiles. Import it into another Argos Builder."},
}

// Lookup finds a format by id.
func Lookup(id string) (Format, bool) {
	for _, f := range Formats {
		if f.ID == id {
			return f, true
		}
	}
	return Format{}, false
}

// Env is what the exports need to know besides the profiles.
type Env struct {
	Settings  profile.Settings
	ModelsDir string            // the models folder as the builder sees it
	Sources   map[string]string // source name -> base URL, for profiles from a source
}

// Result is one export.
type Result struct {
	Format   string   `json:"format"`
	Text     string   `json:"text"`
	Filename string   `json:"filename"`
	Notes    []string `json:"notes,omitempty"` // what was skipped or needs a look
}

// Render writes the profiles in one format.
func Render(format string, ps []profile.Profile, env Env) (Result, error) {
	f, ok := Lookup(format)
	if !ok {
		return Result{}, fmt.Errorf("unknown format %q", format)
	}
	r := Result{Format: f.ID, Filename: f.Filename}
	var err error
	switch f.ID {
	case "llama-swap":
		r.Text, r.Notes, err = llamaSwap(ps, env)
	case "presets":
		r.Text, r.Notes = presets(ps, env)
	case "litellm":
		r.Text, r.Notes, err = litellm(ps, env)
	case "openwebui":
		r.Text, r.Notes, err = openWebUI(ps, env)
	case "ollama":
		r.Text, r.Notes = ollama(ps, env)
	case "compose":
		r.Text, r.Notes, err = compose(ps, env)
	case "shell":
		r.Text, r.Notes = shell(ps, env)
	case "json":
		r.Text, err = backup(ps)
	}
	if len(ps) == 1 && f.ID == "ollama" {
		r.Filename = "Modelfile"
	}
	return r, err
}

// ---- the launch command ----------------------------------------------------

var pathFlags = map[string]bool{"mmproj": true, "model-draft": true}

// ServerPath is where the server finds a file the builder sees at p.
func (e Env) ServerPath(p string) string {
	if p == "" || e.Settings.ServerModelsDir == "" || e.ModelsDir == "" {
		return p
	}
	rel, err := filepath.Rel(e.ModelsDir, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return p
	}
	return strings.TrimRight(e.Settings.ServerModelsDir, "/") + "/" + filepath.ToSlash(rel)
}

type portMode int

const (
	portAsIs  portMode = iota // keep what the profile says
	portSwap                  // --port ${PORT}
	portFixed                 // --host 0.0.0.0 --port 8080 (a container)
	portNone                  // no host or port (router presets)
)

// Command is the profile's llama-server command, with paths as the server sees them.
func Command(p profile.Profile, env Env, mode portMode) command.Command {
	c := command.Command{Program: p.Program, Env: append([]command.Env(nil), p.Env...)}
	if c.Program == "" {
		c.Program = env.Settings.Program
	}
	if c.Program == "" {
		c.Program = "llama-server"
	}
	if p.Model != "" {
		c.Args = append(c.Args, command.Arg{Name: "model", Value: env.ServerPath(p.Model), HasValue: true})
	}
	for _, a := range p.Args {
		if a.Name == "model" && p.Model != "" {
			continue
		}
		if pathFlags[a.Name] && a.HasValue {
			a.Value = env.ServerPath(a.Value)
		}
		c.Args = append(c.Args, a)
	}
	switch mode {
	case portSwap:
		c.Take("port")
		if _, ok := c.Get("host"); !ok && env.Settings.Host != "" {
			c.Args = append(c.Args, command.Arg{Name: "host", Value: env.Settings.Host, HasValue: true})
		}
		c.Args = append(c.Args, command.Arg{Name: "port", Value: "${PORT}", HasValue: true})
	case portFixed:
		c.Take("host")
		c.Take("port")
		c.Args = append(c.Args, command.Arg{Name: "host", Value: "0.0.0.0", HasValue: true},
			command.Arg{Name: "port", Value: "8080", HasValue: true})
	case portNone:
		c.Take("host")
		c.Take("port")
	}
	return c
}

// ---- YAML helpers ----------------------------------------------------------

func str(s string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s} }
func num(n string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Value: n} }
func boolean(b bool) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(b)}
}
func literal(s string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s, Style: yaml.LiteralStyle}
}
func mapping(kv ...any) *yaml.Node {
	n := &yaml.Node{Kind: yaml.MappingNode}
	for i := 0; i+1 < len(kv); i += 2 {
		v, ok := kv[i+1].(*yaml.Node)
		if !ok || v == nil {
			continue
		}
		n.Content = append(n.Content, str(kv[i].(string)), v)
	}
	return n
}
func seq(items ...*yaml.Node) *yaml.Node {
	return &yaml.Node{Kind: yaml.SequenceNode, Content: items}
}
func strSeq(items []string, flow bool) *yaml.Node {
	n := seq()
	if flow {
		n.Style = yaml.FlowStyle
	}
	for _, s := range items {
		n.Content = append(n.Content, str(s))
	}
	return n
}

func dump(header string, root *yaml.Node) (string, error) {
	var b bytes.Buffer
	b.WriteString(header)
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		return "", err
	}
	_ = enc.Close()
	return b.String(), nil
}

// numeric writes a number as a YAML number when it is one, else as a string.
func numeric(v string) *yaml.Node {
	if _, err := strconv.ParseFloat(v, 64); err == nil {
		return num(v)
	}
	return str(v)
}

// ---- llama-swap / Argos ----------------------------------------------------

func llamaSwap(ps []profile.Profile, env Env) (string, []string, error) {
	var notes []string
	models := mapping()
	groups := map[string][]string{}
	for _, p := range ps {
		if !p.Local() {
			notes = append(notes, fmt.Sprintf("%s comes from %s, not a file here, so llama-swap can't start it: left out.", p.Name, p.Source))
			continue
		}
		c := Command(p, env, portSwap)
		envList := c.Env
		c.Env = nil // llama-swap starts the program without a shell: env goes in env:
		entry := mapping(
			"cmd", literal(c.String(true, "  ")+"\n"),
		)
		if p.Description != "" {
			entry.Content = append(entry.Content, str("description"), str(p.Description))
		}
		if len(envList) > 0 {
			var kv []string
			for _, e := range envList {
				kv = append(kv, e.Key+"="+e.Value)
			}
			entry.Content = append(entry.Content, str("env"), strSeq(kv, false))
		}
		if len(p.Aliases) > 0 {
			entry.Content = append(entry.Content, str("aliases"), strSeq(p.Aliases, false))
		}
		ttl := p.TTL
		if ttl == 0 {
			ttl = env.Settings.DefaultTTL
		}
		if ttl > 0 {
			entry.Content = append(entry.Content, str("ttl"), num(strconv.Itoa(ttl)))
		}
		if p.Unlisted {
			entry.Content = append(entry.Content, str("unlisted"), boolean(true))
		}
		models.Content = append(models.Content, str(p.Name), entry)
		if p.Group != "" {
			groups[p.Group] = append(groups[p.Group], p.Name)
		}
	}
	root := mapping("models", models)
	if len(groups) > 0 {
		g := mapping()
		for _, name := range sortedKeys(groups) {
			g.Content = append(g.Content, str(name), mapping(
				"swap", boolean(true),
				"exclusive", boolean(true),
				"members", strSeq(groups[name], false),
			))
		}
		root.Content = append(root.Content, str("groups"), g)
	}
	out, err := dump("# Made with Argos Builder. Paste the entries under models: in llama-swap's or Argos's config.yaml.\n", root)
	return out, notes, err
}

// ---- llama-server router presets -------------------------------------------

var iniSafe = regexp.MustCompile(`^[^\n\r;#\[\]]*$`)

func presets(ps []profile.Profile, env Env) (string, []string) {
	var notes []string
	var b strings.Builder
	b.WriteString("; Made with Argos Builder.\n; Start the router with: llama-server --models-preset models.ini\n")
	for _, p := range ps {
		if !p.Local() {
			notes = append(notes, fmt.Sprintf("%s comes from %s, not a file here: left out.", p.Name, p.Source))
			continue
		}
		c := Command(p, env, portNone)
		fmt.Fprintf(&b, "\n[%s]\n", p.Name)
		if p.Description != "" {
			fmt.Fprintf(&b, "; %s\n", oneLine(p.Description))
		}
		for _, e := range c.Env {
			notes = append(notes, fmt.Sprintf("%s sets %s; presets can't carry environment variables, so set it on the router.", p.Name, e.Key))
		}
		if c.Program != "llama-server" && filepath.Base(c.Program) != "llama-server" {
			notes = append(notes, fmt.Sprintf("%s runs %s; the router always uses its own llama-server.", p.Name, c.Program))
		}
		for _, a := range c.Args {
			if a.Name == "" {
				notes = append(notes, fmt.Sprintf("%s has a bare argument %q that a preset can't hold: left out.", p.Name, a.Value))
				continue
			}
			key := longName(a.Name)
			val := "true"
			if a.HasValue {
				val = a.Value
			}
			if !iniSafe.MatchString(val) {
				notes = append(notes, fmt.Sprintf("%s: the value of %s has characters an INI line can't hold: left out.", p.Name, key))
				continue
			}
			fmt.Fprintf(&b, "%s = %s\n", key, val)
		}
		if len(p.Aliases) > 0 {
			fmt.Fprintf(&b, "; aliases (not part of presets): %s\n", strings.Join(p.Aliases, ", "))
		}
	}
	return b.String(), notes
}

// longName is the flag's long form without dashes, the way preset keys are written.
func longName(name string) string {
	s := command.Spelling(name)
	if f, ok := command.Lookup(name); ok {
		for _, sp := range f.Spellings {
			if strings.HasPrefix(sp, "--") {
				s = sp
				break
			}
		}
	}
	return strings.TrimLeft(s, "-")
}

// ---- client settings (LiteLLM, Open WebUI, Ollama) -------------------------

// sampling maps profile flags to the OpenAI-style request fields clients send.
var sampling = []struct{ flag, openai, ollama string }{
	{"temp", "temperature", "temperature"},
	{"top-p", "top_p", "top_p"},
	{"top-k", "top_k", "top_k"},
	{"min-p", "min_p", "min_p"},
	{"repeat-penalty", "repeat_penalty", "repeat_penalty"},
	{"presence-penalty", "presence_penalty", "presence_penalty"},
	{"seed", "seed", "seed"},
	{"n-predict", "max_tokens", "num_predict"},
}

// litellmParams are the sampling fields LiteLLM passes on for an openai/ model.
var litellmParams = map[string]bool{"temperature": true, "top_p": true, "presence_penalty": true, "seed": true, "max_tokens": true}

func apiBase(p profile.Profile, env Env) string {
	if p.Source != "" {
		if u, ok := env.Sources[p.Source]; ok {
			return u
		}
	}
	return env.Settings.APIBase
}

func upstreamID(p profile.Profile) string {
	if p.Upstream != "" {
		return p.Upstream
	}
	return p.Name
}

func litellm(ps []profile.Profile, env Env) (string, []string, error) {
	var notes []string
	list := seq()
	for _, p := range ps {
		params := mapping(
			"model", str("openai/"+upstreamID(p)),
			"api_base", str(apiBase(p, env)),
		)
		if env.Settings.APIKey != "" {
			params.Content = append(params.Content, str("api_key"), str(env.Settings.APIKey))
		}
		for _, s := range sampling {
			if v, ok := p.Arg(s.flag); ok && litellmParams[s.openai] {
				params.Content = append(params.Content, str(s.openai), numeric(v))
			}
		}
		info := mapping()
		if ctx, ok := p.Arg("ctx-size"); ok {
			if n, err := strconv.Atoi(ctx); err == nil && n > 0 {
				info.Content = append(info.Content, str("max_input_tokens"), num(strconv.Itoa(n)))
			}
		}
		if _, ok := p.Arg("embedding"); ok {
			info.Content = append(info.Content, str("mode"), str("embedding"))
		} else if _, ok := p.Arg("reranking"); ok {
			info.Content = append(info.Content, str("mode"), str("rerank"))
		}
		if p.Vision {
			info.Content = append(info.Content, str("supports_vision"), boolean(true))
		}
		if p.Tools {
			info.Content = append(info.Content, str("supports_function_calling"), boolean(true))
		}
		for _, name := range append([]string{p.Name}, p.Aliases...) {
			entry := mapping("model_name", str(name), "litellm_params", params)
			if len(info.Content) > 0 {
				entry.Content = append(entry.Content, str("model_info"), info)
			}
			list.Content = append(list.Content, entry)
		}
		if p.System != "" {
			notes = append(notes, fmt.Sprintf("%s has a system prompt; LiteLLM's model list doesn't carry one, so set it in the client.", p.Name))
		}
	}
	out, err := dump("# Made with Argos Builder. Paste the entries under model_list: in LiteLLM's config.yaml.\n", mapping("model_list", list))
	return out, notes, err
}

func openWebUI(ps []profile.Profile, env Env) (string, []string, error) {
	type meta struct {
		ProfileImageURL string          `json:"profile_image_url"`
		Description     string          `json:"description,omitempty"`
		Capabilities    map[string]bool `json:"capabilities,omitempty"`
		Tags            []any           `json:"tags"`
	}
	type model struct {
		ID            string         `json:"id"`
		BaseModelID   *string        `json:"base_model_id"`
		Name          string         `json:"name"`
		Meta          meta           `json:"meta"`
		Params        map[string]any `json:"params"`
		AccessControl any            `json:"access_control"`
		IsActive      bool           `json:"is_active"`
	}
	var notes []string
	out := []model{}
	for _, p := range ps {
		m := model{ID: p.Name, Name: p.Name, IsActive: true, Params: map[string]any{},
			Meta: meta{ProfileImageURL: "/static/favicon.png", Description: p.Description, Tags: []any{}}}
		if p.Upstream != "" && p.Upstream != p.Name {
			up := p.Upstream
			m.BaseModelID = &up // a workspace model on top of the source's model
		}
		if p.System != "" {
			m.Params["system"] = p.System
		}
		for _, s := range sampling {
			if v, ok := p.Arg(s.flag); ok {
				if f, err := strconv.ParseFloat(v, 64); err == nil {
					m.Params[s.openai] = f
				}
			}
		}
		if p.Tools {
			m.Params["function_calling"] = "native"
		}
		if p.Vision {
			m.Meta.Capabilities = map[string]bool{"vision": true}
		}
		out = append(out, m)
	}
	if len(ps) > 0 {
		notes = append(notes, "Open WebUI matches these by id: the connection must list each name (the API base in Settings, e.g. llama-swap or Argos).")
	}
	b, err := json.MarshalIndent(out, "", "  ")
	return string(b) + "\n", notes, err
}

func ollama(ps []profile.Profile, env Env) (string, []string) {
	var notes []string
	var b strings.Builder
	for _, p := range ps {
		if p.Model == "" || p.Source != "" {
			notes = append(notes, fmt.Sprintf("%s has no model file here: left out (Ollama builds from a GGUF file).", p.Name))
			continue
		}
		if len(ps) > 1 {
			fmt.Fprintf(&b, "# ===== %s: save as its own Modelfile, then: ollama create %s -f Modelfile =====\n", p.Name, p.Name)
		} else {
			fmt.Fprintf(&b, "# Made with Argos Builder. Run: ollama create %s -f Modelfile\n", p.Name)
		}
		fmt.Fprintf(&b, "FROM %s\n", env.ServerPath(p.Model))
		if mm, ok := p.Arg("mmproj"); ok && mm != "" {
			notes = append(notes, fmt.Sprintf("%s has a vision projector; Ollama only takes one for some models: add a second FROM line for it if yours does.", p.Name))
		}
		params := []struct{ key, flag string }{{"num_ctx", "ctx-size"}, {"num_gpu", "n-gpu-layers"}, {"num_thread", "threads"}}
		for _, pp := range params {
			if v, ok := p.Arg(pp.flag); ok && v != "" {
				fmt.Fprintf(&b, "PARAMETER %s %s\n", pp.key, v)
			}
		}
		for _, s := range sampling {
			if v, ok := p.Arg(s.flag); ok && v != "" {
				fmt.Fprintf(&b, "PARAMETER %s %s\n", s.ollama, v)
			}
		}
		if p.System != "" {
			fmt.Fprintf(&b, "SYSTEM \"\"\"%s\"\"\"\n", strings.ReplaceAll(p.System, `"""`, `" " "`))
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n") + "\n", notes
}

// ---- docker compose --------------------------------------------------------

var serviceRe = regexp.MustCompile(`[^a-z0-9_-]+`)

func compose(ps []profile.Profile, env Env) (string, []string, error) {
	var notes []string
	services := mapping()
	port := env.Settings.FirstPort
	if port <= 0 {
		port = 8001
	}
	image := env.Settings.DockerImage
	if image == "" {
		image = "ghcr.io/ggml-org/llama.cpp:server"
	}
	mount := env.Settings.ServerModelsDir
	if mount == "" {
		mount = env.ModelsDir
	}
	if mount == "" {
		mount = "/models"
	}
	used := map[string]bool{}
	for _, p := range ps {
		if !p.Local() {
			notes = append(notes, fmt.Sprintf("%s comes from %s, not a file here: left out.", p.Name, p.Source))
			continue
		}
		c := Command(p, env, portFixed)
		name := strings.Trim(serviceRe.ReplaceAllString(strings.ToLower(p.Name), "-"), "-")
		if name == "" {
			name = "model"
		}
		for base, i := name, 2; used[name]; i++ {
			name = fmt.Sprintf("%s-%d", base, i)
		}
		used[name] = true
		var args []string
		for _, a := range c.Args {
			args = append(args, a.Tokens()...)
		}
		svc := mapping(
			"image", str(image),
			"container_name", str(name),
			"restart", str("unless-stopped"),
			"command", strSeq(args, false),
			"volumes", strSeq([]string{"${MODELS_DIR:-./models}:" + mount + ":ro"}, false),
			"ports", strSeq([]string{fmt.Sprintf("%d:8080", port)}, false),
		)
		if len(c.Env) > 0 {
			e := mapping()
			for _, kv := range c.Env {
				e.Content = append(e.Content, str(kv.Key), str(kv.Value))
			}
			svc.Content = append(svc.Content, str("environment"), e)
		}
		switch {
		case strings.Contains(image, "rocm"):
			svc.Content = append(svc.Content,
				str("devices"), strSeq([]string{"/dev/kfd", "/dev/dri"}, false),
				str("group_add"), strSeq([]string{"video", "render"}, false))
		case strings.Contains(image, "cuda"):
			svc.Content = append(svc.Content, str("deploy"), mapping("resources", mapping("reservations", mapping("devices",
				seq(mapping("driver", str("nvidia"), "count", str("all"), "capabilities", strSeq([]string{"gpu"}, true)))))))
		case strings.Contains(image, "vulkan"):
			svc.Content = append(svc.Content, str("devices"), strSeq([]string{"/dev/dri"}, false))
		}
		if c.Program != "llama-server" && filepath.Base(c.Program) != "llama-server" {
			notes = append(notes, fmt.Sprintf("%s runs %s; the image starts its own llama-server.", p.Name, c.Program))
		}
		services.Content = append(services.Content, str(name), svc)
		port++
	}
	out, err := dump("# Made with Argos Builder. Set MODELS_DIR to the models folder on this host.\n", mapping("services", services))
	return out, notes, err
}

// ---- shell ----------------------------------------------------------------

func shell(ps []profile.Profile, env Env) (string, []string) {
	var notes []string
	var parts []string
	for _, p := range ps {
		if !p.Local() {
			notes = append(notes, fmt.Sprintf("%s comes from %s, not a file here: left out.", p.Name, p.Source))
			continue
		}
		c := Command(p, env, portAsIs)
		s := c.String(true, "  ")
		if len(ps) > 1 {
			s = "# " + p.Name + "\n" + s
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, "\n\n") + "\n", notes
}

// ---- backup ---------------------------------------------------------------

// Backup is the file the json export writes and the importer reads back.
type Backup struct {
	ArgosBuilder int               `json:"argos_builder"`
	Profiles     []profile.Profile `json:"profiles"`
}

func backup(ps []profile.Profile) (string, error) {
	if ps == nil {
		ps = []profile.Profile{}
	}
	b, err := json.MarshalIndent(Backup{ArgosBuilder: 1, Profiles: ps}, "", "  ")
	return string(b) + "\n", err
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func sortedKeys(m map[string][]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
