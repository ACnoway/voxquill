package main

import (
	"strings"
	"testing"

	"github.com/ACnoway/voxquill/internal/node"
)

func TestReportSeparatesRuntimeFromWeights(t *testing.T) {
	missing := []string{"envs/qwen3/python.exe"}
	report, ready := modelReport([]node.ModelStatus{
		{Name: "Base", Dir: "shared/base", RuntimeMissing: missing},
		{Name: "CustomVoice", Dir: "shared/custom", RuntimeMissing: missing, WeightProblem: "missing tokenizer"},
		{Name: "IndexTTS", Dir: "shared/index"},
	})
	if ready != 1 || strings.Count(report, missing[0]) != 1 || !strings.Contains(report, "shared/base") || !strings.Contains(report, "missing tokenizer") {
		t.Fatal(report)
	}
}
