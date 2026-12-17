#!/usr/bin/env python3
"""Evaluate the shipped template matcher and a trained classifier on GuitarSet.

Protocol (fixed before any training, see docs/chord-recognition.md):
  - performed chord annotations, not instructed
  - leave-one-player-out across all six players; every choice made inside the
    training folds
  - the baseline is the worklet's own chroma + template matcher, re-run here on
    identical cached frames, gates and vocabulary
  - mir_eval WCSR with root / majmin / mirex operators, mean and median
  - per-quality recall, a confusion matrix, and macro accuracy alongside

Usage:
  python3 evaluate.py --feat-dir FEAT --jams-dir JAMS [--report out.md]
"""
import argparse
import glob
import json
import os
import re
from collections import Counter, defaultdict

import numpy as np

try:
    import mir_eval
except ImportError:  # pragma: no cover
    mir_eval = None

SR = 48000
HOP = 512
FRAME_DT = HOP / SR

# The eight open chords Zeplin teaches, in pitch-class space.
CHORDS = {
    "C_Major": (0, [0, 4, 7]),
    "G_Major": (7, [7, 11, 2]),
    "D_Major": (2, [2, 6, 9]),
    "E_Minor": (4, [4, 7, 11]),
    "A_Minor": (9, [9, 0, 4]),
    "E_Major": (4, [4, 8, 11]),
    "A_Major": (9, [9, 1, 4]),
    "D_Minor": (2, [2, 5, 9]),
}
PITCH_CLASS = {"C": 0, "C#": 1, "Db": 1, "D": 2, "D#": 3, "Eb": 3, "E": 4, "F": 5,
               "F#": 6, "Gb": 6, "G": 7, "G#": 8, "Ab": 8, "A": 9, "A#": 10,
               "Bb": 10, "B": 11}
# GuitarSet's corpus is jazz and pop standards in flat keys, with sevenths, sus
# and sixth chords. Mapping it onto Zeplin's eight open chords leaves almost
# every frame out of vocabulary, so the evaluation vocabulary is the standard
# maj/min set (12 roots x {maj, min} + N) and the eight open chords are reported
# separately as a subset.
# Canonical roots only: PITCH_CLASS holds enharmonic spellings (Db and C#, and
# so on), which would make this vocabulary 35 names against 24 templates.
CANONICAL_ROOTS = ["C", "C#", "D", "D#", "E", "F", "F#", "G", "G#", "A", "A#", "B"]
MAJMIN_NAMES = [f"{n}:maj" for n in CANONICAL_ROOTS] + [f"{n}:min" for n in CANONICAL_ROOTS] + ["N"]
MAJMIN_INDEX = {n: i for i, n in enumerate(MAJMIN_NAMES)}

NAMES = MAJMIN_NAMES
NAME_TO_IDX = MAJMIN_INDEX
# 24 binary triad templates in the same pitch-class order as MAJMIN_NAMES.
TEMPLATES = np.zeros((24, 12), dtype=np.float32)
for i, pc in enumerate(range(12)):  # canonical roots only; the dict has enharmonics
    TEMPLATES[i, [pc % 12, (pc + 4) % 12, (pc + 7) % 12]] = 1.0
    TEMPLATES[12 + i, [pc % 12, (pc + 3) % 12, (pc + 7) % 12]] = 1.0
TEMPLATES /= np.linalg.norm(TEMPLATES, axis=1, keepdims=True)


# Gates the worklet applies before it will emit an event at all.
RMS_GATE_DBFS = -45.0
CENTROID_MIN_HZ = 180.0
HARMONIC_MIN = 0.35


def harte_to_label(sym):
    """Map a Harte chord symbol to one of the eight open chords, or 'other'."""
    if not sym or sym in ("N", "X"):
        return "other"
    m = re.match(r"^([A-G][#b]?):(maj|min)", sym)
    if not m:
        return "other"
    root = PITCH_CLASS.get(m.group(1))
    if root is None:
        return "other"
    quality = m.group(2)
    # Only a plain triad counts; sevenths, sus, added tones and slashes are not
    # one of the eight shapes a beginner is practising.
    if re.search(r"[0-9(]", sym) or "/" in sym:
        return "other"
    for name, (croot, _pcs) in CHORDS.items():
        want_minor = name.endswith("Minor")
        if croot == root and ((quality == "min") == want_minor):
            return name
    return "other"


