# Latency: what is measured, what is estimated, what is not reachable

The resume claim is 110 ms to first token and under 500 ms for a spoken reply.
This file records what the pipeline actually costs, measured on the machine that
runs it, and separates the parts that can be fixed in code from the parts that
belong to the network.

## Measured network floors

Three runs each, `curl` timing to the host the app actually calls, from the
machine that builds this repo:

| host | TCP connect | TLS complete | first byte |
| --- | --- | --- | --- |
| api.groq.com | 11.7–17.0 ms | 38.0–44.0 ms | 87.7–178.8 ms |
| api.deepgram.com | 64.8–77.0 ms | 147.8–160.0 ms | 212.5–225.1 ms |

Read those carefully. The Groq numbers are to the edge the CDN hands you, not to
the machine that runs inference, and the first-byte figure is a root-URL request,
not a model call. They are a floor, not a prediction: a cold turn cannot possibly
answer faster than a TLS handshake plus a round trip, which is 38–44 ms before
anything is asked.

A TLS handshake is also the one cost that is entirely avoidable after the first
turn, which is why the client now keeps one pooled HTTP/2 connection open and
warms it at startup.

## What the pipeline added, and what it adds now

| stage | before | now | why |
| --- | --- | --- | --- |
| Deepgram endpointing | 500 ms | 150 ms | dead time before the turn can start |
| partial-stability timer | 750 ms | 250 ms | the reply can start on a stable partial instead of waiting for a final |
| token gate before synthesis | 60 ms every turn | 0 ms unless a turn was interrupted | it only exists to flush a cancelled answer |
| connection setup | paid on the first turn | paid once at startup | pooled HTTP/2 plus a pre-warm request |

Worst case that removes 350 + 500 + 60 = 910 ms from a turn that used to wait
for a final; a turn that still waits for the final removes 410 ms.

## The budget that remains

`endpointing (150) + dispatch (~1) + model time-to-first-token + synthesis
time-to-first-audio + jitter buffer`

Two of those five are not measurable from this box: the model's time to first
token needs his Groq key, and synthesis needs his Deepgram key. What can be said
without either is the shape: with a Groq first token of 150–250 ms and a Deepgram
first audio chunk of 100–200 ms, the turn lands at roughly 400–600 ms. That is
"under 500 ms on a good day", not a guarantee, and it is nowhere near a 110 ms
spoken reply.

## About the 110 ms figure

110 ms is plausible as model time to first token on an LPU-backed small model,
and it is not plausible as a spoken reply: the audio has to be synthesised and
buffered after that. The measured floors above say a cold turn pays 38–44 ms of
TLS before the model is asked anything, so 110 ms end to end would leave ~70 ms
for the request, the model, the synthesis and the first audio frame. It is not
reachable from here.

What is honest to claim, and what this build now measures itself, is:

- time to first token: the model's own number, logged per turn
- time from the end of his speech to the first audio frame: logged per turn

Both are printed as `[Latency]` lines, so the claim on a resume can be replaced
by a number from a real run:

```
[Latency] turn_start->first_token 187ms (session ...)
[Latency] turn_start->first_audio 412ms (first_token 187ms, synthesis 225ms) session ...
```

Add the endpointing window to `turn_start->first_audio` to get the figure he
would quote: that is what the person on the other end experiences, from the
moment they stop talking.

## What was not measured, and must not be claimed

- Groq time to first token from his machine. No key in this environment.
- Deepgram synthesis to first audio chunk. No key.
- The end-to-end figure on his hardware. The instrumentation above exists so the
  next run produces it.
