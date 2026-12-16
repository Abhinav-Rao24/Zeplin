'use client';

import React from 'react';
import { LessonState } from '@/lib/api';
import { Chord } from '@/lib/catalog';
import { Phase } from '@/lib/usePractice';

interface Props {
  phase: Phase;
  state: LessonState | null;
  chord: Chord | null;
  onReplay: () => void;
}

const KIND_LABEL: Record<string, string> = {
  wrong_chord: 'Shape',
  wrong_bass: 'Bass string',
  muted_string: 'Dead string',
  buzz: 'Buzz',
  uneven_strum: 'Timing',
};

// The check-then-coach moment. One line, always the same place on screen, so
// a student looking at their hands can glance back and catch it.
export const CoachPanel: React.FC<Props> = ({ phase, state, chord, onReplay }) => {
  const cue = state?.coach;
  const coaching = phase === 'coaching' && cue;
  const heard = state?.detected_chord;
  const heardName = heard ? heard.replace(/_/g, ' ').replace('Major', 'major').replace('Minor', 'minor') : null;
  const ambiguous =
    !!state?.runner_up_chord && !!state?.confidence &&
    state.runner_up_chord === state.target_chord &&
    state.confidence - (state.runner_up_score ?? 0) < 0.06;

  const transition = state?.transition;

  return (
    <section
      className="relative w-full rounded-2xl border border-line bg-surface/70 px-6 py-5 sm:px-8 sm:py-6 transition-colors duration-500"
      style={{
        borderColor: coaching ? 'rgba(233,184,114,0.35)' : 'rgba(243,239,230,0.08)',
      }}
      aria-live="polite"
    >
      <div className="flex items-start gap-4">
        <span
          className="mt-1 h-10 w-[3px] rounded-full shrink-0 transition-colors duration-500"
          style={{ background: coaching ? '#e9b872' : 'rgba(243,239,230,0.16)' }}
        />
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-3">
            <span className="text-[10px] font-semibold uppercase tracking-[0.22em] text-ivory/40">
              {coaching ? KIND_LABEL[cue?.kind ?? ''] ?? 'Coach' : phase === 'starting' ? 'Starting' : 'Listening'}
            </span>
            {coaching && (
              <span className="text-[10px] uppercase tracking-[0.18em] text-amber/70">
                step {cue!.stage + 1}
              </span>
            )}
            {ambiguous && !coaching && (
              <span className="text-[10px] uppercase tracking-[0.18em] text-teal/70">ambiguous, staying quiet</span>
            )}
          </div>

          {coaching ? (
            <p className="mt-2 text-[22px] sm:text-[26px] leading-snug font-medium text-ivory">
              {cue!.text}
            </p>
          ) : phase === 'error' ? (
            <p className="mt-2 text-[22px] leading-snug text-ivory">Not listening yet.</p>
          ) : phase === 'idle' ? (
            <p className="mt-2 text-[22px] sm:text-[26px] leading-snug font-medium text-ivory">
              Ready when you are.
            </p>
          ) : (
            <p className="mt-2 text-[22px] sm:text-[26px] leading-snug font-medium text-ivory">
              Listening. Strum {chord?.displayName ?? 'the chord'} whenever you like.
            </p>
          )}

          <div className="mt-2 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-ivory/45">
            {phase === 'idle' ? (
              <span>Press start and allow the microphone. Nothing is recorded or uploaded.</span>
            ) : heard ? (
              <span>
                heard <span className="text-ivory/70">{heardName}</span> · {Math.round((state?.confidence ?? 0) * 100)}% match
                {state?.bass_note ? ` · bass ${state.bass_note}` : ''}
              </span>
            ) : (
              <span>Nothing heard yet this session.</span>
            )}
            {transition && transition.last_ms > 0 && (
              <span className="text-teal/70">
                switch {(transition.last_ms / 1000).toFixed(1)}s
                {transition.best_ms > 0 ? ` · best ${(transition.best_ms / 1000).toFixed(1)}s` : ''}
              </span>
            )}
          </div>
        </div>

        <button
          type="button"
          onClick={onReplay}
          disabled={!chord}
          className="shrink-0 rounded-full border border-line px-3.5 py-2 text-[11px] font-medium text-ivory/70 transition hover:border-amber/50 hover:text-amber disabled:opacity-30"
          title="Hear the chord"
        >
          Hear it
        </button>
      </div>
    </section>
  );
};
