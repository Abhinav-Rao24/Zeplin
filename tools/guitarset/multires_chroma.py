"""Offline emulation of a browser-feasible constant-Q chroma (dev only).

Prototype for the worklet front end: what the AudioWorklet can actually afford,
not what librosa does. Same 24 templates, same scoring as evaluate.py.

Per octave, use a different FFT length so every semitone gets at least ~3 bins:
  C2-B2 65-131 Hz -> 16384 ; C3-B3 -> 8192 ; C4-B4 -> 4096 ; C5-B5 -> 2048
Every frame is analysed with all four, energies summed into semitone bands,
folded to 12 pitch classes. This is exactly what the worklet would compute.
"""
import glob, os, re, sys, json
import numpy as np, librosa
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import evaluate as E

SR = 48000
HOP = 1024
DT = HOP / SR
T = E.TEMPLATES
OCT_FFT = {2: 16384, 3: 8192, 4: 4096, 5: 2048}   # octave (C2=2 .. C5=5) -> window
MIDI_BASE = 36  # C2

def band_chroma(y, t0, mode):
    chroma = np.zeros(12, dtype=np.float64)
    for oct_i, fft in OCT_FFT.items():
        half = fft // 2
        start = t0 - half
        if start < 0:
            seg = np.zeros(fft, dtype=np.float32); seg[-start:] = y[:t0 + half]
        else:
            seg = y[start:t0 + half]
        if len(seg) < fft:
            seg = np.pad(seg, (0, fft - len(seg)))
        win = np.hanning(fft).astype(np.float32)
        mag = np.abs(np.fft.rfft(seg * win)) ** 2
        bin_hz = SR / fft
        oct_energy = np.zeros(12, dtype=np.float64)
        for semi in range(12):
            midi = MIDI_BASE + oct_i * 12 + semi
            f = 440.0 * 2 ** ((midi - 69) / 12.0)
            lo = f * 2 ** (-0.5 / 12); hi = f * 2 ** (0.5 / 12)
            b0 = int(np.floor(lo / bin_hz)); b1 = int(np.ceil(hi / bin_hz))
            b0 = max(1, b0); b1 = min(len(mag) - 1, b1)
            if b1 <= b0:
                b0 = min(len(mag) - 2, max(1, int(round(f / bin_hz))))
                b1 = b0 + 1
            oct_energy[(midi) % 12] += mag[b0:b1].sum()
        if mode == "octnorm":
            n = np.linalg.norm(oct_energy)
            if n > 1e-12: oct_energy /= n
        chroma += oct_energy
    n = np.linalg.norm(chroma)
    if n > 1e-12: chroma /= n
    return chroma

def ref_labels(jams, n):
    segs = E.load_jams(jams)
    lab = np.full(n, "N", dtype=object)
    for s in segs:
        a = int(round(s["time"]/DT)); b = int(round((s["time"]+s["duration"])/DT))
        a = max(0, min(n, a)); b = max(0, min(n, b))
        if b > a: lab[a:b] = E.harte_to_majmin(s["value"])
    return lab

mode = sys.argv[1] if len(sys.argv) > 1 else "sum"
limit = int(sys.argv[2]) if len(sys.argv) > 2 else 60
offset = int(sys.argv[3]) if len(sys.argv) > 3 else 0
files = sorted(glob.glob(os.path.join(sys.argv[4] if len(sys.argv) > 4 else '/tmp/gs_audio', '*_comp_mic.wav')))[offset:limit]
res = []
for f in files:
    stem = os.path.basename(f).replace('.wav','')
    jams = os.path.join(sys.argv[5] if len(sys.argv) > 5 else '/tmp/gs', re.sub(r'_mic$', '', stem) + '.jams')
    if not os.path.exists(jams): continue
    y, _ = librosa.load(f, sr=SR, mono=True)
    y = y.astype(np.float32)
    n = max(1, (len(y) - 2048) // HOP)
    C = np.zeros((n, 12), dtype=np.float32)
    for i in range(n):
        C[i] = band_chroma(y, min(len(y)-1, i*HOP + 1024), mode)
    ref = ref_labels(jams, n)
    sc = C @ T.T
    est = np.array([E.NAMES[j] for j in sc.argmax(1)], dtype=object)
    est_s = E.smooth_labels(list(est), 7, 7)
    for tag, e in (("raw", est), ("smooth", est_s)):
        s = E.evaluate_file(list(ref), list(e))
        res.append((tag, float(s["root"]), float(s["majmin"])))
for tag in ("raw","smooth"):
    v = [r for r in res if r[0]==tag]
    if v: print(f"{mode} {tag} files={len(v)} root={np.mean([r[1] for r in v]):.3f} majmin={np.mean([r[2] for r in v]):.3f}")
