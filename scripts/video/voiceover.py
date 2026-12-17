"""Adds an AI voiceover to the case recordings made by record.js.

    python voiceover.py <dir containing caseN.webm and caseN.marks.json> [model dir]

Each narration line below is spoken when the first on-screen caption that matches its pattern appears; a line waits
for the previous one to finish. The voice is generated locally by Kokoro (kokoro-onnx, model kokoro-v1.0.onnx and
voices-v1.0.bin from https://github.com/thewh1teagle/kokoro-onnx/releases/tag/model-files-v1.0), no cloud service.
Needs ffmpeg. Output: caseN.mp4 next to the input. A video made this way has a synthetic voice and should say so.
"""
import json, re, subprocess, sys
from pathlib import Path
import numpy as np
import soundfile as sf
from kokoro_onnx import Kokoro

VOICE = "af_heart"

NARRATION = {
    1: [
        (r"^Signing in", "This is Kettle and Kiln, a demo marketplace with its own database. It uses Manivard only to take payments."),
        (r"^Checkout", "At checkout, the shop asks Manivard for a payment address. That address belongs to this one order."),
        (r"^Its own deposit address", "The address is a muxed contract address. One contract holds the funds, and this address is that contract plus an id, so the sender needs no memo."),
        (r"^Paying it", "Now I pay it from a testnet account."),
        (r"is paid: Manivard told", "Manivard read the transfer, checked the asset, credited it once, and sent the shop a signed webhook. The order is paid."),
        (r"^In the console", "In the operator console, the deposit shows its decision record, with the policy version and the evidence, and its journal lines."),
    ],
    2: [
        (r"^An order that will be paid", "Case two. This order will be paid with an asset whose issuer is able to claw it back after the fact."),
        (r"^Paying with TRAP", "I pay with that asset."),
        (r"^Umbra quarantined", "Umbra quarantines it. The shop shows the order as under review, not paid."),
        (r"^The decision record", "The decision record stores why: the policy and its version, the evidence, and the reason, that the issuer can claw back."),
        (r"^The operator refunds", "The operator refunds it on chain, with the contract admin key."),
        (r"^Recorded in Manivard", "Manivard checks that transaction against the contract's own events before it records the refund."),
        (r"^The shop shows order", "The shop shows the order as refunded."),
    ],
    3: [
        (r"endpoint is switched off", "Case three. The shop's webhook endpoint is switched off, so it answers with an error."),
        (r"^Paying while", "A payment arrives while the shop cannot be told."),
        (r"^Manivard credited it", "Manivard still credits the deposit. A webhook failure never reverses a credit."),
        (r"^The delivery gave up", "After its retries, the delivery gives up, and Manivard opens a reconciliation task."),
        (r"^Meanwhile", "The shop, meanwhile, still shows the order as unpaid."),
        (r"^The endpoint is back", "When the endpoint comes back, reconciliation re-drives the delivery."),
        (r"paid after recovery", "The order is paid."),
        (r"^The task closed", "And the task closes."),
    ],
}


def main():
    d = Path(sys.argv[1])
    models = Path(sys.argv[2]) if len(sys.argv) > 2 else Path("tts-models")
    k = Kokoro(str(models / "kokoro-v1.0.onnx"), str(models / "voices-v1.0.bin"))
    for n, lines in NARRATION.items():
        video, marks_f = d / f"case{n}.webm", d / f"case{n}.marks.json"
        if not video.exists() or not marks_f.exists():
            print(f"case {n}: no recording, skipped"); continue
        marks = json.loads(marks_f.read_text())
        vdur = float(subprocess.check_output(["ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", str(video)]))
        placed, cursor, sr = [], 0.0, 24000
        for pat, text in lines:
            m = next((x for x in marks if re.search(pat, x["text"])), None)
            if not m:
                print(f"case {n}: no caption matches {pat!r}, line skipped"); continue
            audio, sr = k.create(text, voice=VOICE, speed=1.0, lang="en-us")
            start = max(m["t"] + 0.3, cursor + 0.4)
            placed.append((start, audio)); cursor = start + len(audio) / sr
        total = max(cursor + 1.0, vdur)
        track = np.zeros(int(total * sr), dtype=np.float32)
        for start, audio in placed:
            i = int(start * sr); track[i:i + len(audio)] += audio.astype(np.float32)
        wav = d / f"case{n}.voice.wav"; sf.write(wav, track, sr)
        pad = max(0.0, total - vdur)
        out = d / f"case{n}.mp4"
        vf = f"tpad=stop_mode=clone:stop_duration={pad:.2f},format=yuv420p" if pad > 0.05 else "format=yuv420p"
        subprocess.check_call(["ffmpeg", "-v", "error", "-y", "-i", str(video), "-i", str(wav), "-vf", vf,
                               "-c:v", "libx264", "-crf", "20", "-c:a", "aac", "-b:a", "128k", "-t", f"{total:.2f}", str(out)])
        print(f"case {n}: {out} ({total:.0f} s, narration {cursor:.0f} s, video {vdur:.0f} s)")


if __name__ == "__main__":
    main()
