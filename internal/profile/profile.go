// Package profile holds launch profiles, the builder's settings and the
// file store they live in.
package profile

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Wizard815/argos-builder/internal/command"
)

// Profile is one way to run one model: the served name, the model, the
// llama-server flags, and the client settings the exports carry along.
type Profile struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`                  // the model id clients ask for
	Model       string        `json:"model,omitempty"`       // GGUF path as the builder sees it (under the models folder)
	Source      string        `json:"source,omitempty"`      // "" for a local file, else the source's name
	Upstream    string        `json:"upstream,omitempty"`    // the source's own id, for a model from a source
	Description string        `json:"description,omitempty"` // shown in /v1/models and Open WebUI
	Aliases     []string      `json:"aliases,omitempty"`
	Group       string        `json:"group,omitempty"` // llama-swap group
	TTL         int           `json:"ttl,omitempty"`   // seconds idle before unloading, 0 = never
	Unlisted    bool          `json:"unlisted,omitempty"`
	Program     string        `json:"program,omitempty"` // "" = the settings' program
	Env         []command.Env `json:"env,omitempty"`
	Args        []command.Arg `json:"args,omitempty"`   // without -m and --port: those come from Model and the export
	System      string        `json:"system,omitempty"` // system prompt for clients (Open WebUI, Ollama)
	Vision      bool          `json:"vision,omitempty"` // tell clients it takes images
	Tools       bool          `json:"tools,omitempty"`  // tell clients it can call tools
	Updated     time.Time     `json:"updated"`
}

// Arg returns the value of a flag in the profile.
func (p Profile) Arg(name string) (string, bool) {
	for _, a := range p.Args {
		if a.Name == name {
			return a.Value, true
		}
	}
	return "", false
}

// Local says whether the profile runs a model file (or a Hugging Face repo) itself.
func (p Profile) Local() bool {
	if p.Source != "" {
		return false
	}
	if p.Model != "" {
		return true
	}
	_, hf := p.Arg("hf-repo")
	return hf
}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+-]{0,127}$`)

// Validate checks what every export relies on.
func (p Profile) Validate() error {
	if !nameRe.MatchString(p.Name) {
		return errors.New("the name must start with a letter or digit and use only letters, digits and . _ - : / @ + (no spaces)")
	}
	for _, a := range p.Aliases {
		if !nameRe.MatchString(a) {
			return fmt.Errorf("alias %q has characters a model id can't have", a)
		}
		if a == p.Name {
			return fmt.Errorf("alias %q is the profile's own name", a)
		}
	}
	for _, e := range p.Env {
		if !regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`).MatchString(e.Key) {
			return fmt.Errorf("environment variable %q isn't a valid name", e.Key)
		}
	}
	if p.TTL < 0 {
		return errors.New("ttl can't be negative")
	}
	if strings.ContainsAny(p.Name+p.Model+p.Program, "\n\r") {
		return errors.New("name, model and program must be one line")
	}
	return nil
}

// Settings say how the exports should see the world outside the builder.
type Settings struct {
	ServerModelsDir string `json:"server_models_dir"` // where the server finds the models folder ("" = same path as here)
	Program         string `json:"program"`           // llama-server, or its full path on the server
	Host            string `json:"host"`              // --host written into llama-swap commands ("" = leave out)
	APIBase         string `json:"api_base"`          // where LiteLLM and Open WebUI reach the served models
	APIKey          string `json:"api_key"`           // LiteLLM's api_key line (os.environ/NAME keeps it out of the file)
	DockerImage     string `json:"docker_image"`      // llama.cpp server image for compose
	DefaultTTL      int    `json:"default_ttl"`       // ttl written when a profile has none
	FirstPort       int    `json:"first_port"`        // first host port in compose
}

// DefaultSettings are what a new install starts with.
func DefaultSettings() Settings {
	return Settings{
		Program:     "llama-server",
		APIBase:     "http://llama-swap:8080/v1",
		APIKey:      "none",
		DockerImage: "ghcr.io/ggml-org/llama.cpp:server-cuda",
		FirstPort:   8001,
	}
}

// Store keeps profiles and settings in two JSON files.
type Store struct {
	mu       sync.Mutex
	dir      string
	profiles map[string]Profile
	settings Settings
}

// Open loads (or starts) the store in dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, profiles: map[string]Profile{}, settings: DefaultSettings()}
	var list []Profile
	if err := readJSON(filepath.Join(dir, "profiles.json"), &list); err != nil {
		return nil, fmt.Errorf("profiles.json: %w", err)
	}
	for _, p := range list {
		s.profiles[p.ID] = p
	}
	if err := readJSON(filepath.Join(dir, "settings.json"), &s.settings); err != nil {
		return nil, fmt.Errorf("settings.json: %w", err)
	}
	return s, nil
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// List returns every profile, sorted by name.
func (s *Store) List() []Profile {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listLocked()
}

func (s *Store) listLocked() []Profile {
	out := make([]Profile, 0, len(s.profiles))
	for _, p := range s.profiles {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Get returns one profile.
func (s *Store) Get(id string) (Profile, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.profiles[id]
	return p, ok
}

// ErrNameTaken means another profile already serves that name or alias.
var ErrNameTaken = errors.New("another profile already uses that name")

// Save adds or replaces a profile. A new one (no ID) gets an ID.
func (s *Store) Save(p Profile) (Profile, error) {
	if err := p.Validate(); err != nil {
		return p, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.ID == "" {
		p.ID = newID()
	} else if _, ok := s.profiles[p.ID]; !ok {
		return p, errors.New("no profile with that id")
	}
	mine := map[string]bool{p.Name: true}
	for _, a := range p.Aliases {
		mine[a] = true
	}
	for _, o := range s.profiles {
		if o.ID == p.ID {
			continue
		}
		for _, n := range append([]string{o.Name}, o.Aliases...) {
			if mine[n] {
				return p, fmt.Errorf("%w: %q is used by %q", ErrNameTaken, n, o.Name)
			}
		}
	}
	p.Updated = time.Now().UTC().Truncate(time.Second)
	s.profiles[p.ID] = p
	if err := writeJSON(filepath.Join(s.dir, "profiles.json"), s.listLocked()); err != nil {
		return p, err
	}
	return p, nil
}

// Delete removes a profile.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.profiles[id]; !ok {
		return errors.New("no profile with that id")
	}
	delete(s.profiles, id)
	return writeJSON(filepath.Join(s.dir, "profiles.json"), s.listLocked())
}

// Settings returns the current settings.
func (s *Store) Settings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings
}

// SaveSettings replaces the settings.
func (s *Store) SaveSettings(v Settings) error {
	if strings.TrimSpace(v.Program) == "" {
		v.Program = "llama-server"
	}
	if v.DefaultTTL < 0 {
		return errors.New("default ttl can't be negative")
	}
	if v.FirstPort <= 0 || v.FirstPort > 65000 {
		v.FirstPort = 8001
	}
	for _, f := range []string{v.ServerModelsDir, v.Program, v.Host, v.APIBase, v.APIKey, v.DockerImage} {
		if strings.ContainsAny(f, "\n\r") {
			return errors.New("settings must be one line each")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := writeJSON(filepath.Join(s.dir, "settings.json"), v); err != nil {
		return err
	}
	s.settings = v
	return nil
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
