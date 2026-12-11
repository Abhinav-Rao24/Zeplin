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

## Testing

```bash
go test -race -count=1 ./...
```

## Experimental Flags

- `PER_STRING_DIAGNOSTICS=true`: Enables experimental per-string muted/buzz diagnostics (disabled by default; see [docs/per-string-diagnostics.md](docs/per-string-diagnostics.md)).
