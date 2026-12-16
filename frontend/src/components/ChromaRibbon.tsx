'use client';

import React from 'react';
import { PITCH_CLASSES } from '@/lib/catalog';

interface Props {
  chroma?: number[];
  chordClasses?: number[];
  detectedClasses?: number[];
  detected?: boolean;
}

// The harmonic fingerprint: what the engine actually heard, note by note.
// The chord's own pitch classes are marked, so a student can see a missing
// third or a stray open string without being told what to do about it.
export const ChromaRibbon: React.FC<Props> = ({ chroma, chordClasses = [], detectedClasses = [] }) => {
  const bars = chroma && chroma.length === 12 ? chroma : new Array(12).fill(0);
  const hasSignal = bars.some((v) => v > 0.02);

  return (
    <div className="w-full">
      <div className="flex items-end gap-[3px] h-[52px]" aria-hidden="true">
        {bars.map((v, i) => {
          const isTarget = chordClasses.includes(i);
          const isHeard = detectedClasses.includes(i);
          const height = hasSignal ? Math.max(3, Math.round(v * 48)) : 4;
          return (
            <div key={i} className="flex-1 flex flex-col justify-end h-full">
              <div
                className="w-full rounded-t-[2px] transition-[height,background-color] duration-200"
                style={{
                  flexGrow: hasSignal ? Math.max(0.05, v) : 0.06,
                  height: `${height}px`,
                  background: isTarget
                    ? 'rgba(233,184,114,0.92)'
                    : isHeard
                    ? 'rgba(127,176,168,0.75)'
                    : 'rgba(243,239,230,0.14)',
                  opacity: hasSignal ? 1 : 0.5,
                }}
              />
            </div>
          );
        })}
      </div>
      <div className="flex gap-[3px] mt-1.5">
        {PITCH_CLASSES.map((n, i) => (
          <div
            key={n}
            className="flex-1 text-center text-[9px] tracking-wide"
            style={{
              color: chordClasses.includes(i)
                ? '#e9b872'
                : i % 12 === 0
                ? 'rgba(243,239,230,0.55)'
                : 'rgba(243,239,230,0.22)',
              fontWeight: chordClasses.includes(i) ? 700 : 400,
            }}
          >
            {n}
          </div>
        ))}
      </div>
      <p className="mt-1 text-[10px] tracking-wide text-ivory/30">
        {hasSignal ? 'Notes ringing in the last strum' : 'Notes will appear here as you play'}
      </p>
    </div>
  );
};
