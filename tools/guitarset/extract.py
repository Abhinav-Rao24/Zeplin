#!/usr/bin/env python3
"""Cache GuitarSet features exactly as the browser worklet computes them.

The point of this script is fidelity, not novelty: the evaluation is only fair if
the baseline and the trained model see the same numbers the shipped detector
sees. So every step below mirrors frontend/public/worklet/guitar-dsp-processor.js:

  - 2048-sample Hann-windowed FFT, hop 512, at 48 kHz
  - chroma folded from 70 Hz to 1400 Hz, energy accumulation (m*m), a local noise
    floor at 0.6x the band mean, and L2 normalisation
  - the three gates' inputs kept alongside: RMS in dBFS, spectral centroid,
    harmonic ratio (top-3 chroma bins over the total)

Output: one .npz per excerpt with frames (F x 12), rms_dbfs, centroid_hz,
harmonic_ratio, and the frame times in seconds.
"""
import argparse
import json
import os
import sys
import wave

import numpy as np
from scipy.signal import resample_poly

SR = 48000
FFT = 2048
HOP = 512
MIN_HZ = 70.0
MAX_HZ = 1400.0
F_C0 = 16.3516


def read_wav_mono(path):
    with wave.open(path, "rb") as w:
        n = w.getnframes()
        ch = w.getnchannels()
        sw = w.getsampwidth()
        sr = w.getframerate()
        raw = w.readframes(n)
    if sw != 2:
        raise ValueError(f"{path}: expected 16-bit PCM, got {sw*8}-bit")
    data = np.frombuffer(raw, dtype="<i2").astype(np.float32) / 32768.0
    if ch > 1:
        data = data.reshape(-1, ch).mean(axis=1)
    if sr != SR:
        from math import gcd
        g = gcd(SR, sr)
        data = resample_poly(data, SR // g, sr // g).astype(np.float32)
    return data


def frames(signal):
    n = 1 + max(0, (len(signal) - FFT) // HOP)
    idx = np.arange(FFT)[None, :] + HOP * np.arange(n)[:, None]
    return signal[idx]


def analyse(signal, variant="worklet"):
    fr = frames(signal)
    win = 0.5 * (1 - np.cos(2 * np.pi * np.arange(FFT) / (FFT - 1)))
    mag = np.abs(np.fft.rfft(fr * win, n=FFT, axis=1)).astype(np.float32)

    # RMS in dBFS (worklet Gate 1)
    rms = np.sqrt((fr.astype(np.float64) ** 2).mean(axis=1))
    rms_dbfs = 20 * np.log10(np.maximum(rms, 1e-7))

    # Spectral centroid (worklet Gate 2)
    freqs = np.fft.rfftfreq(FFT, 1.0 / SR).astype(np.float32)
    denom = mag.sum(axis=1) + 1e-9
    centroid = (mag * freqs).sum(axis=1) / denom

    if variant == "log":
        # A conventional log-compressed chroma, for one purpose only: measuring
        # how much of the template matcher's weakness is the front end rather
        # than the model. Wider band, no noise floor, log compression.
        bh = SR / FFT
        lo2 = int(np.ceil(65.0 / bh))
        hi2 = int(np.floor(2000.0 / bh))
        band2 = np.log1p(1000.0 * mag[:, lo2:hi2])
        hz2 = np.arange(lo2, hi2) * bh
        pc2 = np.round(12 * np.log2(hz2 / F_C0)).astype(int) % 12
        chroma2 = np.zeros((mag.shape[0], 12), dtype=np.float32)
        for c in range(12):
            chroma2[:, c] = band2[:, pc2 == c].sum(axis=1)
        n2 = np.linalg.norm(chroma2, axis=1, keepdims=True)
        chroma2 = np.divide(chroma2, n2, out=np.zeros_like(chroma2), where=n2 > 1e-10)
        part2 = np.sort(chroma2, axis=1)[:, ::-1]
        tot2 = part2.sum(axis=1)
        return {
            "chroma": chroma2,
            "rms_dbfs": rms_dbfs.astype(np.float32),
            "centroid_hz": centroid.astype(np.float32),
            "harmonic_ratio": np.where(tot2 > 1e-6, part2[:, :3].sum(axis=1) / np.maximum(tot2, 1e-9), 0.0).astype(np.float32),
            "times": ((np.arange(chroma2.shape[0]) * HOP) / SR).astype(np.float32),
        }

    # Chroma (worklet computeChroma)
    bin_hz = SR / FFT
    lo = int(np.ceil(MIN_HZ / bin_hz))
    hi = int(np.floor(MAX_HZ / bin_hz))
    band = mag[:, lo:hi]
    floor = band.mean(axis=1, keepdims=True) * 0.6
    bin_hz_idx = np.arange(lo, hi)
    hz = bin_hz_idx * bin_hz
    pc = np.round(12 * np.log2(hz / F_C0)).astype(int) % 12

    chroma = np.zeros((mag.shape[0], 12), dtype=np.float32)
    energy = np.where(band >= floor, band * band, 0.0).astype(np.float32)
    for c in range(12):
        chroma[:, c] = energy[:, pc == c].sum(axis=1)
    norm = np.linalg.norm(chroma, axis=1, keepdims=True)
    chroma = np.divide(chroma, norm, out=np.zeros_like(chroma), where=norm > 1e-10)

    # Harmonic ratio (worklet Gate 3)
    part = np.sort(chroma, axis=1)[:, ::-1]
    total = part.sum(axis=1)
    harmonic = np.where(total > 1e-6, part[:, :3].sum(axis=1) / np.maximum(total, 1e-9), 0.0)

    times = (np.arange(chroma.shape[0]) * HOP) / SR
    return {
        "chroma": chroma,
        "rms_dbfs": rms_dbfs.astype(np.float32),
        "centroid_hz": centroid.astype(np.float32),
        "harmonic_ratio": harmonic.astype(np.float32),
        "times": times.astype(np.float32),
    }


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--audio-dir", required=True)
    ap.add_argument("--out-dir", required=True)
    ap.add_argument("--limit", type=int, default=0)
    ap.add_argument("--variant", default="worklet", choices=["worklet", "log"])
    args = ap.parse_args()

    os.makedirs(args.out_dir, exist_ok=True)
    files = sorted(f for f in os.listdir(args.audio_dir) if f.lower().endswith(".wav"))
    if args.limit:
        files = files[: args.limit]
    done = 0
    for name in files:
        out = os.path.join(args.out_dir, name.replace(".wav", ".npz"))
        if os.path.exists(out):
            continue
        try:
            sig = read_wav_mono(os.path.join(args.audio_dir, name))
        except Exception as exc:  # noqa: BLE001
            print(json.dumps({"skip": name, "reason": str(exc)}), flush=True)
            continue
        feat = analyse(sig, args.variant)
        np.savez_compressed(out, **feat)
        done += 1
        print(json.dumps({"file": name, "frames": int(feat["chroma"].shape[0]),
                          "seconds": round(len(sig) / SR, 1)}), flush=True)
    print(json.dumps({"done": done, "total": len(files)}), flush=True)


if __name__ == "__main__":
    sys.exit(main())
