# The voice loop, as measured (Dec 20)

Four things were broken at once on his machine. They are separate failures with
separate evidence, and the numbers below are what the fixes were accepted on.

## 1. A talking voice was a chord

The worklet emitted chord events while the VAD said `speaking: true`. Reproduced
offline before any fix: ten seconds of a real speech recording through the actual
worklet produced 27 chord events at confidence up to 0.72.

Every cheap discriminator was measured on real speech against real guitar, at
every onset, rather than guessed:

| feature | speech | guitar | separates? |
| --- | --- | --- | --- |
| spectral flatness 1-4 kHz | 0.79 / 0.66 | 0.76 / 0.67 | no |
| onset rise (dB) | 6.2 / 2.4 | 11.2 | no |
| bass F0 drift (cents) | 777 / 522 | 651 | no |
| spectral centroid (Hz) | 1722 / 4144 | 3410 | no |
| chroma stability over 90 ms | 0.759 / 0.445 | 0.879 | overlaps |

So the fix is not a better spectral heuristic. The VAD already knew he was
talking, every time, and the client never told the detector. Now it does: the
orchestrator publishes a `speech_window` event on each transition (never per
frame), the browser forwards it to the worklet, and the worklet emits nothing
while the window is open, clearing its onset state so the first strum afterwards
is judged from a clean history.

Proof, with the real worklet in Node:

- 10 s of speech, window open: **0 events** (was 27).
- 10 s of speech, no window: still fires, which is why the window is the fix.
- A strummed A major and a strummed E minor: detected, unchanged.
- Same strum with the window open: 0 events; closing it restores detection.

## 2. The chroma could not resolve a chord

Separately, the detector's front end was a single 2048-point FFT at 48 kHz:
23.4 Hz bins, while semitones below 330 Hz are 5 to 19 Hz apart. On GuitarSet the
shipped templates scored 0.190 root on that chroma and 0.517 on a
multi-resolution one. The worklet now runs one FFT per octave (16384 / 8192 /
4096 / 2048 for C2-B2 up to C5-B5), summing half-semitone bands and folding to
twelve pitch classes, with every buffer preallocated.

## 3. One question became three turns

At 03:20:57 one utterance finalised as "Welcome back. Do you hear me? Do you hear
me? Who you hear", then kept finalising its own tail, and each final opened a
brain turn. A final that repeats the last dispatched question, or the one still
being answered, is now dropped inside a ten-second window, matched by token-set
overlap rather than prefix, because the repeats are suffixes. A turn is marked
in flight for its whole duration.

## 4. Barge-in was too eager

Interrupting now needs all of: sustained VAD speech, at least two recognised
words, a final at or above the confidence floor, speech that began after the
agent started talking, and 400 ms of it. Nothing interrupts inside the first
500 ms of an utterance, where speaker bleed and the echo tail are loudest. The
echo fingerprint itself is unchanged: it worked.

## 5. A normal turn fits the token cap

His Groq key caps qwen3-8b at 1000 tokens per minute, counted over input plus
output, and turn four asked for 1266 and took two 429s. The system prompt is
trimmed, history is capped at four messages of 240 characters, and the reply is
capped at 160 tokens. Measured with a twenty-exchange history: **369 input tokens
across six messages, plus 160 reply = 529 total**, which leaves room for a second
turn inside the same minute. The estimate is four characters per token; Groq's
own usage field remains the authority and the budget line is logged on every turn.
