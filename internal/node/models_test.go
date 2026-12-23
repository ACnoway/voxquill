package node

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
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
	if got := CheckModels(root, models)["Base"]; got != filepath.Join(base, "model.safetensors") {
		t.Fatalf("missing checkpoint: %q", got)
	}
	fixture(t, filepath.Join(base, "model.safetensors"), "")
	index := filepath.Join(models, "index-tts", "2.5")
	fixture(t, paths(root, "IndexTTS").python, stub)
	fixture(t, filepath.Join(root, "apps", "index-tts", "placeholder"), "")
	for _, file := range []string{"config.yaml", "codec.pth", "s2mel.pth", "gpt.pth", "qwen0.6bemo4-merge/model.safetensors", "hf_cache/bigvgan/bigvgan_generator.pt", "hf_cache/campplus_cn_common.bin", "hf_cache/w2v-bert-2.0/model.safetensors"} {
		fixture(t, filepath.Join(index, file), "")
	}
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
	for _, file := range []string{"config.json", "model.safetensors"} {
		fixture(t, filepath.Join(root, "models", "qwen3", "Base", file), "")
	}
	if w, err := envConfig().newWorker(); err != nil || !slices.Equal(w.claim.Models, []string{"Base"}) {
		t.Fatalf("legacy directory: %v", err)
	}
}
