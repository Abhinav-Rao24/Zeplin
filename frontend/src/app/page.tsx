'use client';

import React, { useEffect, useState, useCallback } from 'react';
import { MicOff, ChevronDown } from 'lucide-react';
import { ChordData, CHORD_LIBRARY, LESSON_SEQUENCE } from '@/lib/chords';
import { HorizontalFretboard } from '@/components/HorizontalFretboard';
import { useGuitarAudio, DEV_AUDIO_FILE_MODE } from '@/lib/useGuitarAudio';

const GUITAR_TIPS = [
  'Keep your thumb relaxed behind the neck — never grip like a baseball bat.',
  'Press just behind the fret wire, not on top of it, for a clean note.',
  'Arch your fretting fingers so their tips press the strings, not the pads.',
  'Strum from the wrist, not the whole arm — small, controlled motion.',
  'Practice chord transitions slowly; speed comes with muscle memory.',
  'Tune every single time you pick up the guitar — even a few cents matters.',
  'Muted strings usually mean a finger is accidentally resting on them.',
  'Relax your fretting hand between chords to avoid tension and fatigue.',
  'Listen for each string ringing cleanly when you pluck them individually.',
  'Calluses build over weeks — the fingertip soreness is temporary.',
];

// Clean black mic SVG matching the reference image
function BlackMicIcon({ size = 24 }: { size?: number }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="#0f172a"
      strokeWidth="2.4"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <rect x="9" y="2" width="6" height="12" rx="3" />
      <path d="M5 10a7 7 0 0 0 14 0" />
      <line x1="12" y1="19" x2="12" y2="22" />
      <line x1="9" y1="22" x2="15" y2="22" />
    </svg>
  );
}

// Waveform animation while Zeplin is speaking
function SpeakingWave() {
  return (
    <div className="flex items-center gap-1 h-7">
      {[14, 24, 18, 28, 20, 24, 14].map((h, i) => (
        <span
          key={i}
          className="wave-bar rounded-full"
          style={{ width: 3, height: h, background: '#38bdf8', minHeight: 4 }}
        />
      ))}
    </div>
  );
}

// Subtle animated dots while listening
function ListeningDots() {
  return (
    <div className="flex items-center gap-1.5 opacity-60">
      {Array.from({ length: 11 }).map((_, i) => (
        <span
          key={i}
          className="w-1 h-1 rounded-full bg-slate-500 ldot inline-block"
        />
      ))}
    </div>
  );
}

