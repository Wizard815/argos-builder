package export

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Wizard815/argos-builder/internal/command"
	"github.com/Wizard815/argos-builder/internal/models"
	"github.com/Wizard815/argos-builder/internal/profile"
)

// BuilderPath turns a path the server sees back into the builder's own path.
func (e Env) BuilderPath(p string) string {
	srv := strings.TrimRight(e.Settings.ServerModelsDir, "/")
	if p == "" || srv == "" || e.ModelsDir == "" {
		return p
	}
	if p == srv || strings.HasPrefix(p, srv+"/") {
		return strings.TrimRight(e.ModelsDir, "/") + strings.TrimPrefix(p, srv)
	}
	return p
}

// FromCommand turns a launch command into a profile (not saved).
func FromCommand(c command.Command, env Env) profile.Profile {
	p := profile.Profile{Env: c.Env}
	if c.Program != env.Settings.Program {
		p.Program = c.Program
	}
	if m, ok := c.Take("model"); ok {
		p.Model = env.BuilderPath(m)
	}
	c.Take("port") // the exports write the port
	for _, a := range c.Args {
		if pathFlags[a.Name] && a.HasValue {
			a.Value = env.BuilderPath(a.Value)
		}
		p.Args = append(p.Args, a)
	}
	if alias, ok := c.Get("alias"); ok && alias != "" {
		p.Name = alias
	} else if p.Model != "" {
		p.Name = models.SuggestName(p.Model)
	} else if hf, ok := c.Get("hf-repo"); ok {
		p.Name = models.SuggestName(path.Base(strings.SplitN(hf, ":", 2)[0]))
	}
	if _, ok := p.Arg("mmproj"); ok {
		p.Vision = true
	}
	return p
}

// Import reads profiles out of pasted text: an Argos Builder backup, a
// llama-swap or Argos config.yaml, a llama-server presets file, or one
// llama-server command.
func Import(text string, env Env) ([]profile.Profile, []string, error) {
	t := strings.TrimSpace(text)
	if t == "" {
		return nil, nil, errors.New("paste a command, a config.yaml, a models.ini or a backup")
	}
	switch {
	case looksINI(t):
		return importINI(t, env)
	case strings.HasPrefix(t, "{") || strings.HasPrefix(t, "["):
		return importJSON(t)
	case strings.Contains(t, "models:") || strings.Contains(t, "model_list:"):
		return importYAML(t, env)
	}
	c, err := command.Parse(t)
	if err != nil {
		return nil, nil, err
	}
	return []profile.Profile{FromCommand(c, env)}, nil, nil
}

func importJSON(t string) ([]profile.Profile, []string, error) {
	var b Backup
	if err := json.Unmarshal([]byte(t), &b); err == nil && b.ArgosBuilder > 0 {
		return clearIDs(b.Profiles), nil, nil
	}
	var list []profile.Profile
	if err := json.Unmarshal([]byte(t), &list); err != nil {
		return nil, nil, errors.New("that JSON isn't an Argos Builder backup")
	}
	return clearIDs(list), nil, nil
}

func clearIDs(ps []profile.Profile) []profile.Profile {
	for i := range ps {
		ps[i].ID = ""
	}
	return ps
}

func looksINI(t string) bool {
	for _, ln := range strings.Split(t, "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, ";") || strings.HasPrefix(ln, "#") {
			continue
		}
		return len(ln) > 2 && strings.HasPrefix(ln, "[") && strings.HasSuffix(ln, "]") && !strings.ContainsAny(ln, "{\",")
	}
	return false
}

