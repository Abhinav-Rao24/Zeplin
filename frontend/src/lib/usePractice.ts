'use client';

import { useCallback, useEffect, useRef, useState } from 'react';
import * as LiveKit from 'livekit-client';
import {
  api,
  ApiChord,
  ApiStep,
  ChordEventPayload,
  Features,
  LessonState,
  SessionStats,
  StatusResponse,
} from './api';
import { buildCatalog, Chord } from './catalog';
import { shouldBargeIn, bargeInThresholds, BARGE_IN_DEFAULTS } from './bargeIn';

export type Phase = 'idle' | 'starting' | 'listening' | 'coaching' | 'error';

export interface PracticeHook {
  phase: Phase;
  connected: boolean;
  micOn: boolean;
  error: string | null;
  state: LessonState | null;
  catalog: Record<string, Chord>;
  steps: ApiStep[];
  features: Features;
  mode: 'local' | 'livekit';
  serverP50: number;
  e2eMs: number | null;
  summary: SessionStats | null;
  voiceOn: boolean;
  demo: boolean;
  devAudioFile: boolean;
  devAudioPlaying: boolean;
  voiceNote: string | null;
  talkHeld: boolean;
  start: () => Promise<void>;
  stop: () => void;
  toggleMic: () => Promise<void>;
  setVoice: (on: boolean) => void;
  setTarget: (chordId: string) => Promise<void>;
  nextStep: () => Promise<void>;
  replayChord: () => void;
  endSession: () => Promise<void>;
  playAudioFile: (file: File) => Promise<void>;
  stopAudioFile: () => void;
  setTalk: (active: boolean) => Promise<void>;
  devEvents: { id: number; onset_ms: number; detected_chord: string; confidence: number }[];
}

const WORKLET_URL = '/worklet/guitar-dsp-processor.js';

