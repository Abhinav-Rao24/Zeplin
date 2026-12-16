'use client';

import React from 'react';
import { ApiStep } from '@/lib/api';
import { Chord } from '@/lib/catalog';

interface Props {
  steps: ApiStep[];
  current: number;
  catalog: Record<string, Chord>;
  onSelect: (chordId: string) => void;
}

// The curriculum as a quiet strip, not a dashboard. Ten steps, one lit.
export const CurriculumRail: React.FC<Props> = ({ steps, current, catalog, onSelect }) => {
  if (!steps.length) return null;

  return (
    <nav className="w-full" aria-label="Curriculum">
      <div className="flex items-center justify-between mb-2">
        <span className="text-[10px] font-semibold uppercase tracking-[0.22em] text-ivory/35">Path</span>
        <span className="text-[10px] text-ivory/30">
          {Math.min(current + 1, steps.length)} of {steps.length}
        </span>
      </div>
      <ol className="flex items-stretch gap-1.5">
        {steps.map((step, i) => {
          const done = i < current;
          const active = i === current;
          const chord = catalog[step.target_chord];
          return (
            <li key={step.id} className="flex-1">
              <button
                type="button"
                onClick={() => onSelect(step.target_chord)}
                title={`${step.name} — ${step.exercise === 'chord_transition' ? 'transition' : 'hold'}`}
                className="group w-full flex flex-col gap-1.5 text-left"
              >
                <span
                  className="block h-[3px] w-full rounded-full transition-colors duration-300"
                  style={{
                    background: active
                      ? '#e9b872'
                      : done
                      ? 'rgba(243,239,230,0.5)'
                      : 'rgba(243,239,230,0.1)',
                  }}
                />
                <span
                  className={`text-[10px] truncate transition-colors ${
                    active ? 'text-amber' : done ? 'text-ivory/55' : 'text-ivory/25 group-hover:text-ivory/45'
                  }`}
                >
                  {chord?.letter ?? step.target_chord}
                  {step.exercise === 'chord_transition' && step.second_chord
                    ? `→${catalog[step.second_chord]?.letter ?? ''}`
                    : ''}
                </span>
              </button>
            </li>
          );
        })}
      </ol>
    </nav>
  );
};