export default function ZeplinLessonPage() {
  const {
    state,
    isMicMuted,
    toggleMic,
    startSession,
    endSession,
    devAudioPlaying,
    playAudioFile,
    stopAudioFile,
  } = useGuitarAudio();
  const [hasStarted, setHasStarted] = useState(false);
  const [selectedDevFile, setSelectedDevFile] = useState<File | null>(null);
  const [tipIndex, setTipIndex] = useState(0);
  const [tipVisible, setTipVisible] = useState(true);

  const currentChordId = state.targetChord || 'E_Minor';
  const chordData: ChordData | null = CHORD_LIBRARY[currentChordId] || null;

  const lessonIndex = LESSON_SEQUENCE.indexOf(currentChordId);
  const lessonNum = lessonIndex >= 0 ? lessonIndex + 1 : 1;
  const totalLessons = LESSON_SEQUENCE.length;

  const targetName = chordData ? chordData.name : 'A string';
  const instruction = chordData?.fingerPlacements[0]
    ? `Place your ${chordData.fingerPlacements[0].fingerName.toLowerCase()} on the ${chordData.fingerPlacements[0].stringName}`
    : 'Place your index finger on the second fret';

  const isSpeaking = state.agentState === 'speaking';
  const isListening = state.agentState === 'listening' && !isMicMuted;

  // Auto-rotating tips slideshow
  useEffect(() => {
    const interval = setInterval(() => {
      setTipVisible(false);
      setTimeout(() => {
        setTipIndex((prev) => (prev + 1) % GUITAR_TIPS.length);
        setTipVisible(true);
      }, 400);
    }, 6500);
    return () => clearInterval(interval);
  }, []);

  // Connect on first user gesture
  const handleUserGesture = useCallback(() => {
    if (!state.connected && !hasStarted) {
      setHasStarted(true);
      startSession();
    }
  }, [state.connected, hasStarted, startSession]);

  useEffect(() => {
    const handleFirstClick = () => {
      if (!state.connected && !hasStarted) {
        setHasStarted(true);
        startSession();
      }
    };
    window.addEventListener('click', handleFirstClick, { once: true });
    return () => window.removeEventListener('click', handleFirstClick);
  }, [state.connected, hasStarted, startSession]);

  return (
    <div
      onClick={handleUserGesture}
      className="min-h-screen w-full bg-[#03060a] text-white flex flex-col justify-between selection:bg-[#38bdf8]/30 overflow-x-hidden font-sans relative"
      style={{
        backgroundImage:
          'radial-gradient(circle at 50% 25%, rgba(14, 165, 233, 0.07) 0%, transparent 60%), radial-gradient(circle at 50% 75%, rgba(14, 165, 233, 0.05) 0%, transparent 55%)',
      }}
    >
      {/* ── 1. TOP NAVIGATION BAR ─────────────────────────────────────── */}
      <header className="w-full flex items-center justify-between px-8 py-5 border-b border-[#0d1e2b]/60">
        {/* Left: Zeplin Logo (two cyan slanted pill shapes + zeplin text) */}
        <div className="flex items-center gap-3">
          <div className="flex items-center gap-1.5">
            <span className="w-2.5 h-6 rounded-full bg-[#38bdf8] -rotate-[22deg] transform shadow-[0_0_8px_rgba(56,189,248,0.6)]" />
            <span className="w-2.5 h-6 rounded-full bg-[#38bdf8] -rotate-[22deg] transform shadow-[0_0_8px_rgba(56,189,248,0.6)]" />
          </div>
          <span className="text-white font-bold text-xl tracking-tight">zeplin</span>
        </div>

        {/* Center: Lesson Pill + Dropdown Title */}
        <div className="flex items-center gap-3.5">
          <div className="px-3.5 py-1 rounded-full text-xs font-bold tracking-wider bg-[#0a2735] text-[#38bdf8] border border-[#143e52]">
            LESSON {String(lessonNum).padStart(2, '0')}
          </div>
          <button
            onClick={(e) => e.stopPropagation()}
            className="flex items-center gap-1.5 text-sm font-semibold text-white hover:text-[#7dd3fc] transition-colors"
          >
            <span>{chordData ? `Play the ${chordData.name}` : 'Your first notes'}</span>
            <ChevronDown size={15} className="text-slate-400" />
          </button>
        </div>

        {/* Right: Feature Degraded Pills + Day Streak Badge + MK White Avatar */}
        <div className="flex items-center gap-4">
          {(!state.features.stt || !state.features.tts || !state.features.llm || !state.features.livekit) && (
            <div className="flex items-center gap-1.5 px-3 py-1 rounded-full bg-amber-950/60 border border-amber-500/40 text-[11px] font-medium text-amber-300">
              <span>Off:</span>
              {!state.features.livekit && <span>LiveKit</span>}
              {!state.features.stt && <span>STT</span>}
              {!state.features.tts && <span>TTS</span>}
              {!state.features.llm && <span>LLM</span>}
            </div>
          )}
          <div className="flex items-center gap-2 px-4 py-1.5 rounded-full bg-[#0a151e] border border-[#142d3d] text-xs font-medium">
            <span className="text-white font-bold">{state.streak || 12}</span>
            <span className="text-slate-400">day streak</span>
          </div>
          <button
            onClick={(e) => {
              e.stopPropagation();
              if (state.connected) {
                endSession();
              } else {
                startSession();
              }
            }}
            title={state.connected ? 'Click to disconnect' : 'Click to connect'}
            className="w-9 h-9 rounded-full bg-white text-black font-bold text-xs flex items-center justify-center shadow-lg hover:scale-105 active:scale-95 transition-transform"
          >
            MK
          </button>
        </div>
      </header>

      {/* ── 2. MAIN EXERCISE CONTENT ──────────────────────────────────── */}
      <main className="flex-1 flex flex-col items-center justify-center px-4 py-8 max-w-7xl mx-auto w-full">
        {/* Exercise Header */}
        <div className="text-center mb-7">
          <p className="text-xs font-bold tracking-[0.25em] text-[#38bdf8] uppercase mb-2">
            TODAY&apos;S EXERCISE &nbsp;•&nbsp; SINGLE NOTES
          </p>
          <h1 className="text-5xl md:text-6xl font-extrabold tracking-tight text-white mb-2.5">
            Play the{' '}
            <span className="relative inline-block text-white">
              {targetName}
              <span className="absolute -bottom-1.5 left-0 w-full h-2.5 bg-[#38bdf8] rounded-full shadow-[0_0_14px_rgba(56,189,248,0.7)]" />
            </span>
          </h1>
          <p className="text-sm md:text-base text-[#7dd3fc]/80 font-normal">
            {instruction}
          </p>
        </div>

        {/* ── 3. THE DASHBOARD: FRETBOARD CARD ────────────────────────── */}
        <div className="w-full max-w-[1080px] rounded-3xl border border-[#0d2a38] bg-[#02070b]/90 backdrop-blur-md p-6 sm:p-8 shadow-[0_0_50px_rgba(6,182,212,0.06)] mb-8">
          <HorizontalFretboard
            chord={chordData}
            stringStatus={state.stringStatus}
            anchorFingers={state.anchorFingers}
            isBlank={!chordData}
          />
          {state.experimentalPerString &&
            (state.stringStatus.includes('buzz') ||
              state.feedbackText.includes('muted') ||
              state.feedbackText.includes('buzzing')) && (
              <div className="mt-2 flex justify-end">
                <span className="px-2 py-0.5 rounded-full text-[10px] font-semibold uppercase tracking-wider bg-amber-950/60 text-amber-300 border border-amber-500/40">
                  experimental
                </span>
              </div>
            )}
        </div>

        {/* ── 4. MIC CONTROL & LIVE LISTENING BAR ─────────────────────── */}
        <div className="flex items-center justify-center gap-6 mt-1">
          {/* Circular Glowing Outer Pod with White Mic Button */}
          <div className="relative flex items-center justify-center">
            {/* Ambient Cyan Halo when listening */}
            {isListening && (
              <span className="absolute inset-0 w-20 h-20 -m-1 rounded-full border border-[#38bdf8]/30 animate-ping pointer-events-none" />
            )}

            {/* Dark pod around white button (as in reference image) */}
            <div className="w-20 h-20 rounded-full border border-[#0e3b4d] bg-[#02131b] flex items-center justify-center shadow-[0_0_25px_rgba(56,189,248,0.2)]">
              <button
                onClick={(e) => {
                  e.stopPropagation();
                  toggleMic();
                }}
                className={`w-14 h-14 rounded-full flex items-center justify-center transition-all duration-300 shadow-md ${
                  isMicMuted
                    ? 'bg-[#2a1215] border-2 border-red-500/60'
                    : isSpeaking
                    ? 'bg-[#e0f2fe] ring-4 ring-[#38bdf8]/40 animate-pulse'
                    : 'bg-white hover:scale-105 active:scale-95'
                }`}
                title={isMicMuted ? 'Microphone muted. Click to unmute' : 'Click to mute microphone'}
              >
                {isMicMuted ? (
                  <MicOff size={22} className="text-red-500" />
                ) : (
                  <BlackMicIcon size={24} />
                )}
              </button>
            </div>
          </div>

          {/* Status Text Column */}
          <div className="flex flex-col">
            <span
              className={`text-base font-semibold ${
                isMicMuted ? 'text-red-400' : 'text-white'
              }`}
            >
              {isMicMuted
                ? 'Mic muted'
                : isSpeaking
                ? 'Zeplin is speaking'
                : "I'm listening"}
            </span>

            {isSpeaking ? (
              <span className="text-sm text-[#7dd3fc] max-w-sm leading-snug">
                {state.feedbackText || 'Analyzing notes...'}
              </span>
            ) : (
              <span
                className={`text-sm ${
                  isMicMuted ? 'text-red-400/70' : 'text-[#38bdf8]'
                }`}
              >
                {isMicMuted
                  ? 'Click the mic icon to unmute'
                  : "Play the note when you're ready"}
              </span>
            )}
          </div>

          {/* Right Indicator: Speaking Wave or Idle Dots */}
          <div className="ml-4 flex items-center">
            {isSpeaking ? <SpeakingWave /> : <ListeningDots />}
          </div>
        </div>

        {/* ── DEV-ONLY AUDIO FILE PLAYER (EXCLUDED FROM PROD BUILDS) ── */}
        {DEV_AUDIO_FILE_MODE && (
          <div
            onClick={(e) => e.stopPropagation()}
            className="mt-6 w-full max-w-2xl rounded-2xl border border-amber-500/40 bg-[#06121a]/95 p-4 text-xs text-slate-200 shadow-lg"
          >
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="flex items-center gap-2">
                <span className="px-2 py-0.5 rounded bg-amber-950 text-amber-300 font-semibold uppercase tracking-wider text-[10px] border border-amber-500/40">
                  Dev Audio File
                </span>
                <input
                  type="file"
                  accept=".wav,.ogg,audio/wav,audio/ogg"
                  data-testid="dev-audio-file-input"
                  onChange={(e) => setSelectedDevFile(e.target.files?.[0] ?? null)}
                  className="text-xs text-slate-300 file:mr-2 file:py-1 file:px-2.5 file:rounded-lg file:border-0 file:bg-[#0e2d3d] file:text-[#38bdf8] file:font-semibold hover:file:bg-[#143e52]"
                />
              </div>
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  data-testid="dev-audio-play-btn"
                  disabled={!selectedDevFile}
                  onClick={() => {
                    if (selectedDevFile) {
                      playAudioFile(selectedDevFile);
                    }
                  }}
                  className="px-3 py-1 rounded-lg bg-[#38bdf8] text-[#03060a] font-bold disabled:opacity-40 hover:bg-[#7dd3fc] transition-colors"
                >
                  {devAudioPlaying ? 'Restart' : 'Play'}
                </button>
                {devAudioPlaying && (
                  <button
                    type="button"
                    onClick={stopAudioFile}
                    className="px-3 py-1 rounded-lg bg-red-950/80 text-red-300 border border-red-500/40 font-semibold hover:bg-red-900/80 transition-colors"
                  >
                    Stop
                  </button>
                )}
              </div>
            </div>

            <div className="mt-3 max-h-36 overflow-y-auto rounded-xl bg-[#02070b] border border-[#0d2a38] p-2 font-mono text-[11px]">
              {state.devWorkletEvents.length === 0 ? (
                <div className="text-slate-500">No worklet events emitted yet.</div>
              ) : (
                state.devWorkletEvents.map((ev) => (
                  <div key={ev.id} className="flex items-center justify-between py-0.5 border-b border-[#0d1e2b]/60 last:border-b-0">
                    <span className="text-slate-400">onset_ms={ev.onset_ms}</span>
                    <span className="text-[#38bdf8] font-semibold">{ev.detected_chord}</span>
                    <span className="text-slate-400">conf={ev.confidence.toFixed(2)}</span>
                  </div>
                ))
              )}
            </div>
          </div>
        )}
      </main>

      {/* ── 5. BOTTOM STATUS BAR / FOOTER ────────────────────────────── */}
      <footer className="w-full flex items-center justify-between px-8 py-4 border-t border-[#0d1e2b]/60">
        {/* Left: Glowing Cyan Dot + Tip Slideshow */}
        <div className="flex items-center gap-2.5 max-w-2xl overflow-hidden">
          <span className="w-2.5 h-2.5 rounded-full bg-[#38bdf8] shadow-[0_0_8px_#38bdf8] flex-shrink-0" />
          <p
            className={`text-xs md:text-sm text-slate-300 transition-opacity duration-300 truncate ${
              tipVisible ? 'opacity-100' : 'opacity-0'
            }`}
          >
            <span className="font-bold text-white">Tip: </span>
            <span className="text-[#7dd3fc]">{GUITAR_TIPS[tipIndex]}</span>
          </p>
        </div>

        {/* Right: Lesson Index + Help Button */}
        <div className="flex items-center gap-4 flex-shrink-0">
          <span className="font-mono text-sm tracking-wide text-slate-400">
            <strong className="text-white font-bold">
              {String(lessonNum).padStart(2, '0')}
            </strong>{' '}
            / {String(totalLessons).padStart(2, '0')}
          </span>
          <button
            onClick={(e) => e.stopPropagation()}
            className="w-8 h-8 rounded-full border border-[#1e2e3d] bg-[#071118] text-slate-300 hover:text-white hover:border-[#38bdf8] flex items-center justify-center text-xs font-bold transition-colors"
            title="Help & Shortcuts"
          >
            ?
          </button>
        </div>
      </footer>
    </div>
  );
}
