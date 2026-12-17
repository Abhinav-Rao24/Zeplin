'use client';

import React, { useCallback, useEffect, useMemo } from 'react';
import { usePractice } from '@/lib/usePractice';
import { orderedChordIds, stepLabel } from '@/lib/catalog';
import { HorizontalFretboard } from '@/components/HorizontalFretboard';
import { ChordDiagram } from '@/components/ChordDiagram';
import { ChromaRibbon } from '@/components/ChromaRibbon';
import { CoachPanel } from '@/components/CoachPanel';
import { CurriculumRail } from '@/components/CurriculumRail';
import { SessionSummary } from '@/components/SessionSummary';

function MicIcon({ muted }: { muted: boolean }) {
  return (
    <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9"
      strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <rect x="9" y="2" width="6" height="12" rx="3" />
      <path d="M5 10a7 7 0 0 0 14 0" />
      <line x1="12" y1="19" x2="12" y2="22" />
      {muted && <line x1="3" y1="3" x2="21" y2="21" stroke="#d9735f" />}
    </svg>
  );
}

export default function ZeplinPage() {
  const p = usePractice();
  const {
    phase, connected, micOn, error, state, catalog, steps, mode,
    serverP50, e2eMs, summary, voiceOn, demo,
    start, stop, toggleMic, setVoice, setTarget, nextStep, replayChord, endSession,
    devAudioFile, devAudioPlaying, devEvents, playAudioFile, stopAudioFile, voiceNote,
    talkHeld, setTalk,
  } = p;
  const devInput = React.useRef<HTMLInputElement>(null);

  const chordId = state?.target_chord ?? steps[0]?.target_chord ?? '';
  const chord = chordId ? catalog[chordId] : null;
  const step = state?.step;
  const inARow = state?.current_streak ?? 0;
  const reps = step?.reps_to_advance ?? 3;
  const stats = state?.stats;
  const accuracy = Math.round(stats?.accuracy ?? 0);
  const chordIds = useMemo(() => orderedChordIds(catalog), [catalog]);

  const instruction = useMemo(() => {
    if (!chord) return 'Pick a chord to begin.';
    if (step?.exercise === 'chord_transition' && step.second_chord) {
      const second = catalog[step.second_chord];
      return `Hold ${chord.displayName}, then move to ${second?.displayName ?? step.second_chord} and back.`;
    }
    const first = chord.placements[0];
    if (first) {
      return `Start with your ${first.fingerName} finger on the ${first.stringName} string, fret ${first.fret}.`;
    }
    return chord.subtitle;
  }, [catalog, chord, step]);

  const onKey = useCallback((e: KeyboardEvent) => {
    const tag = (e.target as HTMLElement)?.tagName;
    if (tag === 'INPUT' || tag === 'TEXTAREA') return;
    if (e.code === 'Space') {
      e.preventDefault();
      if (connected) void endSession(); else void start();
    }
    if (e.key === 'v' || e.key === 'V') setVoice(!voiceOn);
    if (e.key === 'r' || e.key === 'R') replayChord();
    const n = Number(e.key);
    if (n >= 1 && n <= chordIds.length) setTarget(chordIds[n - 1]);
  }, [chordIds, connected, endSession, replayChord, setTarget, setVoice, start, voiceOn]);

  useEffect(() => {
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onKey]);

  const heardClasses = useMemo(() => {
    if (!state?.detected_chord) return [];
    const c = catalog[state.detected_chord];
    return c?.pitchClasses ?? [];
  }, [catalog, state?.detected_chord]);

  return (
    <div className="min-h-screen w-full bg-ink text-ivory">
      {summary && (
        <SessionSummary
          summary={summary}
          state={state}
          onRestart={() => { setVoice(voiceOn); start(); }}
          onDismiss={() => window.location.reload()}
        />
      )}

      {/* ── Header ─────────────────────────────────────────────────────── */}
      <header className="border-b border-line/70">
        <div className="mx-auto flex max-w-6xl items-center justify-between gap-4 px-5 py-4 sm:px-8">
          <div className="flex items-center gap-2.5">
            <span className="flex items-center gap-1">
              <span className="h-5 w-2 -rotate-[22deg] rounded-full bg-amber" />
              <span className="h-5 w-2 -rotate-[22deg] rounded-full bg-amber/70" />
            </span>
            <span className="text-[17px] font-semibold tracking-tight">zeplin</span>
            {demo && (
              <span className="ml-1 rounded-full border border-teal/40 px-2 py-0.5 text-[9px] uppercase tracking-[0.18em] text-teal">
                demo
              </span>
            )}
          </div>

          <div className="hidden sm:flex items-center gap-3 text-xs">
            <span className="rounded-full border border-line px-2.5 py-1 text-[10px] uppercase tracking-[0.18em] text-ivory/45">
              Lesson {String((step?.index ?? 0) + 1).padStart(2, '0')}
            </span>
            <span className="text-ivory/70">{stepLabel(step, catalog)}</span>
          </div>

          <div className="flex items-center gap-2">
            <span
              className="hidden md:inline rounded-full border px-2.5 py-1 text-[10px] uppercase tracking-[0.16em]"
              style={{
                borderColor: mode === 'livekit' ? 'rgba(127,176,168,0.4)' : 'rgba(243,239,230,0.14)',
                color: mode === 'livekit' ? '#7fb0a8' : 'rgba(243,239,230,0.45)',
              }}
              title={
                mode === 'livekit'
                  ? 'Voice conversation is on'
                  : 'Running without cloud keys: coaching is spoken on this device'
              }
            >
              {mode === 'livekit' ? 'voice on' : 'on-device · guitar only'}
            </span>

            <button
              type="button"
              onClick={() => setVoice(!voiceOn)}
              className={`rounded-full border px-2.5 py-1 text-[10px] uppercase tracking-[0.16em] transition ${
                voiceOn ? 'border-line text-ivory/60' : 'border-ember/40 text-ember/80'
              }`}
              title="Toggle spoken coaching (V)"
            >
              {voiceOn ? 'sound' : 'muted'}
            </button>

            {mode === 'livekit' && (
              <button
                type="button"
                onPointerDown={() => void setTalk(true)}
                onPointerUp={() => void setTalk(false)}
                onPointerLeave={() => talkHeld && void setTalk(false)}
                onKeyDown={(e) => { if (e.key === 't' || e.key === 'T') void setTalk(true); }}
                onKeyUp={(e) => { if (e.key === 't' || e.key === 'T') void setTalk(false); }}
                className={`rounded-full border px-3 py-1.5 text-[11px] uppercase tracking-[0.14em] transition ${
                  talkHeld ? 'border-amber bg-amber/15 text-amber' : 'border-line text-ivory/55 hover:text-ivory'
                }`}
                title="Hold to talk (T). The microphone keeps listening for chords either way."
              >
                {talkHeld ? 'listening…' : 'hold to talk'}
              </button>
            )}

            <button
              type="button"
              onClick={() => (connected ? toggleMic() : start())}
              className={`flex h-9 items-center gap-2 rounded-full border px-3 text-xs transition ${
                micOn ? 'border-line text-ivory/70 hover:text-ivory' : 'border-ember/40 text-ember/80'
              }`}
              title={micOn ? 'Mute microphone' : 'Unmute microphone'}
            >
              <MicIcon muted={!micOn} />
              <span className="hidden sm:inline">{micOn ? 'mic live' : 'mic off'}</span>
            </button>

            <button
              type="button"
              onClick={() => (connected ? endSession() : start())}
              className="rounded-full bg-amber px-4 py-2 text-xs font-semibold text-ink transition hover:brightness-105 disabled:opacity-50"
              disabled={phase === 'starting'}
            >
              {connected ? 'Finish' : phase === 'starting' ? 'Starting' : 'Start practice'}
            </button>
          </div>
        </div>
      </header>

      <main className="mx-auto max-w-6xl px-5 pb-16 pt-8 sm:px-8">
        {error && (
          <div className="mb-6 flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-ember/40 bg-ember/5 px-4 py-3 text-sm text-ember/90">
            <span>{error}</span>
            <button type="button" onClick={start} className="rounded-full border border-ember/40 px-3 py-1 text-xs">
              Try again
            </button>
          </div>
        )}

        {/* ── Hero ─────────────────────────────────────────────────────── */}
        <section className="flex flex-wrap items-end justify-between gap-6">
          <div className="min-w-0">
            <p className="text-[10px] font-semibold uppercase tracking-[0.28em] text-amber/80">
              {step?.exercise === 'chord_transition' ? 'Transition' : 'Single chord'}
              {step ? ` · step ${step.index + 1} of ${step.total}` : ''}
            </p>
            <h1 className="display mt-2 text-[38px] leading-[1.05] sm:text-[52px]">
              Play the <span className="italic">{chord?.displayName ?? 'chord'}</span>
            </h1>
            <p className="mt-2 max-w-xl text-sm leading-relaxed text-ivory/50">{instruction}</p>
          </div>

          <dl className="flex items-center gap-7">
            <div>
              <dt className="text-[10px] uppercase tracking-[0.18em] text-ivory/35">In a row</dt>
              <dd className="mt-1 text-2xl text-ivory">
                {inARow}
                <span className="text-sm text-ivory/30">/{reps}</span>
              </dd>
            </div>
            <div>
              <dt className="text-[10px] uppercase tracking-[0.18em] text-ivory/35">Clean</dt>
              <dd className="mt-1 text-2xl text-ivory">
                {accuracy}
                <span className="text-sm text-ivory/30">%</span>
              </dd>
            </div>
            <div>
              <dt className="text-[10px] uppercase tracking-[0.18em] text-ivory/35">Strums</dt>
              <dd className="mt-1 text-2xl text-ivory">{stats?.strums ?? 0}</dd>
            </div>
          </dl>
        </section>

        {/* ── Board + shape ────────────────────────────────────────────── */}
        <div className="mt-7 grid gap-5 lg:grid-cols-[minmax(0,1fr)_250px]">
          <section className="flex flex-col rounded-2xl border border-line bg-surface/60 px-5 py-4 sm:px-7 sm:py-5">
            <HorizontalFretboard
              chord={chord}
              stringStatus={state?.string_status ?? []}
              anchorFingers={state?.anchor_fingers ?? []}
            />
            <div className="mt-auto border-t border-line/60 pt-3">
              <ChromaRibbon
                chroma={state?.chroma}
                chordClasses={chord?.pitchClasses ?? []}
                detectedClasses={heardClasses}
              />
            </div>
          </section>

          <aside className="rounded-2xl border border-line bg-surface/60 px-5 py-5">
            {chord ? (
              <>
                <div className="flex justify-center">
                  <ChordDiagram
                    chord={chord}
                    stringStatus={state?.string_status ?? []}
                    anchorFingers={state?.anchor_fingers ?? []}
                  />
                </div>
                <p className="mt-3 text-center text-[11px] text-ivory/40">{chord.subtitle}</p>
                <ul className="mt-4 space-y-1.5 border-t border-line/60 pt-3 text-[11px] text-ivory/55">
                  {chord.placements.slice(0, 4).map((pl) => (
                    <li key={`${pl.string}-${pl.fret}`} className="flex justify-between gap-2">
                      <span className="capitalize">{pl.fingerName}</span>
                      <span className="text-ivory/35">
                        {pl.stringName} · fret {pl.fret}
                      </span>
                    </li>
                  ))}
                </ul>
                <p className="mt-3 border-t border-line/60 pt-3 text-[11px] leading-relaxed text-ivory/35">
                  {chord.reminder}
                </p>
              </>
            ) : (
              <div className="flex h-full min-h-[200px] items-center justify-center text-center text-xs text-ivory/35">
                Waiting for the chord library from the server.
              </div>
            )}
          </aside>
        </div>

        {/* ── The moment ───────────────────────────────────────────────── */}
        <div className="mt-5">
          <CoachPanel phase={phase} state={state} chord={chord} onReplay={replayChord} />
          {voiceNote && (
            <p className="cue-in mt-2 px-1 text-[11px] text-ivory/40">{voiceNote}</p>
          )}
        </div>

        {/* ── Chord picker + path ──────────────────────────────────────── */}
        <div className="mt-7 flex flex-wrap items-center gap-2">
          {chordIds.map((id, i) => {
            const active = id === chordId;
            return (
              <button
                key={id}
                type="button"
                onClick={() => setTarget(id)}
                className={`rounded-full border px-3 py-1.5 text-xs transition ${
                  active
                    ? 'border-amber bg-amber/10 text-amber'
                    : 'border-line text-ivory/50 hover:border-ivory/30 hover:text-ivory/80'
                }`}
                title={`${catalog[id].displayName} (${i + 1})`}
              >
                {catalog[id].letter}
              </button>
            );
          })}
          <span className="mx-1 h-4 w-px bg-line" />
          <button
            type="button"
            onClick={nextStep}
            disabled={!connected}
            className="rounded-full border border-line px-3 py-1.5 text-xs text-ivory/50 transition hover:text-ivory disabled:opacity-30"
          >
            Next step →
          </button>
        </div>

        {devAudioFile && (
          <div className="mt-6 rounded-2xl border border-teal/30 bg-teal/5 px-4 py-3">
            <div className="flex flex-wrap items-center gap-3 text-xs text-ivory/60">
              <span className="rounded bg-teal/15 px-2 py-0.5 text-[10px] uppercase tracking-[0.16em] text-teal">
                dev · audio file
              </span>
              <input
                ref={devInput}
                type="file"
                accept=".wav,.ogg,audio/wav,audio/ogg"
                onChange={(e) => { const f = e.target.files?.[0]; if (f) playAudioFile(f); }}
                className="text-xs file:mr-2 file:rounded-md file:border-0 file:bg-line file:px-2 file:py-1 file:text-ivory/80"
              />
              {devAudioPlaying && (
                <button type="button" onClick={stopAudioFile} className="text-ember/80">stop</button>
              )}
              <span className="text-ivory/30">plays the recording through the real detector</span>
            </div>
            {devEvents.length > 0 && (
              <div className="mt-2 max-h-28 overflow-y-auto font-mono text-[10px] text-ivory/45">
                {devEvents.map((e) => (
                  <div key={e.id} className="flex justify-between gap-4">
                    <span>onset {e.onset_ms} ms</span>
                    <span className="text-teal/80">{e.detected_chord}</span>
                    <span>{e.confidence.toFixed(2)}</span>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}

        <div className="mt-7">
          <CurriculumRail
            steps={steps}
            current={step?.index ?? 0}
            catalog={catalog}
            onSelect={setTarget}
          />
        </div>
      </main>

      {/* ── Footer ─────────────────────────────────────────────────────── */}
      <footer className="border-t border-line/70">
        <div className="mx-auto flex max-w-6xl flex-wrap items-center justify-between gap-3 px-5 py-3 text-[11px] text-ivory/35 sm:px-8">
          <div className="flex items-center gap-4">
            <span className="flex items-center gap-1.5">
              <span
                className="h-1.5 w-1.5 rounded-full"
                style={{ background: connected ? '#7fb0a8' : 'rgba(243,239,230,0.25)' }}
              />
              {connected ? (micOn ? 'listening' : 'mic muted') : 'idle'}
            </span>
            <span title="Server decision time; end-to-end adds audio capture and paint">
              engine {serverP50 ? `${serverP50.toFixed(1)} ms` : '—'}
              {e2eMs !== null ? ` · round trip ${e2eMs} ms` : ''}
            </span>
            {state?.tuning?.calibrated && (
              <span>
                tuning {state.tuning.offset_cents > 0 ? '+' : ''}
                {state.tuning.offset_cents} cents
              </span>
            )}
          </div>
          <div className="flex items-center gap-4">
            <span className="hidden sm:inline">space start/stop · 1–8 chord · R hear it · V sound</span>
            <button
              type="button"
              onClick={() => (connected ? stop() : start())}
              className="text-ivory/40 transition hover:text-ivory/70"
            >
              {connected ? 'Stop session' : 'Start session'}
            </button>
          </div>
        </div>
      </footer>
    </div>
  );
}
