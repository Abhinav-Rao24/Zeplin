"""Reference baseline with a real constant-Q chroma (dev only, needs librosa).

Same 24 templates, same scoring, same excerpts as evaluate.py; only the front
end changes. It exists to answer one question: is the shipped template matcher
weak, or is the worklet's chroma the thing holding it back? Result in
docs/chord-evaluation.md.

Usage:  python3 cqt_baseline.py --audio-dir DIR --jams-dir DIR
"""
import argparse, glob, os, re, json, sys
import numpy as np, librosa
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import evaluate as E

SR = 22050; HOP = 512; DT = HOP / SR
T = E.TEMPLATES

def ref_labels(jams, n):
    segs = E.load_jams(jams)
    lab = np.full(n, "N", dtype=object)
    for s in segs:
        a = int(round(s["time"]/DT)); b = int(round((s["time"]+s["duration"])/DT))
        a = max(0, min(n, a)); b = max(0, min(n, b))
        if b > a: lab[a:b] = E.harte_to_majmin(s["value"])
    return lab

def smooth(lab, w=7, mind=7):
    return E.smooth_labels(list(lab), w, mind)

rows = []
ap = argparse.ArgumentParser()
parser = ap
ap.add_argument('--audio-dir', default='/tmp/gs_audio')
ap.add_argument('--jams-dir', default='/tmp/gs')
ap.add_argument('--smooth-frames', type=int, default=7)
ap.add_argument('--min-dur-frames', type=int, default=7)
args = ap.parse_args()
files = sorted(glob.glob(os.path.join(args.audio_dir, '*_comp_mic.wav')))
for f in files:
    stem = os.path.basename(f).replace('.wav','')
    jams = os.path.join(args.jams_dir, re.sub(r'_mic$', '', stem) + '.jams')
    if not os.path.exists(jams): continue
    y, _ = librosa.load(f, sr=SR, mono=True)
    c = librosa.feature.chroma_cqt(y=y, sr=SR, hop_length=HOP, fmin=librosa.note_to_hz('C2'), bins_per_octave=12)
    c = c.T
    c = c / (np.linalg.norm(c, axis=1, keepdims=True) + 1e-9)
    n = c.shape[0]
    ref = ref_labels(jams, n)
    sc = c @ T.T
    best = sc.argmax(1)
    est = np.array([E.NAMES[i] for i in best], dtype=object)
    est_s = E.smooth_labels(list(est), args.smooth_frames, args.min_dur_frames)
    for tag, e in (("raw", est), ("smooth", est_s)):
        s = E.evaluate_file(list(ref), list(e))
        rows.append((tag, float(s["root"]), float(s["majmin"]), stem))
    print(stem, len(ref), flush=True)

for tag in ("raw","smooth"):
    v = [r for r in rows if r[0]==tag]
    print(tag, "files", len(v), "root %.3f" % np.mean([r[1] for r in v]), "majmin %.3f" % np.mean([r[2] for r in v]))
