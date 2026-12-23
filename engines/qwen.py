"""Qwen3-TTS model adapter. The Go parent supplies all local file paths."""
import json
from pathlib import Path
import sys
import traceback

channel = sys.stdout
sys.stdout = sys.stderr
model_name = sys.argv[1]
folder = Path(sys.argv[2]) / 'models/qwen3' / model_name


def reply(**data):
    print('TTS_RESULT ' + json.dumps(data), file=channel, flush=True)


try:
    import torch
    import soundfile as sf
    from qwen_tts import Qwen3TTSModel
    if not torch.cuda.is_available():
        raise RuntimeError('CUDA unavailable')
    # Avoid mapping the entire checkpoint into Windows commit space. The
    # installed safetensors 0.8 reader supports bounded pread for BF16 slices.
    from functools import partial
    from inspect import signature
    import transformers.modeling_utils as loader
    reader = loader.safe_open
    if sys.platform == 'win32' and 'backend' in signature(reader).parameters:
        loader.safe_open = partial(reader, backend='pread')
    try:
        model = Qwen3TTSModel.from_pretrained(str(folder), device_map='cuda:0',
                                             dtype=torch.bfloat16, attn_implementation='sdpa',
                                             local_files_only=True)
    finally:
        loader.safe_open = reader
    reply(ready=True)
except Exception as exc:
    traceback.print_exc()
    reply(error=str(exc))
    sys.exit(1)

with torch.inference_mode():
    prompt = None
    for line in sys.stdin:
        try:
            job = json.loads(line)
            if 'prepare' in job:
                text = job['transcript'].strip()
                prompt = model.create_voice_clone_prompt(
                    ref_audio=sf.read(job['prepare'], dtype='float32'),
                    ref_text=text or None, x_vector_only_mode=not text)
            else:
                opts = dict(text=job['text'], language=job['lang'])
                if model_name == 'CustomVoice':
                    waves, sr = model.generate_custom_voice(
                        **opts, speaker=job['voice'], instruct=job['instructions'] or None)
                elif model_name == 'VoiceDesign':
                    waves, sr = model.generate_voice_design(**opts, instruct=job['instructions'])
                else:
                    waves, sr = model.generate_voice_clone(**opts, voice_clone_prompt=prompt)
                sf.write(job['out'], waves[0], sr, subtype='FLOAT')
            reply(ok=True)
        except Exception as exc:
            traceback.print_exc()
            reply(error=str(exc) or type(exc).__name__)