func importINI(t string, env Env) ([]profile.Profile, []string, error) {
	var out []profile.Profile
	var notes []string
	var cur *profile.Profile
	global := []command.Arg{}
	flush := func() {
		if cur != nil {
			out = append(out, *cur)
		}
	}
	for n, ln := range strings.Split(t, "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, ";") || strings.HasPrefix(ln, "#") {
			continue
		}
		if strings.HasPrefix(ln, "[") && strings.HasSuffix(ln, "]") {
			flush()
			name := strings.TrimSpace(ln[1 : len(ln)-1])
			if name == "*" {
				cur = nil
				continue
			}
			cur = &profile.Profile{Name: name, Args: append([]command.Arg(nil), global...)}
			continue
		}
		k, v, ok := strings.Cut(ln, "=")
		if !ok {
			return nil, nil, fmt.Errorf("line %d: expected key = value", n+1)
		}
		k, v = command.Canonical(strings.TrimSpace(k)), strings.TrimSpace(v)
		a := command.Arg{Name: k, Value: v, HasValue: true}
		if f, ok := command.Lookup(k); ok && f.Kind == command.Bool {
			if v == "false" || v == "0" || v == "off" {
				continue
			}
			a = command.Arg{Name: k}
		}
		if cur == nil {
			global = append(global, a)
			continue
		}
		if k == "model" {
			cur.Model = env.BuilderPath(v)
			continue
		}
		cur.Args = append(cur.Args, a)
	}
	flush()
	if len(out) == 0 {
		return nil, nil, errors.New("no [model] sections found")
	}
	return out, notes, nil
}

type swapModel struct {
	Cmd         string   `yaml:"cmd"`
	Env         []string `yaml:"env"`
	Aliases     []string `yaml:"aliases"`
	TTL         int      `yaml:"ttl"`
	Unlisted    bool     `yaml:"unlisted"`
	Description string   `yaml:"description"`
	Name        string   `yaml:"name"`
}

type swapConfig struct {
	Macros map[string]any       `yaml:"macros"`
	Models map[string]swapModel `yaml:"models"`
	Groups map[string]struct {
		Members []string `yaml:"members"`
	} `yaml:"groups"`
	ModelList []any `yaml:"model_list"`
}

func importYAML(t string, env Env) ([]profile.Profile, []string, error) {
	var cfg swapConfig
	if err := yaml.Unmarshal([]byte(t), &cfg); err != nil {
		return nil, nil, fmt.Errorf("that YAML doesn't read: %v", err)
	}
	if len(cfg.Models) == 0 {
		if len(cfg.ModelList) > 0 {
			return nil, nil, errors.New("that is a LiteLLM model list: it only points at servers, so there is no launch command to import")
		}
		return nil, nil, errors.New("no models: found")
	}
	group := map[string]string{}
	for g, v := range cfg.Groups {
		for _, m := range v.Members {
			group[m] = g
		}
	}
	var out []profile.Profile
	var notes []string
	names := make([]string, 0, len(cfg.Models))
	for n := range cfg.Models {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		m := cfg.Models[name]
		cmd := m.Cmd
		for k, v := range cfg.Macros {
			cmd = strings.ReplaceAll(cmd, "${"+k+"}", fmt.Sprint(v))
		}
		c, err := command.Parse(cmd)
		if err != nil {
			notes = append(notes, fmt.Sprintf("%s: %v (skipped)", name, err))
			continue
		}
		p := FromCommand(c, env)
		p.Name = name
		p.Aliases = m.Aliases
		p.TTL = m.TTL
		p.Unlisted = m.Unlisted
		p.Description = m.Description
		p.Group = group[name]
		for _, e := range m.Env {
			k, v, _ := strings.Cut(e, "=")
			p.Env = append(p.Env, command.Env{Key: strings.TrimSpace(k), Value: v})
		}
		if hasMacro(p) {
			notes = append(notes, fmt.Sprintf("%s still has a ${…} macro this builder can't fill in; check its flags.", name))
		}
		out = append(out, p)
	}
	return out, notes, nil
}

func hasMacro(p profile.Profile) bool {
	for _, a := range p.Args {
		if strings.Contains(a.Value, "${") {
			return true
		}
	}
	return strings.Contains(p.Model+p.Program, "${")
}
