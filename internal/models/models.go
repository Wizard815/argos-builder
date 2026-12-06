// Package models finds the models a profile can run: GGUF files in the
// models folder, and the model lists of OpenAI-compatible servers (Argos,
// llama-swap, Ollama, LiteLLM …) named as sources.
package models

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Wizard815/argos-builder/internal/gguf"
)

// File is one model file (a split model is listed once, by its first part).
type File struct {
	Path       string    `json:"path"` // absolute, as the builder sees it
	Rel        string    `json:"rel"`  // relative to the models folder
	Name       string    `json:"name"` // a suggested model id
	Bytes      int64     `json:"bytes"`
	Parts      int       `json:"parts,omitempty"`
	Info       gguf.Info `json:"info"`
	Error      string    `json:"error,omitempty"`
	Projectors []string  `json:"projectors,omitempty"` // mmproj files in the same folder
}

// Scanner lists GGUF files under a folder, reading each header once per
// change of size or time.
type Scanner struct {
	Root     string
	MaxDepth int

	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	size int64
	mod  time.Time
	info gguf.Info
	err  string
}

// Scan walks the folder. Projector files are attached to the models next to them.
func (s *Scanner) Scan() ([]File, []File, error) {
	if s.Root == "" {
		return nil, nil, nil
	}
	root, err := filepath.Abs(s.Root)
	if err != nil {
		return nil, nil, err
	}
	if _, err := os.Stat(root); err != nil {
		return nil, nil, fmt.Errorf("models folder: %w", err)
	}
	maxDepth := s.MaxDepth
	if maxDepth <= 0 {
		maxDepth = 6
	}
	var paths []string
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable folder: skip it, keep going
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			if p != root && (strings.HasPrefix(d.Name(), ".") || strings.Count(rel, string(filepath.Separator)) >= maxDepth) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.EqualFold(filepath.Ext(p), ".gguf") {
			if part, _, ok := gguf.SplitPart(p); ok && part != 1 {
				return nil
			}
			paths = append(paths, p)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	var files, projectors []File
	for _, p := range paths {
		f := s.file(root, p)
		if f.Info.Projector || strings.Contains(strings.ToLower(filepath.Base(p)), "mmproj") {
			f.Info.Projector = true
			projectors = append(projectors, f)
			continue
		}
		files = append(files, f)
	}
	byDir := map[string][]string{}
	for _, pr := range projectors {
		d := filepath.Dir(pr.Path)
		byDir[d] = append(byDir[d], pr.Path)
	}
	for i := range files {
		files[i].Projectors = byDir[filepath.Dir(files[i].Path)]
	}
	sort.Slice(files, func(i, j int) bool { return strings.ToLower(files[i].Rel) < strings.ToLower(files[j].Rel) })
	return files, projectors, nil
}

func (s *Scanner) file(root, p string) File {
	rel, _ := filepath.Rel(root, p)
	f := File{Path: p, Rel: filepath.ToSlash(rel), Name: SuggestName(p)}
	parts := gguf.Parts(p)
	if len(parts) > 1 {
		f.Parts = len(parts)
	}
	for _, part := range parts {
		if st, err := os.Stat(part); err == nil {
			f.Bytes += st.Size()
		}
	}
	st, err := os.Stat(p)
	if err != nil {
		f.Error = err.Error()
		return f
	}
	s.mu.Lock()
	if s.cache == nil {
		s.cache = map[string]cached{}
	}
	c, ok := s.cache[p]
	s.mu.Unlock()
	if !ok || c.size != st.Size() || !c.mod.Equal(st.ModTime()) {
		info, err := gguf.Read(p)
		c = cached{size: st.Size(), mod: st.ModTime(), info: info}
		if err != nil {
			c.err = err.Error()
		}
		s.mu.Lock()
		s.cache[p] = c
		s.mu.Unlock()
	}
	f.Info, f.Error = c.info, c.err
	return f
}

// SuggestName is a model id for a file: its name without .gguf and the split
// suffix, lower case, with anything odd turned into "-".
// /models/Qwen3-8B-Q4_K_M.gguf -> qwen3-8b-q4_k_m
func SuggestName(path string) string {
	base := filepath.Base(path)
	if i := strings.LastIndex(strings.ToLower(base), ".gguf"); i >= 0 {
		base = base[:i]
	}
	if _, _, ok := gguf.SplitPart(filepath.Base(path)); ok {
		base = base[:len(base)-len("-00001-of-00002")]
	}
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(base) {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-'
		if ok {
			b.WriteRune(r)
			dash = false
		} else if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-.")
	if out == "" {
		return "model"
	}
	return out
}

// Source is an OpenAI-compatible server whose /models list the builder shows.
type Source struct {
	Name string `json:"name"`
	URL  string `json:"url"` // base URL ending in /v1
	Key  string `json:"-"`
}

// Remote is one model a source serves.
type Remote struct {
	Source string `json:"source"`
	ID     string `json:"id"`
	Owner  string `json:"owned_by,omitempty"`
}

// SourceResult is what one source answered.
type SourceResult struct {
	Name   string   `json:"name"`
	URL    string   `json:"url"`
	Models []Remote `json:"models"`
	Error  string   `json:"error,omitempty"`
}

// ParseSources reads "argos=http://argos:8080/v1,ollama=http://ollama:11434/v1".
// keyFor returns the API key for a source name ("" for none).
func ParseSources(spec string, keyFor func(name string) string) ([]Source, error) {
	var out []Source
	for _, item := range strings.Split(spec, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		name, url, ok := strings.Cut(item, "=")
		if !ok || strings.TrimSpace(name) == "" || !(strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://")) {
			return nil, fmt.Errorf("source %q: write it as name=http://host:port/v1", item)
		}
		name = strings.TrimSpace(name)
		out = append(out, Source{Name: name, URL: strings.TrimRight(strings.TrimSpace(url), "/"), Key: keyFor(name)})
	}
	return out, nil
}

// Fetch asks every source for its models, in parallel.
func Fetch(ctx context.Context, client *http.Client, sources []Source) []SourceResult {
	out := make([]SourceResult, len(sources))
	var wg sync.WaitGroup
	for i, src := range sources {
		wg.Add(1)
		go func(i int, src Source) {
			defer wg.Done()
			r := SourceResult{Name: src.Name, URL: src.URL, Models: []Remote{}}
			ids, err := fetchOne(ctx, client, src)
			if err != nil {
				r.Error = err.Error()
			}
			for _, m := range ids {
				m.Source = src.Name
				r.Models = append(r.Models, m)
			}
			out[i] = r
		}(i, src)
	}
	wg.Wait()
	return out
}

func fetchOne(ctx context.Context, client *http.Client, src Source) ([]Remote, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.URL+"/models", nil)
	if err != nil {
		return nil, err
	}
	if src.Key != "" {
		req.Header.Set("Authorization", "Bearer "+src.Key)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("can't reach %s: %v", src.URL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s/models answered %s", src.URL, resp.Status)
	}
	var body struct {
		Data []struct {
			ID      string `json:"id"`
			OwnedBy string `json:"owned_by"`
		} `json:"data"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 8<<20)).Decode(&body); err != nil {
		return nil, fmt.Errorf("%s/models isn't an OpenAI model list: %v", src.URL, err)
	}
	out := make([]Remote, 0, len(body.Data))
	for _, d := range body.Data {
		if d.ID != "" {
			out = append(out, Remote{ID: d.ID, Owner: d.OwnedBy})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Describe returns what the scanner knows about one model file under the
// folder. Paths outside the folder are not read.
func (s *Scanner) Describe(p string) (File, bool) {
	if s.Root == "" || p == "" {
		return File{}, false
	}
	root, err := filepath.Abs(s.Root)
	if err != nil {
		return File{}, false
	}
	clean := filepath.Clean(p)
	rel, err := filepath.Rel(root, clean)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return File{}, false
	}
	if _, err := os.Stat(clean); err != nil {
		return File{}, false
	}
	f := s.file(root, clean)
	entries, _ := os.ReadDir(filepath.Dir(clean))
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".gguf") {
			continue
		}
		p := filepath.Join(filepath.Dir(clean), e.Name())
		if p == clean {
			continue
		}
		if strings.Contains(strings.ToLower(e.Name()), "mmproj") || s.file(root, p).Info.Projector {
			f.Projectors = append(f.Projectors, p)
		}
	}
	return f, true
}