export function usePractice(): PracticeHook {
  const [phase, setPhase] = useState<Phase>('idle');
  const [connected, setConnected] = useState(false);
  const [micOn, setMicOn] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [state, setState] = useState<LessonState | null>(null);
  const [catalog, setCatalog] = useState<Record<string, Chord>>({});
  const [steps, setSteps] = useState<ApiStep[]>([]);
  const [features, setFeatures] = useState<Features>({
    livekit: false, stt: false, tts: false, llm: false,
  });
  const [mode, setMode] = useState<'local' | 'livekit'>('local');
  const [serverP50, setServerP50] = useState(0);
  const [e2eMs, setE2e] = useState<number | null>(null);
  const [summary, setSummary] = useState<SessionStats | null>(null);
  const [voiceOn, setVoiceOn] = useState(true);
  const [devAudioPlaying, setDevAudioPlaying] = useState(false);
  const [voiceNote, setVoiceNote] = useState<string | null>(null);
  const [talkHeld, setTalkHeld] = useState(false);
  const [devEvents, setDevEvents] = useState<{ id: number; onset_ms: number; detected_chord: string; confidence: number }[]>([]);
  const bufferSource = useRef<AudioBufferSourceNode | null>(null);
  const devSeq = useRef(0);
  const devAudioFile =
    process.env.NODE_ENV === 'development' && process.env.NEXT_PUBLIC_DEV_AUDIO_FILE === 'true';

  const audioCtx = useRef<AudioContext | null>(null);
  const worklet = useRef<AudioWorkletNode | null>(null);
  const stream = useRef<MediaStream | null>(null);
  const track = useRef<LiveKit.LocalAudioTrack | null>(null);
  const room = useRef<LiveKit.Room | null>(null);
  const sse = useRef<EventSource | null>(null);
  const sessionId = useRef<string>('student-1');
  const lastSent = useRef({ chord: '', at: 0 });
  const lastCoachId = useRef<string>('');
  const coachTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const captureAt = useRef<number>(0);
  const voiceOnRef = useRef(true);
  const bargeRef = useRef<{ rms_dbfs: number; confidence: number }>({ ...BARGE_IN_DEFAULTS });
  const voiceNoteRef = useRef<string>('');
  const voiceNoteShown = useRef(false);
  const lastChordAt = useRef(0);
  const analyser = useRef<AnalyserNode | null>(null);
  const demoRef = useRef(false);

  const params = typeof window !== 'undefined' ? new URLSearchParams(window.location.search) : null;
  const demo = params?.get('demo') === '1';
  const demoFinish = params?.get('finish') === '1';

  useEffect(() => { voiceOnRef.current = voiceOn; }, [voiceOn]);

  // ── Catalog + feature discovery ───────────────────────────────────────────
  useEffect(() => {
    let cancelled = false;
    (async () => {
      try {
        const [status, chords, curriculum] = await Promise.all([
          api.status(),
          api.chords(),
          api.curriculum(),
        ]);
        if (cancelled) return;
        setFeatures(status.features);
        setMode(status.mode);
        bargeRef.current = bargeInThresholds(status) as { rms_dbfs: number; confidence: number };
        voiceNoteRef.current = status.voice_note ?? '';
        setCatalog(buildCatalog(chords.chords as ApiChord[]));
        setSteps(curriculum.steps);
      } catch {
        if (!cancelled) {
          setError('The practice server is not reachable. Start Zeplin and reload.');
        }
      }
    })();
    return () => { cancelled = true; };
  }, []);

  const speak = useCallback((text: string) => {
    if (!voiceOnRef.current || !text || typeof window === 'undefined' || !window.speechSynthesis) return;
    const u = new SpeechSynthesisUtterance(text);
    u.rate = 1;
    u.pitch = 1;
    window.speechSynthesis.cancel();
    window.speechSynthesis.speak(u);
  }, []);

  // Barge-in: the player strummed over Zeplin, so stop talking now. The rule is
  // the server's (published at /api/status) and it is applied here on the same
  // audio block, so local mode cuts off as fast as the voice path does.
  const shutUp = useCallback(() => {
    if (typeof window === 'undefined' || !window.speechSynthesis) return;
    if (window.speechSynthesis.speaking || window.speechSynthesis.pending) {
      window.speechSynthesis.cancel();
    }
  }, []);

  // ── Apply one server state to the screen ─────────────────────────────────
  const applyState = useCallback((next: LessonState, opts?: { spoken?: boolean }) => {
    setState((prev) => {
      const freshCue = next.coach && next.coach.id + next.coach.at_ms !==
        (prev?.coach ? prev.coach.id + prev.coach.at_ms : '');
      if (next.coach && (freshCue || !prev)) {
        lastCoachId.current = next.coach.id;
        setPhase('coaching');
        if (coachTimer.current) clearTimeout(coachTimer.current);
        coachTimer.current = setTimeout(() => setPhase('listening'), 3600);
        if (opts?.spoken !== false) speak(next.coach.text);
      }
      if (next.latency?.p50_decision_ms) setServerP50(next.latency.p50_decision_ms);
      return next;
    });
    if (captureAt.current > 0) {
      setE2e(Math.round(performance.now() - captureAt.current));
      captureAt.current = 0;
    }
    if (next.target_frets && worklet.current) {
      worklet.current.port.postMessage({ type: 'set_target_frets', frets: next.target_frets });
    }
    // The server VAD owns "is he talking?". While its window is open the worklet
    // emits nothing, because a talking voice is not a strum.
    if (typeof next.speech_active === 'boolean' && worklet.current) {
      worklet.current.port.postMessage({ type: 'set_speech_active', active: next.speech_active });
    }
  }, [speak]);

  // ── Audio graph: mic -> worklet, and a silent sink so the graph runs ─────
  const buildAudioGraph = useCallback(async (withMic: boolean) => {
    const ctx = new AudioContext({ sampleRate: 48000, latencyHint: 'interactive' });
    audioCtx.current = ctx;
    if (ctx.state === 'suspended') await ctx.resume();

    await ctx.audioWorklet.addModule(WORKLET_URL);
    const node = new AudioWorkletNode(ctx, 'guitar-dsp-processor', {
      numberOfInputs: 1,
      numberOfOutputs: 1,
      channelCount: 1,
    });
    worklet.current = node;
    const silent = ctx.createGain();
    silent.gain.value = 0;
    node.connect(silent);
    silent.connect(ctx.destination);

    if (withMic) {
      const mic = await navigator.mediaDevices.getUserMedia({
        audio: {
          // All three off. Echo cancellation and noise suppression treat a
          // strummed chord as noise and strip it; automatic gain control pumps
          // the level during a chord's decay, which moves the absolute RMS gate
          // under the detector's feet. Measured on a speaker-played recording,
          // these are the difference between a signal the detector can read and
          // one it cannot (see docs/demo).
          echoCancellation: false,
          noiseSuppression: false,
          autoGainControl: false,
          sampleRate: 48000,
        },
      });
      stream.current = mic;
      const source = ctx.createMediaStreamSource(mic);
      source.connect(node);
      // A separate analyser watches the raw mic level. It is only used to tell
      // "sustained voice, no chord" from "a strum", so the app can say once that
      // it cannot hear words in this mode.
      const an = ctx.createAnalyser();
      an.fftSize = 2048;
      source.connect(an);
      analyser.current = an;
      const raw = mic.getAudioTracks()[0];
      track.current = new LiveKit.LocalAudioTrack(raw, undefined, true);
      setMicOn(true);
    }
    node.port.start();
    return node;
  }, []);

  // ── Local transport: strums go over HTTP, lines come back over SSE ───────
  const connectLocal = useCallback(async (node: AudioWorkletNode) => {
    const started = await api.startSession(sessionId.current);
    sessionId.current = started.session_id;
    setMode('local');
    setFeatures(started.features);
    applyState(started.state, { spoken: false });
    setConnected(true);
    setPhase('listening');

    const es = new EventSource(`/api/session/${encodeURIComponent(sessionId.current)}/events`);
    sse.current = es;
    es.onmessage = (msg) => {
      try {
        const data = JSON.parse(msg.data);
        if (data.event === 'state' && data.state) applyState(data.state);
        if (data.event === 'barge_in') shutUp();
        if (data.event === 'speech_window' && worklet.current) {
          worklet.current.port.postMessage({ type: 'set_speech_active', active: !!data.speech_active });
        }
      } catch { /* ignore malformed frames */ }
    };
    es.onerror = () => { /* EventSource retries on its own */ };

    node.port.onmessage = async (e) => {
      const msg = e.data;
      if (msg.event !== 'chord_detected') return;
      lastChordAt.current = performance.now();
      if (shouldBargeIn(msg, bargeRef.current)) shutUp();
      if (devAudioFile) {
        setDevEvents((prev) => [
          { id: ++devSeq.current, onset_ms: Number(msg.onset_ms) || 0,
            detected_chord: String(msg.detected_chord || ''), confidence: Number(msg.confidence) || 0 },
          ...prev,
        ].slice(0, 40));
      }
      const now = performance.now();
      const changed = msg.detected_chord !== lastSent.current.chord;
      if (!changed && now - lastSent.current.at < 250) return;
      lastSent.current = { chord: msg.detected_chord, at: now };
      captureAt.current = now;
      try {
        const next = await api.strum(sessionId.current, msg as ChordEventPayload);
        applyState(next);
      } catch {
        setError('A strum could not be scored. The server may have restarted.');
      }
    };
  }, [applyState, devAudioFile, shutUp]);

  // ── LiveKit transport: same graph, audio and events over WebRTC ──────────
  const connectLiveKit = useCallback(async (node: AudioWorkletNode) => {
    const res = await fetch(`/api/token?identity=${encodeURIComponent(sessionId.current)}`);
    if (!res.ok) throw new Error('token request failed');
    const data = await res.json();
    setFeatures(data.features ?? features);

    const r = new LiveKit.Room({ adaptiveStream: true, dynacast: true });
    room.current = r;

    r.on(LiveKit.RoomEvent.Connected, async () => {
      setConnected(true);
      setPhase('listening');
      // Chrome blocks autoplay until a user gesture; ask for playback permission
      // now so the agent's first line is not silently dropped.
      r.startAudio().catch((err) => console.warn('[LiveKit] startAudio deferred until a gesture:', err));
      if (track.current) await r.localParticipant.publishTrack(track.current, { name: 'student-audio' });
      r.localParticipant.publishData(
        new TextEncoder().encode(JSON.stringify({ event: 'student_connected', chord: 'E_Minor' })),
        { reliable: true }
      );
    });
    r.on(LiveKit.RoomEvent.TrackSubscribed, (t: LiveKit.RemoteTrack) => {
      if (t.kind === LiveKit.Track.Kind.Audio) {
        const el = t.attach() as HTMLAudioElement;
        el.autoplay = true;
        el.muted = false;
        el.volume = 1.0;
        el.dataset.zeplinAudio = 'true';
        document.body.appendChild(el);
        el.play().catch((err) => {
          console.warn('[LiveKit] play() blocked, retrying startAudio:', err);
          r.startAudio().catch(() => {});
        });
      }
    });
    r.on(LiveKit.RoomEvent.TrackUnsubscribed, (t: LiveKit.RemoteTrack) => {
      if (t.kind === LiveKit.Track.Kind.Audio) t.detach().forEach((el) => el.remove());
    });
    r.on(LiveKit.RoomEvent.Disconnected, () => { setConnected(false); setPhase('idle'); });
    r.on(LiveKit.RoomEvent.DataReceived, (payload: Uint8Array) => {
      try {
        const msg = JSON.parse(new TextDecoder().decode(payload));
        if (msg.event === 'lesson_state_update') applyState(msg as LessonState);
        if (msg.event === 'speech_window' && worklet.current) {
          worklet.current.port.postMessage({ type: 'set_speech_active', active: !!msg.speech_active });
        }
      } catch { /* ignore */ }
    });

    node.port.onmessage = (e) => {
      const msg = e.data;
      if (msg.event !== 'chord_detected') return;
      lastChordAt.current = performance.now();
      if (shouldBargeIn(msg, bargeRef.current)) shutUp();
      const now = performance.now();
      const changed = msg.detected_chord !== lastSent.current.chord;
      if (!changed && now - lastSent.current.at < 250) return;
      lastSent.current = { chord: msg.detected_chord, at: now };
      captureAt.current = now;
      if (r.state === LiveKit.ConnectionState.Connected) {
        r.localParticipant.publishData(new TextEncoder().encode(JSON.stringify(msg)), { reliable: true });
      }
    };

    await r.connect(data.url, data.token);
  }, [applyState, features, shutUp]);

  // ── Demo: a scripted session so the app can be shown without a guitar ────
  const runDemo = useCallback(async () => {
    demoRef.current = true;
    setConnected(true);
    setPhase('listening');
    const started = await api.startSession(sessionId.current);
    sessionId.current = started.session_id;
    applyState(started.state, { spoken: false });
    setMode('local');

    const script: Array<{ kind: string; chord: string; conf: number; after: number }> = [
      { kind: 'clean', chord: 'E_Minor', conf: 0.94, after: 1600 },
      { kind: 'clean', chord: 'E_Minor', conf: 0.92, after: 1400 },
      { kind: 'wrong', chord: 'G_Major', conf: 0.91, after: 1800 },
      { kind: 'wrong', chord: 'A_Major', conf: 0.9, after: 2200 },
      { kind: 'clean', chord: 'E_Minor', conf: 0.95, after: 1800 },
    ];
    let i = 0;
    const tick = async () => {
      if (!demoRef.current) return;
      if (i >= script.length) {
        setPhase('listening');
        if (demoFinish) {
          // Seed the summary from the script so the demo link always shows it,
          // then let the server's real summary replace it when it lands.
          setSummary({
            strums: script.length,
            clean: script.filter((s) => s.kind === 'clean').length,
            accuracy: Math.round((script.filter((s) => s.kind === 'clean').length / script.length) * 100),
            best_transition_ms: 0,
            last_transition_ms: 0,
            mistakes: { wrong_chord: script.filter((s) => s.kind === 'wrong').length },
            seconds_practicing: 96,
          });
          setTimeout(() => { void endSession(); }, 1200);
        }
        return;
      }
      const step = script[i++];
      try {
        const next = await api.strum(sessionId.current, {
          version: 3,
          event_id: `demo_${i}`,
          event: 'chord_detected',
          onset_ms: i * 1000,
          timestamp_ms: i * 1000,
          detected_chord: step.chord,
          bass_note: step.chord === 'E_Minor' ? 'E2' : 'G2',
          bass_hz: 82.4,
          confidence: step.conf,
          inversion: false,
          tuning_offset_cents: 0,
          rms_dbfs: -18,
          spectral_centroid_hz: 900,
          harmonic_ratio: 0.62,
          string_band_energy: [0.2, 0.2, 0.2, 0.2, 0.2, 0.2],
          string_buzz_ratio: [0.6, 0.6, 0.6, 0.6, 0.6, 0.6],
          string_broadband_energy: [0.2, 0.2, 0.2, 0.2, 0.2, 0.2],
          chroma: step.chord === 'E_Minor'
            ? [0, 0, 0, 0, 1, 0, 0, 0.55, 0, 0, 0, 0.7]
            : [0, 0, 0.2, 0, 0, 0, 0, 1, 0, 0.4, 0, 0.5],
        });
        applyState(next);
      } catch { /* ignore */ }
      setTimeout(tick, step.after);
    };
    setTimeout(tick, 1200);
  }, [applyState]);

  // ── Public actions ───────────────────────────────────────────────────────
  const start = useCallback(async () => {
    if (connected) return;
    setError(null);
    setSummary(null);
    setPhase('starting');
    try {
      if (demo) { await runDemo(); return; }
      const status: StatusResponse = await api.status();
      setFeatures(status.features);
      const node = await buildAudioGraph(true);
      if (status.features.livekit) {
        setMode('livekit');
        await connectLiveKit(node);
      } else {
        await connectLocal(node);
      }
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      if (/permission|denied|NotAllowed/i.test(message)) {
        setError('Microphone access was blocked. Allow the mic for this page, then start again.');
      } else {
        setError(`Could not start the session: ${message}`);
      }
      setPhase('error');
      setConnected(false);
    }
  }, [buildAudioGraph, connectLiveKit, connectLocal, connected, demo, runDemo]);

  const stop = useCallback(() => {
    demoRef.current = false;
    if (coachTimer.current) clearTimeout(coachTimer.current);
    sse.current?.close();
    sse.current = null;
    if (typeof window !== 'undefined' && window.speechSynthesis) window.speechSynthesis.cancel();
    track.current?.stop();
    track.current = null;
    room.current?.disconnect();
    room.current = null;
    if (typeof document !== 'undefined') {
      document.querySelectorAll('audio[data-zeplin-audio="true"]').forEach((el) => el.remove());
    }
    stream.current?.getTracks().forEach((t) => t.stop());
    stream.current = null;
    worklet.current?.port.close();
    worklet.current = null;
    audioCtx.current?.close().catch(() => {});
    audioCtx.current = null;
    setConnected(false);
    setMicOn(false);
    setPhase('idle');
  }, []);

  const toggleMic = useCallback(async () => {
    if (!track.current) return;
    if (track.current.isMuted) { await track.current.unmute(); setMicOn(true); }
    else { await track.current.mute(); setMicOn(false); }
  }, []);

  const setTarget = useCallback(async (chordId: string) => {
    if (!connected) {
      setState((prev) => (prev ? { ...prev, target_chord: chordId } : prev));
      return;
    }
    try {
      applyState(await api.setTarget(sessionId.current, chordId), { spoken: false });
    } catch { setError('Could not change chord. Check the server is still running.'); }
  }, [applyState, connected]);

  const nextStep = useCallback(async () => {
    if (!connected) return;
    try {
      applyState(await api.next(sessionId.current), { spoken: false });
    } catch { setError('Could not move to the next step.'); }
  }, [applyState, connected]);

  const endSession = useCallback(async () => {
    if (connected) {
      try {
        const res = await api.end(sessionId.current);
        setSummary(res.summary);
      } catch { /* summary is best effort */ }
    }
    stop();
  }, [connected, stop]);

  // ── Dev-only: play a recording through the real worklet graph ────────────
  // This is how real audio (a GuitarSet comping excerpt, say) gets tested
  // against the detector without a guitar in the room.
  const stopAudioFile = useCallback(() => {
    if (bufferSource.current) {
      try { bufferSource.current.stop(); bufferSource.current.disconnect(); } catch { /* already stopped */ }
      bufferSource.current = null;
    }
    setDevAudioPlaying(false);
  }, []);

  const playAudioFile = useCallback(async (file: File) => {
    if (!audioCtx.current || !worklet.current) await start();
    const ctx = audioCtx.current;
    const node = worklet.current;
    if (!ctx || !node) return;
    if (ctx.state === 'suspended') await ctx.resume();
    stopAudioFile();
    setDevEvents([]);
    const decoded = await ctx.decodeAudioData(await file.arrayBuffer());
    const src = ctx.createBufferSource();
    src.buffer = decoded;
    src.connect(node);
    src.onended = () => { if (bufferSource.current === src) { bufferSource.current = null; setDevAudioPlaying(false); } };
    bufferSource.current = src;
    setDevAudioPlaying(true);
    src.start(0);
  }, [start, stopAudioFile]);

  // Push-to-talk: the microphone stays open for chord detection, but speech
  // recognition only runs while this is held. The server owns the gate; this
  // only reports intent.
  const setTalk = useCallback(async (active: boolean) => {
    setTalkHeld(active);
    if (!connected) return;
    try {
      if (room.current && room.current.state === LiveKit.ConnectionState.Connected) {
        room.current.localParticipant.publishData(
          new TextEncoder().encode(JSON.stringify({ event: active ? 'talk_start' : 'talk_stop' })),
          { reliable: true }
        );
      } else {
        await fetch(`/api/session/${encodeURIComponent(sessionId.current)}/talk`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ active }),
        });
      }
    } catch { /* the gate is server-side; a missed event only means no speech */ }
  }, [connected]);

  const replayChord = useCallback(() => {
    const id = state?.target_chord;
    if (!id || typeof window === 'undefined') return;
    const chord = catalog[id];
    if (!chord) return;
    const freqs: Record<string, number> = {
      E2: 82.41, A2: 110, D3: 146.83, G3: 196, B3: 246.94, E4: 329.63,
      C3: 130.81, C4: 261.63, F4: 349.23, 'F#4': 369.99, 'C#4': 277.18, 'G#3': 207.65,
      A3: 220, D4: 293.66,
    };
    const ctx = new AudioContext();
    chord.notes.forEach((note, i) => {
      const freq = freqs[note];
      if (!freq) return;
      const osc = ctx.createOscillator();
      const gain = ctx.createGain();
      osc.type = 'triangle';
      osc.frequency.value = freq;
      const t0 = ctx.currentTime + i * 0.045;
      gain.gain.setValueAtTime(0, t0);
      gain.gain.linearRampToValueAtTime(0.14, t0 + 0.02);
      gain.gain.exponentialRampToValueAtTime(0.001, t0 + 1.5);
      osc.connect(gain).connect(ctx.destination);
      osc.start(t0);
      osc.stop(t0 + 1.6);
    });
    setTimeout(() => ctx.close().catch(() => {}), 2600);
  }, [catalog, state?.target_chord]);

  // If the student talks to a build that cannot hear words, say so once.
  // Sustained energy with no chord event is the signal: a strum is transient and
  // always produces a chord event, speech or singing does not.
  useEffect(() => {
    if (!connected || features.stt || !analyser.current) return;
    const buf = new Float32Array(analyser.current.fftSize);
    let sustainedSince = 0;
    const id = setInterval(() => {
      const an = analyser.current;
      if (!an) return;
      an.getFloatTimeDomainData(buf);
      let sum = 0;
      for (let i = 0; i < buf.length; i++) sum += buf[i] * buf[i];
      const rms = Math.sqrt(sum / buf.length);
      const now = performance.now();
      const loud = rms > 0.03;
      const quietFor = now - lastChordAt.current > 1200;
      if (loud && quietFor) {
        if (!sustainedSince) sustainedSince = now;
        if (now - sustainedSince > 1200 && !voiceNoteShown.current && voiceNoteRef.current) {
          voiceNoteShown.current = true;
          setVoiceNote(voiceNoteRef.current);
          setTimeout(() => setVoiceNote(null), 9000);
        }
      } else if (!loud) {
        sustainedSince = 0;
      }
    }, 250);
    return () => clearInterval(id);
  }, [connected, features.stt]);

  // A demo link starts itself; it is how the app is shown without a guitar.
  const autoStarted = useRef(false);
  useEffect(() => {
    if (demo && !autoStarted.current) {
      autoStarted.current = true;
      void start();
    }
  }, [demo, start]);

  useEffect(() => () => { stop(); }, [stop]);

  return {
    phase, connected, micOn, error, state, catalog, steps, features, mode,
    serverP50, e2eMs, summary, voiceOn, demo, devAudioFile, devAudioPlaying, devEvents, voiceNote, talkHeld,
    start, stop, toggleMic, setVoice: setVoiceOn, setTarget, nextStep, replayChord, endSession,
    playAudioFile, stopAudioFile, setTalk,
  };
}
