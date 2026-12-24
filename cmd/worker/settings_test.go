package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPortableSettings(t *testing.T) {
	dir := t.TempDir()
	s, err := loadSettings(dir)
	if err != nil || s.Node != "home-pc" {
		t.Fatalf("first launch: %v, %v", s, err)
	}
	root, models, err := s.paths(dir)
	if err != nil || root != dir || models != filepath.Join(dir, "models") {
		t.Fatalf("defaults: %s, %s, %v", root, models, err)
	}
	s.Endpoint = "https://mirror.example/hf"
	s.Root = filepath.Join(dir, "本地环境")
	s.Models = filepath.Join(dir, "my models")
	if err := s.save(dir); err != nil {
		t.Fatal(err)
	}
	s, err = loadSettings(dir)
	if err != nil || s.Root != "本地环境" || s.Models != "my models" || s.Endpoint != "https://mirror.example/hf" {
		t.Fatalf("portable save: %v, %v", s, err)
	}
	moved := t.TempDir()
	root, models, err = s.paths(moved)
	if err != nil || root != filepath.Join(moved, s.Root) || models != filepath.Join(moved, s.Models) {
		t.Fatalf("relocated: %s, %s, %v", root, models, err)
	}
	external := t.TempDir()
	s.Models = external
	if err := s.save(dir); err != nil {
		t.Fatal(err)
	}
	if got, err := loadSettings(dir); err != nil || got.Models != external {
		t.Fatalf("external weights: %v, %v", got, err)
	}
}

func TestPortableOverrides(t *testing.T) {
	dir, external := t.TempDir(), t.TempDir()
	s := settings{ModelDirs: map[string]string{"Base": filepath.Join(dir, "我的模型"), "CustomVoice": external, "IndexTTS": " "}}
	if err := s.save(dir); err != nil {
		t.Fatal(err)
	}
	got, err := loadSettings(dir)
	if err != nil || len(got.ModelDirs) != 2 || got.ModelDirs["Base"] != "我的模型" || got.ModelDirs["CustomVoice"] != external {
		t.Fatalf("portable paths: %v, %v", got, err)
	}
	moved := t.TempDir()
	cfg, err := got.localConfig(moved)
	if err != nil || cfg.ModelDirs["Base"] != filepath.Join(moved, "我的模型") || cfg.ModelDirs["CustomVoice"] != external {
		t.Fatalf("relocation: %v, %v", cfg.ModelDirs, err)
	}
}

func TestBrokenSettingsDoNotReset(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "worker.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSettings(dir); err == nil {
		t.Fatal("invalid configuration was silently accepted")
	}
}
