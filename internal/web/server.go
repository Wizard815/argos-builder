// Package web serves the builder's page and its JSON API.
package web

import (
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/Wizard815/argos-builder/internal/command"
	"github.com/Wizard815/argos-builder/internal/export"
	"github.com/Wizard815/argos-builder/internal/models"
	"github.com/Wizard815/argos-builder/internal/profile"
)

//go:embed page.html
var page []byte

// Server is the builder's HTTP side.
type Server struct {
	Store   *profile.Store
	Scanner *models.Scanner
	Sources []models.Source
	Token   string // "" = no login
	Version string
	Client  *http.Client
}

// Handler returns every route.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.index)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok\n")) })
	api := http.NewServeMux()
	api.HandleFunc("GET /api/info", s.info)
	api.HandleFunc("GET /api/models", s.models)
	api.HandleFunc("GET /api/flags", s.flags)
	api.HandleFunc("GET /api/formats", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, export.Formats) })
	api.HandleFunc("GET /api/profiles", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, s.Store.List()) })
	api.HandleFunc("POST /api/profiles", s.saveProfile)
	api.HandleFunc("PUT /api/profiles/{id}", s.saveProfile)
	api.HandleFunc("DELETE /api/profiles/{id}", s.deleteProfile)
	api.HandleFunc("POST /api/preview", s.preview)
	api.HandleFunc("POST /api/export", s.export)
	api.HandleFunc("POST /api/import", s.importText)
	api.HandleFunc("GET /api/settings", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, s.Store.Settings()) })
	api.HandleFunc("PUT /api/settings", s.saveSettings)
	mux.Handle("/api/", s.auth(api))
	return secure(mux)
}

func secure(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'")
		h.ServeHTTP(w, r)
	})
}

func (s *Server) auth(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Token != "" && r.URL.Path != "/api/info" {
			got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if subtle.ConstantTimeCompare([]byte(got), []byte(s.Token)) != 1 {
				writeErr(w, http.StatusUnauthorized, "sign in with the token from AB_TOKEN")
				return
			}
		}
		if r.Method == http.MethodPost || r.Method == http.MethodPut {
			// a browser form from another site can't send JSON with this header
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
				writeErr(w, http.StatusUnsupportedMediaType, "send JSON")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
		}
		h.ServeHTTP(w, r)
	})
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(page)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("the request isn't valid JSON: %v", err)
	}
	return nil
}

func (s *Server) env() export.Env {
	src := map[string]string{}
	for _, x := range s.Sources {
		src[x.Name] = x.URL
	}
	return export.Env{Settings: s.Store.Settings(), ModelsDir: s.Scanner.Root, Sources: src}
}

func (s *Server) info(w http.ResponseWriter, r *http.Request) {
	var names []string
	for _, x := range s.Sources {
		names = append(names, x.Name)
	}
	writeJSON(w, 200, map[string]any{
		"version": s.Version, "models_dir": s.Scanner.Root, "sources": names, "login": s.Token != "",
	})
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	files, projectors, err := s.Scanner.Scan()
	out := map[string]any{"files": files, "projectors": projectors, "sources": []models.SourceResult{}}
	if files == nil {
		out["files"] = []models.File{}
	}
	if projectors == nil {
		out["projectors"] = []models.File{}
	}
	if err != nil {
		out["error"] = err.Error()
	}
	if len(s.Sources) > 0 && r.URL.Query().Get("sources") != "0" {
		out["sources"] = models.Fetch(r.Context(), s.Client, s.Sources)
	}
	writeJSON(w, 200, out)
}

func (s *Server) flags(w http.ResponseWriter, r *http.Request) {
	var cats []string
	seen := map[string]bool{}
	for _, f := range command.Flags {
		if !seen[f.Category] {
			seen[f.Category] = true
			cats = append(cats, f.Category)
		}
	}
	writeJSON(w, 200, map[string]any{"flags": command.Flags, "categories": cats})
}

func (s *Server) saveProfile(w http.ResponseWriter, r *http.Request) {
	var p profile.Profile
	if err := readJSON(r, &p); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	p.ID = r.PathValue("id")
	saved, err := s.Store.Save(p)
	if err != nil {
		code := 400
		if errors.Is(err, profile.ErrNameTaken) {
			code = 409
		}
		writeErr(w, code, err.Error())
		return
	}
	writeJSON(w, 200, saved)
}

func (s *Server) deleteProfile(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.Delete(r.PathValue("id")); err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request) {
	var v profile.Settings
	if err := readJSON(r, &v); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := s.Store.SaveSettings(v); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, s.Store.Settings())
}

// Estimate is a rough memory need for a profile.
type Estimate struct {
	Weights  int64 `json:"weights"`
	KV       int64 `json:"kv"`
	Ctx      int   `json:"ctx"`
	CtxGuess bool  `json:"ctx_guess,omitempty"` // no -c: the model's trained context was used
	Total    int64 `json:"total"`
}

type previewOut struct {
	Command  string       `json:"command"`
	Swap     string       `json:"swap"`
	File     *models.File `json:"file,omitempty"`
	Estimate *Estimate    `json:"estimate,omitempty"`
	Warnings []string     `json:"warnings"`
}

