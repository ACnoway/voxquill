package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/ACnoway/voxquill/internal/node"
)

func (s settings) localConfig(dir string) (node.Config, error) {
	root, models, err := s.paths(dir)
	if err != nil {
		return node.Config{}, err
	}
	paths, err := s.modelPaths(dir)
	return node.Config{Root: root, ModelRoot: models, ModelDirs: paths}, err
}

func modelReport(models []node.ModelStatus) (string, int) {
	var lines, missing []string
	seen := make(map[string]bool)
	ready := 0
	for _, m := range models {
		for _, path := range m.RuntimeMissing {
			if !seen[path] {
				missing = append(missing, path)
				seen[path] = true
			}
		}
		if m.Ready() {
			ready++
		}
		status := "权重已找到"
		if m.WeightProblem != "" {
			status = m.WeightProblem
		}
		if len(m.RuntimeMissing) != 0 {
			status += " · 环境缺失"
		}
		lines = append(lines, m.Name+" · "+status+"\n"+m.Dir)
	}
	runtime := "运行环境 · 已找到 Python 和 IndexTTS 源码"
	if len(missing) != 0 {
		runtime = "运行环境 · 缺少或无法访问：\n" + strings.Join(missing, "\n") + "\n请选含 envs、apps 的运行目录。下载权重不会安装运行环境。"
	}
	return fmt.Sprintf("可用 %d / %d · 只需一种，未测试 CUDA 或依赖\n\n%s\n\n%s", ready, len(models), runtime, strings.Join(lines, "\n\n")), ready
}

func progressText(p node.DownloadProgress) string {
	return fmt.Sprintf("%.1f / %.1f MiB   %s", float64(p.Done)/(1<<20), float64(p.Total)/(1<<20), p.File)
}

func modelCommand(ctx context.Context, args []string) error {
	models, err := node.LocalConfig().InspectModels()
	if err != nil {
		return err
	}
	if len(args) == 1 && args[0] == "--check-models" {
		report, _ := modelReport(models)
		fmt.Println(report)
		return nil
	}
	if len(args) == 2 && args[0] == "--download" {
		for _, m := range models {
			if strings.EqualFold(m.Name, args[1]) {
				endpoint, err := node.ModelEndpoint(os.Getenv("HF_ENDPOINT"))
				if err != nil {
					return err
				}
				fmt.Printf("%s/%s → %s\n", endpoint, m.Repo, m.Dir)
				err = m.Download(ctx, endpoint, func(p node.DownloadProgress) { fmt.Printf("\r%-90s", progressText(p)) })
				fmt.Println()
				return err
			}
		}
	}
	return errors.New("usage: --check-models | --download Base|CustomVoice|VoiceDesign|IndexTTS")
}
