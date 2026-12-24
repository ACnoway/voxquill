package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Desktop settings are anchored at the executable, never the shortcut's cwd.
// Plaintext credentials and test/debug flags are not part of this format.
type settings struct {
	Server    string            `json:"server"`
	Node      string            `json:"node"`
	Root      string            `json:"root"`
	Models    string            `json:"models"`
	Endpoint  string            `json:"model_endpoint,omitempty"`
	ModelDirs map[string]string `json:"model_dirs,omitempty"`
	Protected []byte            `json:"token_dpapi,omitempty"`
}

func loadSettings(dir string) (settings, error) {
	b, err := os.ReadFile(filepath.Join(dir, "worker.json"))
	if errors.Is(err, os.ErrNotExist) {
		return settings{Root: ".", Node: "home-pc"}, nil
	}
	if err != nil {
		return settings{}, err
	}
	var s settings
	if err := json.Unmarshal(b, &s); err != nil {
		return settings{}, err
	}
	return s, nil
}

func resolve(dir, path string) (string, error) {
	if filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	if filepath.VolumeName(path) != "" || strings.HasPrefix(path, `\`) || strings.HasPrefix(path, "/") {
		return "", errors.New("请填写完整路径或相对程序目录的路径")
	}
	return filepath.Join(dir, path), nil
}

func (s settings) paths(dir string) (root, models string, err error) {
	root, err = resolve(dir, s.Root)
	if err != nil {
		return "", "", err
	}
	if s.Models == "" {
		return root, filepath.Join(root, "models"), nil
	}
	models, err = resolve(dir, s.Models)
	return root, models, err
}

func portable(dir, path string) string {
	if rel, err := filepath.Rel(dir, path); err == nil && filepath.IsLocal(rel) {
		return rel
	}
	return path
}

func (s settings) modelPaths(dir string) (map[string]string, error) {
	paths := make(map[string]string)
	for name, path := range s.ModelDirs {
		if path = strings.TrimSpace(path); path != "" {
			abs, err := resolve(dir, path)
			if err != nil {
				return nil, err
			}
			paths[name] = abs
		}
	}
	return paths, nil
}

func (s settings) save(dir string) error {
	root, models, err := s.paths(dir)
	if err != nil {
		return err
	}
	s.ModelDirs, err = s.modelPaths(dir)
	if err != nil {
		return err
	}
	for name, path := range s.ModelDirs {
		s.ModelDirs[name] = portable(dir, path)
	}
	s.Root = portable(dir, root)
	if s.Models != "" {
		s.Models = portable(dir, models)
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".worker-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(append(b, '\n'))
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(dir, "worker.json"))
}
