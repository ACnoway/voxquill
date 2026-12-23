"""IndexTTS 2.5 model adapter. Private JSON-line pipe, no HTTP server."""
import json
import os
from pathlib import Path
import sys
import traceback

channel = sys.stdout
sys.stdout = sys.stderr
root = Path(sys.argv[2])
models = Path(sys.argv[3])
os.environ.update(MODELSCOPE_CACHE=str(root / 'cache/modelscope'),
                  MPLCONFIGDIR=str(root / 'cache/mpl'), NLTK_DATA=str(root / 'cache/nltk'))


def reply(**data):
    print('TTS_RESULT ' + json.dumps(data), file=channel, flush=True)


def load_index():
    import torch
    import indextts.infer_v2_5 as index
    if not torch.cuda.is_available():
        raise RuntimeError('CUDA unavailable')
    original = index.Wav2Vec2BertModel
    if os.name == 'nt':
        # safetensors 0.5 maps a private copy of the 2.3 GB F32 encoder on
        # Windows (commit-limit error 1455). Read only this known, local
        # single-file checkpoint by tensor, without a writable file mapping.
        import numpy as np
        from transformers.modeling_utils import no_init_weights

        class WindowsEncoder:
            @staticmethod
            def from_pretrained(directory, **kwargs):
                config = original.config_class.from_pretrained(directory, local_files_only=True)
                # Do not materialize a second 2.3 GB state dictionary on the
                # host. Initialize directly on the GPU and stream one tensor
                # at a time, checking names and shapes against this model.
                with no_init_weights(), torch.device('cuda:0'):
                    model = original(config)
                state = model.state_dict()
                checkpoint = Path(directory) / 'model.safetensors'
                with checkpoint.open('rb') as f:
                    size = int.from_bytes(f.read(8), 'little')
                    if not 0 < size <= 4 * 1024 * 1024:
                        raise ValueError('Invalid encoder header')
                    metadata = json.loads(f.read(size))
                    metadata.pop('__metadata__', None)
                    if metadata.keys() != state.keys():
                        raise ValueError('Unexpected Wav2Vec2Bert checkpoint keys')
                    offset = 0
                    for key in sorted(metadata, key=lambda k: metadata[k]['data_offsets'][0]):
                        item, target = metadata[key], state[key]
                        end = offset + 4 * target.numel()
                        if (item['data_offsets'] != [offset, end] or item['dtype'] != 'F32'
                                or item['shape'] != list(target.shape) or target.dtype != torch.float32):
                            raise ValueError('Unexpected Wav2Vec2Bert tensor: ' + key)
                        value = np.fromfile(f, dtype='<f4', count=target.numel())
                        target.copy_(torch.from_numpy(value).reshape(target.shape))
                        offset = end
                        del value
                    if f.read(1):
                        raise ValueError('Trailing encoder data')
                return model.eval()

        index.Wav2Vec2BertModel = WindowsEncoder
    try:
        return index.IndexTTS2(cfg_path=str(models / 'config.yaml'), model_dir=str(models),
                               device='cuda:0', use_bf16=True, use_cuda_kernel=False,
                               use_qwen_emo=False)
    finally:
        index.Wav2Vec2BertModel = original


try:
    tts = load_index()
    reply(ready=True)
except Exception as exc:
    traceback.print_exc()
    reply(error=str(exc), kind=type(exc).__name__)
    sys.exit(1)

for line in sys.stdin:
    try:
        job = json.loads(line)
        style = job['instructions'].strip()
        if style and tts.qwen_emo is None:
            from indextts.infer_v2_5 import QwenEmotion
            tts.qwen_emo = QwenEmotion(str(models / 'qwen0.6bemo4-merge'))
        tts.infer(spk_audio_prompt=job['ref'], text=job['text'], lang=job['lang'],
                  output_path=job['out'], emo_vector=job['vector'], use_emo_text=bool(style),
                  emo_text=style or None, duration_factor=job['duration'],
                  interval_silence=job['pause'], verbose=False)
        reply(ok=True)
    except Exception as exc:
        traceback.print_exc()
        reply(error=str(exc), kind=type(exc).__name__)
