package node

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func fixture(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0700); err != nil {
		t.Fatal(err)
	}
}

func weights(t *testing.T, dir, name string) {
	t.Helper()
	for _, spec := range catalog {
		if spec.name == name {
			for _, src := range spec.sources {
				for _, file := range src.files {
					fixture(t, filepath.Join(dir, src.prefix, file), "{}")
				}
			}
			if spec.variant != "" {
				fixture(t, filepath.Join(dir, "config.json"), `{"tts_model_type":"`+spec.variant+`"}`)
			}
			return
		}
	}
	t.Fatal(name)
}

func inspect(t *testing.T, cfg Config, name string) ModelStatus {
	t.Helper()
	models, err := cfg.InspectModels()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range models {
		if m.Name == name {
			return m
		}
	}
	t.Fatal(name)
	return ModelStatus{}
}

func TestSharedModels(t *testing.T) {
	cfg := Config{Root: t.TempDir(), ModelRoot: t.TempDir()}
	base := inspect(t, cfg, "Base")
	if base.Dir != filepath.Join(cfg.ModelRoot, "Qwen/Qwen3-TTS-12Hz-1.7B-Base") || base.WeightProblem == "" || len(base.RuntimeMissing) != 1 {
		t.Fatal(base)
	}
	weights(t, base.Dir, "Base")
	fixture(t, filepath.Join(cfg.ModelRoot, "qwen3/Base/config.json"), "{}")
	if m := inspect(t, cfg, "Base"); m.WeightProblem != "" || m.Ready() || m.Dir != base.Dir {
		t.Fatal(m)
	}
	fixture(t, paths(cfg.Root, "Base").python, "stub")
	if !inspect(t, cfg, "Base").Ready() {
		t.Fatal("complete repository not detected")
	}
	external := filepath.Join(t.TempDir(), "我的语音")
	cfg.ModelDirs = map[string]string{"Base": external}
	if m := inspect(t, cfg, "Base"); m.Ready() || m.Dir != external {
		t.Fatalf("explicit path must not fall back: %v", m)
	}
	weights(t, external, "VoiceDesign")
	if inspect(t, cfg, "Base").Ready() {
		t.Fatal("wrong variant advertised")
	}
	weights(t, external, "Base")
	e, err := newEngine(cfg.Root, cfg)
	if err != nil || e.modelDirs["Base"] != external {
		t.Fatalf("engine override: %v, %v", e, err)
	}
	cfg.ModelRoot, cfg.ModelDirs = external, nil
	if !inspect(t, cfg, "Base").Ready() || inspect(t, cfg, "VoiceDesign").Ready() {
		t.Fatal("direct folder not identified by variant")
	}
	cfg.ModelRoot = t.TempDir()
	hub := filepath.Join(cfg.ModelRoot, "models--Qwen--Qwen3-TTS-12Hz-1.7B-Base")
	rev := strings.Repeat("a", 40)
	fixture(t, filepath.Join(hub, "refs/main"), rev+"\n")
	snapshot := filepath.Join(hub, "snapshots", rev)
	weights(t, snapshot, "Base")
	if got := inspect(t, cfg, "Base"); !got.Ready() || got.Dir != snapshot {
		t.Fatal(got)
	}
	t.Setenv("VQ_MODEL_BASE", external)
	if got := inspect(t, LocalConfig(), "Base"); got.Dir != external {
		t.Fatal(got)
	}
}

func TestExternalModels(t *testing.T) {
	root, models := t.TempDir(), filepath.Join(t.TempDir(), "语音 models")
	t.Setenv("VQ_ROOT", root)
	t.Setenv("VQ_MODELS", models)
	t.Setenv("VQ_SERVER", "https://scheduler.invalid")
	t.Setenv("VQ_WORKER_TOKEN", "test-only")
	t.Setenv("VQ_NODE", "test")
	t.Setenv("VQ_MOCK", "")
	// Check the actual arguments passed to both embedded adapter entrypoints
	// without installing Python, CUDA or model weights on the test host.
	const stub = `#!/bin/sh
set -eu
test -z "${VQ_WORKER_TOKEN:-}"
test "$5" = "$EXPECTED_ROOT"
test "$6" = "$EXPECTED_WEIGHTS"
echo 'TTS_RESULT {"ready":true}'
`
	fixture(t, paths(root, "Base").python, stub)
	base := filepath.Join(models, "qwen3", "Base")
	fixture(t, filepath.Join(base, "config.json"), "{}")
	if got := inspect(t, envConfig(), "Base"); !strings.Contains(got.WeightProblem, "model.safetensors") {
		t.Fatalf("missing checkpoint: %v", got)
	}
	weights(t, base, "Base")
	index := filepath.Join(models, "index-tts", "2.5")
	fixture(t, paths(root, "IndexTTS").python, stub)
	fixture(t, filepath.Join(root, "apps/index-tts/indextts/infer_v2_5.py"), "# stub")
	weights(t, index, "IndexTTS")
	w, err := envConfig().newWorker()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(w.claim.Models, []string{"Base", "IndexTTS"}) || w.engine.temp != filepath.Join(root, "cache", "tmp") {
		t.Fatalf("unexpected discovery or cache: %v, %s", w.claim, w.engine.temp)
	}
	if runtime.GOOS == "linux" {
		t.Setenv("EXPECTED_ROOT", root)
		for name, weights := range map[string]string{"Base": base, "IndexTTS": index} {
			t.Setenv("EXPECTED_WEIGHTS", weights)
			child, err := w.engine.launchChild(context.Background(), name)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			child.close()
		}
	}
	t.Setenv("VQ_MODELS", "")
	if _, err := envConfig().newWorker(); err == nil {
		t.Fatal("must not silently fall back to external weights")
	}
	weights(t, filepath.Join(root, "models/qwen3/Base"), "Base")
	if w, err := envConfig().newWorker(); err != nil || !slices.Equal(w.claim.Models, []string{"Base"}) {
		t.Fatalf("legacy directory: %v", err)
	}
}
