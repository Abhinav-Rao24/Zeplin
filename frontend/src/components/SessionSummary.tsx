'use client';

import React from 'react';
import { LessonState, SessionStats } from '@/lib/api';

interface Props {
  summary: SessionStats | null;
  state: LessonState | null;
  onRestart: () => void;
  onDismiss: () => void;
}

const MISTAKE_COPY: Record<string, string> = {
  wrong_chord: 'landing the shape',
  wrong_bass: 'the bass string ringing',
  muted_string: 'a string dropping out',
  low_energy: 'strumming too softly',
};

function topMistake(summary: SessionStats | null): string | null {
  const m = summary?.mistakes;
  if (!m) return null;
  const entries = Object.entries(m).sort((a, b) => b[1] - a[1]);
  if (!entries.length) return null;
  const [kind, count] = entries[0];
  return `${MISTAKE_COPY[kind] ?? kind} (${count}×)`;
}

// End of session: what happened, plainly, and one thing to work on next time.
export const SessionSummary: React.FC<Props> = ({ summary, state, onRestart, onDismiss }) => {
  const stats = summary ?? state?.stats ?? null;
  const minutes = Math.max(1, Math.round((stats?.seconds_practicing ?? 0) / 60));
  const accuracy = Math.round(stats?.accuracy ?? 0);
  const focus = topMistake(summary ?? stats);

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 backdrop-blur-md px-4">
      <div className="w-full max-w-md rounded-3xl border border-white/10 bg-[#12151a] p-7 shadow-[0_30px_80px_rgba(0,0,0,0.6)]">
        <p className="text-[10px] font-semibold uppercase tracking-[0.22em] text-amber/80">Session</p>
        <h2 className="mt-2 text-2xl font-medium text-ivory">
          {accuracy >= 80 ? 'Clean work.' : accuracy >= 50 ? 'Good going.' : 'Keep at it.'}
        </h2>

        <dl className="mt-6 grid grid-cols-2 gap-4">
          <div>
            <dt className="text-[10px] uppercase tracking-[0.18em] text-ivory/35">Strums</dt>
            <dd className="text-2xl text-ivory">{stats?.strums ?? 0}</dd>
          </div>
          <div>
            <dt className="text-[10px] uppercase tracking-[0.18em] text-ivory/35">Clean</dt>
            <dd className="text-2xl text-ivory">
              {accuracy}
              <span className="text-sm text-ivory/40">%</span>
            </dd>
          </div>
          <div>
            <dt className="text-[10px] uppercase tracking-[0.18em] text-ivory/35">Best switch</dt>
            <dd className="text-2xl text-ivory">
              {stats && stats.best_transition_ms > 0 ? (
                <>
                  {(stats.best_transition_ms / 1000).toFixed(1)}
                  <span className="text-sm text-ivory/40">s</span>
                </>
              ) : (
                <span className="text-base text-ivory/30">not yet</span>
              )}
            </dd>
          </div>
          <div>
            <dt className="text-[10px] uppercase tracking-[0.18em] text-ivory/35">Time</dt>
            <dd className="text-2xl text-ivory">
              {minutes}
              <span className="text-sm text-ivory/40">min</span>
            </dd>
          </div>
        </dl>

        <p className="mt-6 text-sm leading-relaxed text-ivory/60">
          {focus ? (
            <>
              Next time, give <span className="text-ivory">{focus}</span> a few slow, deliberate passes before
              playing it up to speed.
            </>
          ) : (
            'Nothing stood out as a weak spot. Move on to the next chord when you are ready.'
          )}
        </p>

        <div className="mt-7 flex gap-3">
          <button
            type="button"
            onClick={onRestart}
            className="flex-1 rounded-full bg-amber px-4 py-2.5 text-sm font-semibold text-ink transition hover:brightness-105"
          >
            Practice again
          </button>
          <button
            type="button"
            onClick={onDismiss}
            className="rounded-full border border-line px-4 py-2.5 text-sm text-ivory/70 transition hover:text-ivory"
          >
            Done
          </button>
        </div>
      </div>
    </div>
  );
};
