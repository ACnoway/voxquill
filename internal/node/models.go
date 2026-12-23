package node

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Only these repositories and files may be downloaded. Never use a remote
// filename, task field or model configuration as a destination path.
type source struct {
	repo, prefix string
	files        []string
}

type modelSpec struct {
	name, variant, legacy string
	sources               []source
}

func qwen(name, variant string) modelSpec {
	return modelSpec{name, variant, "qwen3/" + name, []source{{
		"Qwen/Qwen3-TTS-12Hz-1.7B-" + name, "", []string{
			"config.json", "model.safetensors", "generation_config.json", "merges.txt", "vocab.json",
			"preprocessor_config.json", "tokenizer_config.json", "speech_tokenizer/config.json",
			"speech_tokenizer/preprocessor_config.json", "speech_tokenizer/model.safetensors",
		},
	}}}
}

var catalog = []modelSpec{
	qwen("CustomVoice", "custom_voice"), qwen("VoiceDesign", "voice_design"), qwen("Base", "base"),
	{"IndexTTS", "", "index-tts/2.5", []source{
		{"IndexTeam/IndexTTS-2.5", "", []string{
			"config.yaml", "codec.pth", "s2mel.pth", "gpt.pth", "feat1.pt", "feat2.pt", "wav2vec2bert_stats.pt",
			"multilingual_zh_ja_yue_char_del.tiktoken", "qwen0.6bemo4-merge/model.safetensors",
			"qwen0.6bemo4-merge/config.json", "qwen0.6bemo4-merge/generation_config.json",
			"qwen0.6bemo4-merge/added_tokens.json", "qwen0.6bemo4-merge/chat_template.jinja",
			"qwen0.6bemo4-merge/merges.txt", "qwen0.6bemo4-merge/special_tokens_map.json",
			"qwen0.6bemo4-merge/tokenizer.json", "qwen0.6bemo4-merge/tokenizer_config.json", "qwen0.6bemo4-merge/vocab.json",
		}},
		{"nvidia/bigvgan_v2_22khz_80band_256x", "hf_cache/bigvgan", []string{"config.json", "bigvgan_generator.pt"}},
		{"funasr/campplus", "hf_cache", []string{"campplus_cn_common.bin"}},
		{"facebook/w2v-bert-2.0", "hf_cache/w2v-bert-2.0", []string{"config.json", "preprocessor_config.json", "model.safetensors"}},
	}},
}

// ModelStatus separates the local runtime from the shareable checkpoint.
// Dir is also the proposed download destination when no checkpoint exists.
type ModelStatus struct {
	Name, Repo, Dir string
	RuntimeMissing  []string
	WeightProblem   string
}

func (m ModelStatus) Ready() bool { return len(m.RuntimeMissing) == 0 && m.WeightProblem == "" }

func regular(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

func qwenType(dir string) (string, error) {
	f, err := os.Open(filepath.Join(dir, "config.json"))
	if err != nil {
		return "", err
	}
	defer f.Close()
	var cfg struct {
		Variant string `json:"tts_model_type"`
	}
	err = json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&cfg)
	return cfg.Variant, err
}

func (s modelSpec) check(dir string) string {
	if s.variant != "" {
		variant, err := qwenType(dir)
		if err != nil {
			return "缺少或无法读取 config.json"
		}
		if variant != "" && variant != s.variant {
			return "config.json 模型类型不符，应为 " + s.variant
		}
	}
	for _, src := range s.sources {
		for _, file := range src.files {
			rel := filepath.Join(src.prefix, file)
			if !regular(filepath.Join(dir, rel)) {
				return "缺少或无法访问 " + rel
			}
		}
	}
	return ""
}

// Prefer a complete install to a partial one, keeping the old layout first
// for existing nodes. An explicit override is exact, never a search root.
func (s modelSpec) locate(base, override string) string {
	if override != "" {
		return override
	}
	repo := s.sources[0].repo
	standard := filepath.Join(base, repo)
	dirs := []string{filepath.Join(base, s.legacy), standard, filepath.Join(base, filepath.Base(repo)), filepath.Join(base, s.name)}
	if s.variant == "" {
		if regular(filepath.Join(base, "config.yaml")) && regular(filepath.Join(base, "gpt.pth")) {
			dirs = append(dirs, base)
		}
	} else if v, err := qwenType(base); err == nil && v == s.variant {
		dirs = append(dirs, base)
	}
	partial := ""
	for _, dir := range dirs {
		if s.check(dir) == "" {
			return dir
		}
		if partial == "" && regular(filepath.Join(dir, s.sources[0].files[0])) {
			partial = dir
		}
	}
	// Read Hugging Face's main snapshot in place. Do not fill a partial
	// managed cache with files from another revision.
	hub := filepath.Join(base, "models--"+strings.ReplaceAll(repo, "/", "--"))
	if ref, err := os.ReadFile(filepath.Join(hub, "refs", "main")); err == nil {
		if rev := strings.TrimSpace(string(ref)); revisionPattern.MatchString(rev) {
			dir := filepath.Join(hub, "snapshots", rev)
			if s.check(dir) == "" {
				return dir
			}
		}
	}
	if partial != "" {
		return partial
	}
	return standard
}

// InspectModels is offline and never starts Python. The engine freezes these
// same resolved directories for the lifetime of the worker session.
func (cfg Config) InspectModels() ([]ModelStatus, error) {
	root, err := filepath.Abs(cfg.Root)
	if err != nil {
		return nil, fmt.Errorf("invalid VQ_ROOT: %w", err)
	}
	base := filepath.Join(root, "models")
	if cfg.ModelRoot != "" {
		base, err = filepath.Abs(cfg.ModelRoot)
		if err != nil {
			return nil, fmt.Errorf("invalid VQ_MODELS: %w", err)
		}
	}
	var result []ModelStatus
	for _, s := range catalog {
		override := cfg.ModelDirs[s.name]
		if override != "" {
			override, err = filepath.Abs(override)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", s.name, err)
			}
		}
		dir := s.locate(base, override)
		m := ModelStatus{Name: s.name, Repo: s.sources[0].repo, Dir: dir, WeightProblem: s.check(dir)}
		p := paths(root, s.name)
		if !regular(p.python) {
			m.RuntimeMissing = append(m.RuntimeMissing, p.python)
		}
		if s.name == "IndexTTS" {
			if file := filepath.Join(p.cwd, "indextts", "infer_v2_5.py"); !regular(file) {
				m.RuntimeMissing = append(m.RuntimeMissing, file)
			}
		}
		result = append(result, m)
	}
	return result, nil
}
