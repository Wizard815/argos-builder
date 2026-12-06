package profile

import (
	"errors"
	"testing"
)

func TestStore_SaveReloadAndNameClash(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.Save(Profile{Name: "qwen", Aliases: []string{"q"}, Model: "/models/q.gguf"})
	if err != nil || a.ID == "" {
		t.Fatalf("%v %+v", err, a)
	}
	if _, err := s.Save(Profile{Name: "q"}); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("an alias of another profile must be refused: %v", err)
	}
	if _, err := s.Save(Profile{Name: "has space"}); err == nil {
		t.Fatal("spaces in a model id must be refused")
	}
	if _, err := s.Save(Profile{ID: "nope", Name: "x"}); err == nil {
		t.Fatal("an unknown id must be refused, not created")
	}
	a.Description = "changed"
	if _, err := s.Save(a); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSettings(Settings{APIBase: "http://argos:8080/v1"}); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := s2.Get(a.ID)
	if !ok || got.Description != "changed" || len(s2.List()) != 1 {
		t.Fatalf("reload: %+v", s2.List())
	}
	if st := s2.Settings(); st.APIBase != "http://argos:8080/v1" || st.Program != "llama-server" {
		t.Fatalf("settings: %+v", st)
	}
	if err := s2.Delete(a.ID); err != nil || len(s2.List()) != 0 {
		t.Fatal("delete")
	}
}

func TestStore_SettingsRefuseNewlines(t *testing.T) {
	s, _ := Open(t.TempDir())
	if err := s.SaveSettings(Settings{APIKey: "a\nb: c"}); err == nil {
		t.Fatal("a newline could inject YAML into the exports")
	}
}