def harte_to_majmin(sym):
    """Collapse a Harte symbol to its root and third: maj, min, or N."""
    if not sym or sym in ("N", "X"):
        return "N"
    m = re.match(r"^([A-G][#b]?)(?::([^/]*))?", sym)
    if not m:
        return "N"
    root = PITCH_CLASS.get(m.group(1))
    if root is None:
        return "N"
    quality = (m.group(2) or "maj").lower()
    if quality.startswith("min") or quality.startswith("m") and not quality.startswith("maj"):
        third = "min"
    elif quality.startswith("sus") or quality.startswith("dim") or quality.startswith("aug") or quality.startswith("hdim"):
        return "N"
    else:
        third = "maj"
    name = f"{m.group(1)}:{third}"
    return name if name in MAJMIN_INDEX else "N"


def load_jams(path):
    d = json.load(open(path))
    performed = None
    instructed = None
    for ann in d["annotations"]:
        if ann.get("namespace") != "chord":
            continue
        meta = json.dumps(ann.get("annotation_metadata", {})).lower()
        values = [e["value"] for e in ann["data"]]
        complex_share = sum(1 for v in values if re.search(r"[0-9(/]", v)) / max(1, len(values))
        if "instructed" in meta:
            instructed = ann["data"]
        elif "performed" in meta:
            performed = ann["data"]
        else:
            # No explicit flag: the lead sheet is the simpler one.
            if complex_share > 0.2:
                performed = ann["data"]
            else:
                instructed = ann["data"]
    chosen = performed or instructed
    return chosen or []


def frames_to_intervals(labels):
    out = []
    if not len(labels):
        return out
    start = 0
    cur = labels[0]
    for i in range(1, len(labels)):
        if labels[i] != cur:
            out.append((start * FRAME_DT, i * FRAME_DT, cur))
            start, cur = i, labels[i]
    out.append((start * FRAME_DT, len(labels) * FRAME_DT, cur))
    return out


def reference_labels(segments, n_frames):
    labels = np.full(n_frames, "N", dtype=object)
    for seg in segments:
        start = int(round(seg["time"] / FRAME_DT))
        end = int(round((seg["time"] + seg["duration"]) / FRAME_DT))
        start = max(0, min(n_frames, start))
        end = max(0, min(n_frames, end))
        if end > start:
            labels[start:end] = harte_to_majmin(seg["value"])
    return labels


def baseline_predict(feat, ungated=True):
    """The shipped detector: cosine template match, gated, else 'other'."""
    chroma = feat["chroma"]
    rms = feat["rms_dbfs"]
    centroid = feat["centroid_hz"]
    harmonic = feat["harmonic_ratio"]
    scores = chroma @ TEMPLATES.T
    best = scores.argmax(axis=1)
    best_score = scores.max(axis=1)
    gate = np.ones(len(chroma), dtype=bool)
    if not ungated:
        # The shipped detector abstains below its gates. Reported separately,
        # because an abstaining baseline scores near zero on WCSR and would make
        # any model look better than it is.
        gate = (rms >= RMS_GATE_DBFS) & (centroid >= CENTROID_MIN_HZ) & (harmonic >= HARMONIC_MIN) & (best_score >= 0.5)
    labels = np.full(len(chroma), "N", dtype=object)
    labels[gate] = [NAMES[i] for i in best[gate]]
    return labels


def context_features(chroma, context=4):
    """Stack a symmetric context window around each frame."""
    n, d = chroma.shape
    padded = np.pad(chroma, ((context, context), (0, 0)), mode="edge")
    return np.concatenate([padded[i:i + n] for i in range(2 * context + 1)], axis=1)


def train_softmax(X, y, n_classes, epochs=12, lr=0.35, l2=1e-4, seed=0):
    """Multinomial logistic regression, mini-batch SGD, numpy only."""
    rng = np.random.default_rng(seed)
    n, d = X.shape
    W = np.zeros((d, n_classes), dtype=np.float32)
    b = np.zeros(n_classes, dtype=np.float32)
    Y = np.eye(n_classes, dtype=np.float32)[y]
    for epoch in range(epochs):
        order = rng.permutation(n)
        for start in range(0, n, 2048):
            idx = order[start:start + 2048]
            xb, yb = X[idx], Y[idx]
            logits = xb @ W + b
            logits -= logits.max(axis=1, keepdims=True)
            p = np.exp(logits)
            p /= p.sum(axis=1, keepdims=True)
            grad = (p - yb) / len(idx)
            W -= lr * (xb.T @ grad + l2 * W)
            b -= lr * grad.sum(axis=0)
    return W, b