// Preview renders a draft profile's command and checks it.
func (s *Server) preview(w http.ResponseWriter, r *http.Request) {
	var p profile.Profile
	if err := readJSON(r, &p); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	env := s.env()
	out := previewOut{Warnings: []string{}}
	out.Command = export.Command(p, env, 0).String(true, "  ")
	if res, err := export.Render("llama-swap", []profile.Profile{withName(p)}, env); err == nil {
		out.Swap = res.Text
	}
	if err := p.Validate(); err != nil && p.Name != "" {
		out.Warnings = append(out.Warnings, err.Error())
	}
	if f, ok := s.Scanner.Describe(p.Model); ok {
		out.File = &f
		out.Estimate = estimate(p, f)
	}
	out.Warnings = append(out.Warnings, checks(p, out.File)...)
	writeJSON(w, 200, out)
}

func withName(p profile.Profile) profile.Profile {
	if p.Name == "" {
		p.Name = "unnamed"
	}
	return p
}

func estimate(p profile.Profile, f models.File) *Estimate {
	e := &Estimate{Weights: f.Bytes}
	if v, ok := p.Arg("ctx-size"); ok {
		e.Ctx, _ = strconv.Atoi(v)
	}
	if e.Ctx <= 0 && f.Info.TrainCtx > 0 {
		e.Ctx, e.CtxGuess = f.Info.TrainCtx, true
	}
	k, _ := p.Arg("cache-type-k")
	v, _ := p.Arg("cache-type-v")
	e.KV = f.Info.KVBytes(e.Ctx, k, v)
	e.Total = e.Weights + e.KV
	return e
}

func checks(p profile.Profile, f *models.File) []string {
	var out []string
	if p.Model == "" && p.Source == "" {
		if _, hf := p.Arg("hf-repo"); !hf {
			out = append(out, "Pick a model file (or set --hf-repo): there is nothing to load yet.")
		}
	}
	if p.Model != "" && f == nil && p.Source == "" {
		out = append(out, "The model file isn't in the models folder here, so its size and shape are unknown. The exports still write the path.")
	}
	v, _ := p.Arg("cache-type-v")
	if v != "" && !strings.HasPrefix(v, "f") && !strings.HasPrefix(v, "bf") {
		if fa, ok := p.Arg("flash-attn"); !ok || fa == "off" || fa == "0" {
			out = append(out, "A quantized V cache needs flash attention: add -fa on.")
		}
	}
	if f != nil {
		if c, ok := p.Arg("ctx-size"); ok {
			if n, _ := strconv.Atoi(c); n > 0 && f.Info.TrainCtx > 0 && n > f.Info.TrainCtx {
				if _, rope := p.Arg("rope-scaling"); !rope {
					out = append(out, fmt.Sprintf("The context (%d) is longer than the model was trained for (%d). Add RoPE scaling or expect worse answers past %d.", n, f.Info.TrainCtx, f.Info.TrainCtx))
				}
			}
		}
		if len(f.Projectors) > 0 {
			if _, ok := p.Arg("mmproj"); !ok {
				out = append(out, "There is a vision projector next to this model. Set --mmproj to it if you want image input.")
			}
		}
		if f.Info.Experts > 0 {
			_, a := p.Arg("n-cpu-moe")
			_, b := p.Arg("cpu-moe")
			if !a && !b {
				out = append(out, fmt.Sprintf("This is a mixture-of-experts model (%d experts). If it doesn't fit in VRAM, --n-cpu-moe keeps experts in system RAM.", f.Info.Experts))
			}
		}
	}
	if _, ok := p.Arg("port"); ok {
		out = append(out, "--port is set. llama-swap and Argos need --port ${PORT}: their export writes that in place of yours.")
	}
	return out
}

type exportIn struct {
	Format   string            `json:"format"`
	IDs      []string          `json:"ids"`
	Profiles []profile.Profile `json:"profiles"` // a draft, unsaved
}

func (s *Server) export(w http.ResponseWriter, r *http.Request) {
	var in exportIn
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	ps := in.Profiles
	if len(in.IDs) > 0 {
		ps = nil
		for _, id := range in.IDs {
			p, ok := s.Store.Get(id)
			if !ok {
				writeErr(w, 404, "no profile with id "+id)
				return
			}
			ps = append(ps, p)
		}
	} else if ps == nil {
		ps = s.Store.List()
	}
	for i := range ps {
		ps[i] = withName(ps[i])
	}
	sort.SliceStable(ps, func(i, j int) bool { return ps[i].Name < ps[j].Name })
	res, err := export.Render(in.Format, ps, s.env())
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, res)
}

type importIn struct {
	Text string `json:"text"`
	Save bool   `json:"save"`
}

func (s *Server) importText(w http.ResponseWriter, r *http.Request) {
	var in importIn
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	ps, notes, err := export.Import(in.Text, s.env())
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if notes == nil {
		notes = []string{}
	}
	if in.Save {
		var saved []profile.Profile
		for _, p := range ps {
			p.ID = ""
			sp, err := s.Store.Save(p)
			if err != nil {
				notes = append(notes, fmt.Sprintf("%s not saved: %v", p.Name, err))
				continue
			}
			saved = append(saved, sp)
		}
		ps = saved
	}
	if ps == nil {
		ps = []profile.Profile{}
	}
	writeJSON(w, 200, map[string]any{"profiles": ps, "notes": notes})
}
