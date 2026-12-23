# Demo recordings

`record.js` drives Chromium through one demo case on the hosted pair (or any pair) and records a silent 1280x720
video, with a small caption at each step and a `caseN.marks.json` of when each caption appeared. `voiceover.py`
adds a synthetic narration at those moments and writes `caseN.mp4`.

```bash
node scripts/video/record.js 1 out        # also 2 and 3; case 2 needs MANIVARD_OPERATOR_TOKEN
python3 -m venv .venv && .venv/bin/pip install kokoro-onnx soundfile
.venv/bin/python scripts/video/voiceover.py out ./tts-models   # needs ffmpeg
```

`fit.py` is the same narration with the waiting cut out: after each caption it keeps only as much of the recording as the
narration for that step needs (at least 2.5 s), so the video's length follows the speech. On Dec 23 it cut the three takes
from 3 min 55 s to 2 min 9 s (`python3 scripts/video/fit.py out trimmed ./tts-models`).

The on-chain steps use the Stellar CLI and the same keys as `scripts/demo-*.sh` (`mv-sender`, `mv-admin`,
`mv-trap-issuer`), from the `stellar keys` store. The recorder places real orders on whatever pair it points at, so
each run adds orders and deposits there.

The narration is generated locally with [Kokoro](https://github.com/thewh1teagle/kokoro-onnx) (`kokoro-onnx`, MIT;
model `kokoro-v1.0.onnx` and `voices-v1.0.bin`, Apache-2.0, from its `model-files-v1.0` release). The voice is
synthetic; say so wherever the video is published.

Limits: it records the browser only, so there is no terminal, wallet extension or explorer in it (the sandbox it was
made in cannot reach the explorer). A send from a browser wallet has to be filmed by hand.