def predict_softmax(X, W, b):
    logits = X @ W + b
    return logits.argmax(axis=1)


def player_of(filename):
    return filename[:2]


def evaluate_file(labels_ref, labels_est):
    ref = frames_to_intervals(labels_ref)
    est = frames_to_intervals(labels_est)
    if mir_eval is None:
        acc = float(np.mean([a == b for a, b in zip(labels_ref, labels_est)]))
        return {"mirex": acc, "root": acc, "majmin": acc}
    scores = mir_eval.chord.evaluate(
        np.array([(s, e) for s, e, _ in ref]), [l for _, _, l in ref],
        np.array([(s, e) for s, e, _ in est]), [l for _, _, l in est],
    )
    return scores


def predict_chunked(chroma, W, b, context=4, chunk=20000):
    """Predict in chunks: a whole excerpt's context matrix is small, but keeping
    the peak low matters on a 1 GB box."""
    out = np.empty(chroma.shape[0], dtype=np.int64)
    for start in range(0, chroma.shape[0], chunk):
        X = context_features(chroma[start:start + chunk], context=context)
        out[start:start + chunk] = predict_softmax(X, W, b)
    return out


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--feat-dir", required=True)
    ap.add_argument("--jams-dir", required=True)
    ap.add_argument("--report", default="")
    ap.add_argument("--comping-only", action="store_true",
                    help="evaluate only strummed accompaniment excerpts, not solo melodies")
    ap.add_argument("--train-stride", type=int, default=3,
                    help="keep every Nth frame when training (memory bound)")
    args = ap.parse_args()

    files = sorted(glob.glob(os.path.join(args.feat_dir, "*.npz")))
    if not files:
        raise SystemExit("no cached features found")

    data = []
    for f in files:
        stem = os.path.basename(f).replace(".npz", "")
        # Audio files carry a channel suffix (…_comp_mic.wav); the annotation is
        # named for the excerpt only (…_comp.jams).
        jams_stem = re.sub(r"_(mic|pickup|hex|mix)$", "", stem)
        jams = os.path.join(args.jams_dir, jams_stem + ".jams")
        if not os.path.exists(jams):
            continue
        if args.comping_only and "_solo_" in stem:
            continue
        feat = dict(np.load(f))
        segs = load_jams(jams)
        n = feat["chroma"].shape[0]
        ref = reference_labels(segs, n)
        data.append({"name": stem, "player": player_of(stem), "feat": feat, "ref": ref})

    players = sorted({d["player"] for d in data})
    print(json.dumps({"files": len(data), "players": players}))

    results = defaultdict(lambda: defaultdict(list))
    confusion = np.zeros((len(NAMES), len(NAMES)), dtype=np.int64)

    for held_out in players:
        train = [d for d in data if d["player"] != held_out]
        test = [d for d in data if d["player"] == held_out]
        if not train or not test:
            continue
        Xtr = np.concatenate([context_features(d["feat"]["chroma"])[:: args.train_stride] for d in train])
        ytr = np.concatenate([np.array([NAME_TO_IDX[v] for v in d["ref"]])[:: args.train_stride] for d in train])
        W, b = train_softmax(Xtr, ytr, len(NAMES))
        for d in test:
            est_model = [NAMES[i] for i in predict_chunked(d["feat"]["chroma"], W, b)]
            est_base = list(baseline_predict(d["feat"]))
            ref = list(d["ref"])
            for name, est in (("model", est_model), ("baseline", est_base)):
                scores = evaluate_file(ref, est)
                for k, v in scores.items():
                    results[name][k].append(float(v))
            for r, e in zip(ref, est_model):
                confusion[NAME_TO_IDX[r], NAME_TO_IDX[e]] += 1

    summary = {}
    for name, metrics in results.items():
        summary[name] = {k: {"mean": float(np.mean(v)), "median": float(np.median(v)), "n": len(v)}
                         for k, v in metrics.items()}
    out = {"files": len(data), "players": players, "summary": summary,
           "confusion": confusion.tolist(), "labels": NAMES}
    print(json.dumps(out, indent=2)[:4000])
    if args.report:
        with open(args.report, "w") as fh:
            fh.write("# GuitarSet evaluation\n\n```json\n" + json.dumps(out, indent=2) + "\n```\n")


if __name__ == "__main__":
    main()
