// Command argos-builder serves the profile builder: it lists the models it
// can see, lets you build a launch profile for each, and writes them out for
// llama-swap, Argos, llama-server, LiteLLM, Open WebUI, Ollama or compose.
//
// Settings come from the environment:
//
//	AB_ADDR        listen address (default :8082)
//	AB_MODELS_DIR  models folder to scan (default /models)
//	AB_DATA        where profiles and settings are kept (default /data)
//	AB_SOURCES     OpenAI-compatible servers to list, name=url,… (optional)
//	AB_SOURCE_<NAME>_KEY  API key for one source (optional)
//	AB_TOKEN       a token the page asks for (optional; leave empty on a trusted LAN)
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Wizard815/argos-builder/internal/models"
	"github.com/Wizard815/argos-builder/internal/profile"
	"github.com/Wizard815/argos-builder/internal/web"
)

var version = "dev"

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func main() {
	store, err := profile.Open(env("AB_DATA", "/data"))
	if err != nil {
		log.Fatalf("data folder: %v", err)
	}
	sources, err := models.ParseSources(os.Getenv("AB_SOURCES"), func(name string) string {
		key := "AB_SOURCE_" + strings.ToUpper(strings.NewReplacer("-", "_", ".", "_").Replace(name)) + "_KEY"
		return os.Getenv(key)
	})
	if err != nil {
		log.Fatalf("AB_SOURCES: %v", err)
	}
	modelsDir := env("AB_MODELS_DIR", "/models")
	if _, err := os.Stat(modelsDir); err != nil {
		log.Printf("models folder %s: %v (the Models list will be empty)", modelsDir, err)
	}
	s := &web.Server{
		Store:   store,
		Scanner: &models.Scanner{Root: modelsDir},
		Sources: sources,
		Token:   os.Getenv("AB_TOKEN"),
		Version: version,
		Client:  &http.Client{Timeout: 8 * time.Second},
	}
	srv := &http.Server{
		Addr:              env("AB_ADDR", ":8082"),
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shut)
	}()
	log.Printf("argos-builder %s on %s, models in %s, %d source(s)", version, srv.Addr, modelsDir, len(sources))
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
