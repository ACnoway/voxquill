package node

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/ACnoway/voxquill/internal/wav"
)

// Only fixed descriptions enter the local UI. Python exceptions can include
// private text, filenames, or whole argument lists. Never echo them here.
type adapterProblem string

func (p adapterProblem) Error() string { return string(p) }
func (p adapterProblem) Unwrap() error { return badReply }

const lowMemory adapterProblem = "系统内存或提交额度不足，请关闭占用内存的程序并检查分页文件"

func adapterError(kind, message string) error {
	message = strings.ToLower(message)
	contains := func(s string) bool { return strings.Contains(message, s) }
	switch {
	case contains("cuda out of memory"), contains("cuda error: out of memory"), contains("cublas_status_alloc_failed"):
		return adapterProblem("显存不足，请关闭其他 GPU 任务或缩短文本分段")
	case contains("winerror 1455"), contains("os error 1455"), contains("paging file"), contains("页面文件太小"), contains("defaultcpuallocator"), kind == "MemoryError":
		return lowMemory
	case contains("cuda unavailable"), contains("no nvidia driver"), contains("not compiled with cuda"):
		return adapterProblem("CUDA 不可用，请检查显卡驱动和 PyTorch CUDA 版本")
	case contains("cuda error"), contains("device-side assert"), contains("cudnn_status"):
		return adapterProblem("CUDA 运算失败，请检查驱动和显卡状态")
	case kind == "ModuleNotFoundError", kind == "ImportError", contains("dll load failed"), contains("winerror 126"):
		return adapterProblem("Python 依赖或动态库加载失败，请检查所选运行环境")
	case kind == "SafetensorError", kind == "FileNotFoundError", contains("error while deserializing header"):
		return adapterProblem("文件缺失或权重读取失败，请检查模型目录和文件完整性")
	case contains("unsupported speaker"), contains("unsupported language"):
		return adapterProblem("当前模型不支持所选音色或语言")
	case kind == "PermissionError", contains("no space left"), contains("disk full"):
		return adapterProblem("文件访问失败，请检查目录权限和剩余磁盘空间")
	case kind == "ValueError", kind == "TypeError", kind == "RuntimeError", kind == "OSError", kind == "KeyError", kind == "AttributeError":
		return adapterProblem("Python " + kind + "，可用 VQ_DEBUG=1 在本机查看堆栈")
	default:
		return badReply
	}
}

// Error is deliberately the scheduler-safe wire message. Only after reporting
// the failure does process format the more specific local diagnostic.
type synthesisFailure struct{ reason string }

func (s synthesisFailure) Error() string { return "speech synthesis failed" }

func synthesisReason(err error) string {
	var problem adapterProblem
	var fileErr *os.PathError
	switch {
	case errors.As(err, &problem):
		return problem.Error()
	case errors.Is(err, errNativeLoad):
		return "模型加载进程异常退出 (0xC0000005)，重试仍失败"
	case errors.Is(err, context.DeadlineExceeded):
		return "模型响应超时（10 分钟）"
	case errors.Is(err, wav.ErrInvalid):
		return "模型输出的 WAV 为空、无效或超出限制"
	case errors.As(err, &fileErr):
		return "无法启动 Python 或读写临时文件，请检查运行目录、权限和磁盘空间"
	case errors.Is(err, badReply):
		return "模型进程异常退出或响应无效，可用 VQ_DEBUG=1 在本机排查"
	default:
		return "请检查合成参数和输出长度，可用 VQ_DEBUG=1 在本机排查"
	}
}

func (s synthesisFailure) local(model, stage string) error {
	name := "模型"
	for _, spec := range catalog {
		if spec.name == model {
			name = model
			break
		}
	}
	phase := "检查参数"
	switch stage {
	case "loading":
		phase = "加载模型"
	case "preparing voice":
		phase = "处理参考音频"
	default:
		if segment, ok := strings.CutPrefix(stage, "synthesizing "); ok {
			phase = "合成 " + segment
		}
	}
	return fmt.Errorf("%s · %s：%s", name, phase, s.reason)
}
