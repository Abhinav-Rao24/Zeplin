'use client';

import React from 'react';
import { Chord } from '@/lib/catalog';

interface Props {
  chord: Chord;
  stringStatus?: string[];
  anchorFingers?: { string_index: number; fret: number }[];
  compact?: boolean;
}

// A classic vertical chord box: the thing a guitarist expects to see next to
// the exercise. Strings run low E (left) to high e (right); the nut is the
// thick line at the top.
export const ChordDiagram: React.FC<Props> = ({ chord, stringStatus = [], anchorFingers = [], compact }) => {
  const width = 220;
  const height = compact ? 210 : 250;
  const left = 30;
  const right = width - 30;
  const top = 46;
  const frets = 5;
  const bottom = height - 18;
  const stringGap = (right - left) / 5;
  const fretGap = (bottom - top) / frets;
  const highest = Math.max(...chord.diagram.frets.filter((f) => f > 0), 1);
  const baseFret = highest > frets ? highest - frets + 1 : 1;

  const stringX = (i: number) => left + i * stringGap;
  const fretY = (fret: number) => top + (fret - baseFret + 1) * fretGap - fretGap / 2;

  const statusColor = (i: number) => {
    const s = stringStatus[i];
    if (s === 'muted' && chord.diagram.frets[i] >= 0) return '#d9735f';
    if (s === 'buzz') return '#e9b872';
    return null;
  };

  return (
    <svg
      viewBox={`0 0 ${width} ${height}`}
      className="w-full h-auto max-w-[230px]"
      role="img"
      aria-label={`${chord.name} chord shape`}
    >
      {/* nut or base-fret label */}
      {baseFret === 1 ? (
        <rect x={left - 2} y={top - 5} width={right - left + 4} height={5} rx={2} fill="#f3efe6" opacity={0.9} />
      ) : (
        <text x={left - 12} y={top + 12} fill="#8d8f93" fontSize={11} textAnchor="middle">
          {baseFret}
        </text>
      )}

      {/* fret wires */}
      {Array.from({ length: frets + 1 }).map((_, i) => (
        <line
          key={`f${i}`}
          x1={left}
          x2={right}
          y1={top + i * fretGap}
          y2={top + i * fretGap}
          stroke="#2a2e34"
          strokeWidth={i === 0 && baseFret === 1 ? 0 : 1}
        />
      ))}

      {/* strings */}
      {chord.diagram.frets.map((_, i) => (
        <line
          key={`s${i}`}
          x1={stringX(i)}
          x2={stringX(i)}
          y1={top}
          y2={bottom}
          stroke={statusColor(i) ?? '#3a3f46'}
          strokeWidth={statusColor(i) ? 2 : 1}
          strokeDasharray={chord.diagram.frets[i] < 0 ? '3 4' : undefined}
        />
      ))}

      {/* open / muted markers */}
      {chord.diagram.frets.map((f, i) => {
        if (f > 0) return null;
        const y = top - 16;
        if (f < 0) {
          return (
            <g key={`m${i}`} stroke="#6f7378" strokeWidth={1.6} strokeLinecap="round">
              <line x1={stringX(i) - 4} y1={y - 4} x2={stringX(i) + 4} y2={y + 4} />
              <line x1={stringX(i) + 4} y1={y - 4} x2={stringX(i) - 4} y2={y + 4} />
            </g>
          );
        }
        return (
          <circle
            key={`o${i}`}
            cx={stringX(i)}
            cy={y}
            r={4.5}
            fill="none"
            stroke={statusColor(i) ?? '#8d8f93'}
            strokeWidth={1.4}
          />
        );
      })}

      {/* fretted dots */}
      {chord.diagram.frets.map((f, i) => {
        if (f <= 0) return null;
        const cx = stringX(i);
        const cy = fretY(f);
        const anchor = anchorFingers.some((a) => a.string_index === i && a.fret === f);
        return (
          <g key={`d${i}`}>
            {anchor && <circle cx={cx} cy={cy} r={13} fill="none" stroke="#e9b872" strokeWidth={1} opacity={0.5} />}
            <circle cx={cx} cy={cy} r={10} fill={anchor ? '#e9b872' : '#f3efe6'} />
            <text
              x={cx}
              y={cy + 3.6}
              textAnchor="middle"
              fontSize={10}
              fontWeight={700}
              fill="#0a0b0d"
            >
              {chord.diagram.fingers[i] || ''}
            </text>
          </g>
        );
      })}

      {/* string letters under the box */}
      {['E', 'A', 'D', 'G', 'B', 'e'].map((n, i) => (
        <text
          key={`n${i}`}
          x={stringX(i)}
          y={bottom + 15}
          textAnchor="middle"
          fontSize={9}
          fill={statusColor(i) ?? '#6f7378'}
        >
          {n}
        </text>
      ))}
    </svg>
  );
};
