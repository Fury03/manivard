"""Shortens the case recordings so the narration, not the waiting, sets the length.

    python fit.py <dir with caseN.webm and caseN.marks.json> <out dir> [model dir]

record.js writes a caption mark whenever something new is on screen. This keeps, after each mark, only as much of the
recording as the narration for that mark needs (at least MIN_SHOW seconds so a caption can be read) and drops the rest of
the wait, then adds the same Kokoro voiceover as voiceover.py (same lines) at the new times. Nothing is cut from the
middle of a caption's first seconds, so each step is still shown. Output: caseN.mp4 in the out dir. The voice is
synthetic and should be named as such wherever the video is published. Needs ffmpeg.
"""
import json, re, subprocess, sys
from pathlib import Path
import numpy as np
import soundfile as sf
from kokoro_onnx import Kokoro
from voiceover import NARRATION, VOICE

MIN_SHOW = 2.5   # seconds a step stays on screen at least
LEAD = 0.3       # narration starts this long after its caption appears
TAIL = 0.6       # pause after a line before the next step is shown


def duration(p):
    return float(subprocess.check_output(["ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", str(p)]))


def main():
    src, out = Path(sys.argv[1]), Path(sys.argv[2])
    models = Path(sys.argv[3]) if len(sys.argv) > 3 else Path("tts-models")
    out.mkdir(parents=True, exist_ok=True)
    k = Kokoro(str(models / "kokoro-v1.0.onnx"), str(models / "voices-v1.0.bin"))
    for n, lines in NARRATION.items():
        video, marks_f = src / f"case{n}.webm", src / f"case{n}.marks.json"
        if not video.exists() or not marks_f.exists():
            print(f"case {n}: no recording, skipped"); continue
        marks = json.loads(marks_f.read_text())
        vdur, sr = duration(video), 24000
        # The audio for each mark, if a line matches it.
        audio = {}
        for pat, text in lines:
            i = next((j for j, m in enumerate(marks) if re.search(pat, m["text"])), None)
            if i is not None:
                a, sr = k.create(text, voice=VOICE, speed=1.0, lang="en-us")
                audio[i] = a.astype(np.float32)
        segs, clock, placed = [], 0.0, []
        for i, m in enumerate(marks):
            start = 0.0 if i == 0 else m["t"]
            end = marks[i + 1]["t"] if i + 1 < len(marks) else vdur
            need = MIN_SHOW
            if i in audio:
                need = max(need, LEAD + len(audio[i]) / sr + TAIL)
            keep = min(end - start, need)
            segs.append((start, start + keep))
            if i in audio:
                placed.append((clock + (m["t"] - start) + LEAD, audio[i]))
            clock += keep
        total = clock
        # A line that outlasts its segment would run into the next step; push later lines after it.
        cursor, shifted = 0.0, []
        for at, a in placed:
            at = max(at, cursor + 0.2); shifted.append((at, a)); cursor = at + len(a) / sr
        total = max(total, cursor + 0.8)
        track = np.zeros(int(total * sr), dtype=np.float32)
        for at, a in shifted:
            i0 = int(at * sr); track[i0:i0 + len(a)] += a
        wav = out / f"case{n}.voice.wav"; sf.write(wav, track, sr)
        parts = "".join(f"[0:v]trim=start={a:.3f}:end={b:.3f},setpts=PTS-STARTPTS[v{j}];" for j, (a, b) in enumerate(segs))
        cat = "".join(f"[v{j}]" for j in range(len(segs))) + f"concat=n={len(segs)}:v=1:a=0,tpad=stop_mode=clone:stop_duration={max(0.0, total - clock):.2f},format=yuv420p[v]"
        mp4 = out / f"case{n}.mp4"
        subprocess.check_call(["ffmpeg", "-v", "error", "-y", "-i", str(video), "-i", str(wav), "-filter_complex", parts + cat,
                               "-map", "[v]", "-map", "1:a", "-c:v", "libx264", "-crf", "20", "-c:a", "aac", "-b:a", "128k", "-t", f"{total:.2f}", str(mp4)])
        print(f"case {n}: {mp4} ({total:.0f} s, from {vdur:.0f} s)")


if __name__ == "__main__":
    main()
