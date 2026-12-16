# Zeplin — Real-Time AI Guitar Co-Pilot

Zeplin is a low-latency AI guitar tutor that listens to your playing through your microphone, evaluates chord shapes in real time via a Web Audio `AudioWorklet`, and coaches you by voice.

## Building

### Backend only (fresh clone, no Node build required)
```bash
go build ./...
```
`go build` embeds `frontend/public/worklet/guitar-dsp-processor.js` directly into the binary and serves it from memory at `GET /worklet/guitar-dsp-processor.js` alongside `/api/token`, `/api/status`, and `/api/summary`. If `client/` is present on disk, it is also served; otherwise `/` returns 404 until the frontend is built.

### Full application (UI + API + AudioWorklet)
1. Build the static Next.js frontend into `client/`:
   ```bash
   cd frontend && npm install && npm run build && cd ..
   ```
2. Build the Go server (or embed `client/` directly into the binary with `-tags embed_client`):
   ```bash
   go build -tags embed_client -o Zeplin.exe .
   ```

### Local mode (no keys)

Zeplin runs without any cloud credentials. The practice loop — chord check,
coaching line, curriculum, session summary — is served over HTTP by the same Go
binary, and the browser speaks the coaching line with the platform voice.

```bash
go build -o zeplin . && ./zeplin      # open http://localhost:8080
```

In this mode the header shows `on-device`. Voice conversation (Deepgram STT/TTS
and the LLM) needs keys and is the only thing that turns off.

### API

| Route | What it does |
| --- | --- |
| `POST /api/session` | start a practice session, returns the full screen state |
| `POST /api/session/{id}/strum` | score one chord event, returns the new screen state |
| `POST /api/session/{id}/target` | switch chord |
| `POST /api/session/{id}/next` | advance the curriculum |
| `POST /api/session/{id}/end` | finish and return the session summary |
| `GET /api/session/{id}/events` | SSE stream: state updates and coaching lines |
| `GET /api/chords`, `/api/curriculum` | the chord table and the lesson path |
| `GET /api/coach/cues` | every line the coach can say, plus the policy knobs |
| `GET /api/metrics` | decision latency (p50/p95), queue and drop counters |

### Any OpenAI-compatible model

`LLM_BASE_URL` and `LLM_MODEL` point the conversational layer at any
OpenAI-compatible endpoint; `LLM_API_KEY` is accepted as the key. Groq stays the
default. Nothing is baked into the repo.

## Design notes

- [docs/coach-policy.md](docs/coach-policy.md) — when the tutor speaks, what it
  says, and the motor-learning evidence behind it.
- [docs/deep-pass.md](docs/deep-pass.md) — the research pass: detection
  accuracy, latency budget, and why the coaching is built this way.
- [docs/guitarset-validation.md](docs/guitarset-validation.md) — per-string DSP
  validation against GuitarSet.

## Testing

```bash
go test -race -count=1 ./...
```

## Experimental Flags

- `NEXT_PUBLIC_DEV_AUDIO_FILE=true` (with `npm run dev`): plays a WAV/OGG
  through the real AudioWorklet graph and logs detected chords on screen.
- `PER_STRING_DIAGNOSTICS=true`: Enables experimental per-string muted/buzz diagnostics (disabled by default; see [docs/per-string-diagnostics.md](docs/per-string-diagnostics.md)).
