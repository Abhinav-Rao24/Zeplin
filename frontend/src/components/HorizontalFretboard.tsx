'use client';

import React from 'react';
import { Chord, STRING_NAMES } from '@/lib/catalog';

interface Props {
  chord: Chord | null;
  stringStatus?: string[];
  anchorFingers?: { string_index: number; fret: number }[];
}

const STATUS_COLOR: Record<string, string> = {
  ok: '#f3efe6',
  muted: '#d9735f',
  buzz: '#e9b872',
  silent: '#6f7378',
};

// The horizontal board is the main stage: it reads like the guitar lying in
// front of you, so string status and the shape live in one place.
export const HorizontalFretboard: React.FC<Props> = ({ chord, stringStatus = [], anchorFingers = [] }) => {
  const w = 1000;
  const h = 220;
  const labelX = 30;
  const boardLeft = 62;
  const boardRight = w - 16;
  const boardWidth = boardRight - boardLeft;
  const topY = 34;
  const bottomY = 182;
  const rowGap = (bottomY - topY) / 5;
  const frets = 5;
  const fretW = boardWidth / frets;

  const rowY = (stringIndex: number) => bottomY - stringIndex * rowGap;
  const fretX = (fret: number) => boardLeft + (fret - 0.5) * fretW;
  const gauge = (stringIndex: number) => 1.5 + (5 - stringIndex) * 0.42;

  return (
    <svg viewBox={`0 0 ${w} ${h}`} className="w-full h-auto" role="img" aria-label="Fretboard">
      <defs>
        <linearGradient id="board" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor="#1b1f24" />
          <stop offset="100%" stopColor="#111418" />
        </linearGradient>
      </defs>

      <rect x={boardLeft} y={topY - 12} width={boardWidth} height={bottomY - topY + 24} rx={10} fill="url(#board)" />

      {/* inlays */}
      {[3, 5].map((f) => (
        <circle key={f} cx={boardLeft + (f - 0.5) * fretW} cy={(topY + bottomY) / 2} r={3.2} fill="#3a4048" />
      ))}

      {/* fret wires */}
      {Array.from({ length: frets + 1 }).map((_, i) => (
        <line
          key={`f${i}`}
          x1={boardLeft + i * fretW}
          x2={boardLeft + i * fretW}
          y1={topY - 12}
          y2={bottomY + 12}
          stroke={i === 0 ? '#5a616a' : '#2e333a'}
          strokeWidth={i === 0 ? 3 : 1}
        />
      ))}

      {/* strings */}
      {STRING_NAMES.map((_, i) => {
        const status = stringStatus[i] ?? 'ok';
        const color = STATUS_COLOR[status] ?? '#f3efe6';
        const muted = chord?.diagram.frets[i] === -1;
        return (
          <line
            key={`s${i}`}
            x1={boardLeft}
            x2={boardRight}
            y1={rowY(i)}
            y2={rowY(i)}
            stroke={muted ? '#33383f' : color}
            strokeOpacity={muted ? 0.6 : status === 'ok' ? 0.78 : 1}
            strokeWidth={gauge(i)}
            strokeDasharray={muted ? '4 6' : undefined}
          />
        );
      })}

      {/* string names */}
      {STRING_NAMES.map((name, i) => (
        <text
          key={`l${i}`}
          x={labelX}
          y={rowY(i) + 4}
          textAnchor="middle"
          fontSize={11}
          fill={stringStatus[i] && stringStatus[i] !== 'ok' ? STATUS_COLOR[stringStatus[i]] : '#6f7378'}
        >
          {['E', 'A', 'D', 'G', 'B', 'e'][i]}
        </text>
      ))}

      {/* fret numbers */}
      {Array.from({ length: frets }).map((_, i) => (
        <text
          key={`fn${i}`}
          x={boardLeft + (i + 0.5) * fretW}
          y={bottomY + 26}
          textAnchor="middle"
          fontSize={9}
          fill="#6b727c"
        >
          {i + 1}
        </text>
      ))}

      {/* the shape */}
      {chord?.diagram.frets.map((fret, i) => {
        if (fret <= 0) return null;
        const cx = fretX(fret);
        const cy = rowY(i);
        const anchor = anchorFingers.some((a) => a.string_index === i && a.fret === fret);
        return (
          <g key={`d${i}`}>
            {anchor && <circle cx={cx} cy={cy} r={18} fill="none" stroke="#e9b872" strokeWidth={1} opacity={0.45} />}
            <circle cx={cx} cy={cy} r={13} fill={anchor ? '#e9b872' : '#f3efe6'} />
            <text x={cx} y={cy + 4} textAnchor="middle" fontSize={11} fontWeight={700} fill="#0a0b0d">
              {chord.diagram.fingers[i] || ''}
            </text>
          </g>
        );
      })}

      {/* open / muted markers at the nut */}
      {chord?.diagram.frets.map((fret, i) => {
        if (fret > 0) return null;
        const x = boardLeft - 14;
        const y = rowY(i);
        if (fret < 0) {
          return (
            <g key={`x${i}`} stroke="#d9735f" strokeWidth={1.6} strokeLinecap="round" opacity={0.85}>
              <line x1={x - 4} y1={y - 4} x2={x + 4} y2={y + 4} />
              <line x1={x + 4} y1={y - 4} x2={x - 4} y2={y + 4} />
            </g>
          );
        }
        return <circle key={`o${i}`} cx={x} cy={y} r={4.5} fill="none" stroke="#6f7378" strokeWidth={1.3} />;
      })}
    </svg>
  );
};
