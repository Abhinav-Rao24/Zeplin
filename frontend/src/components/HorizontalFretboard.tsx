'use client';

import React from 'react';
import { ChordData } from '@/lib/chords';

export interface AnchorFinger {
  string_index: number;
  fret: number;
}

interface Props {
  chord: ChordData | null;
  stringStatus?: string[];
  anchorFingers?: AnchorFinger[];
  isBlank?: boolean;
}

export const HorizontalFretboard: React.FC<Props> = ({
  chord,
  stringStatus = [],
  anchorFingers = [],
  isBlank = false,
}) => {
  // SVG dimensions for wide, balanced aspect ratio
  const svgWidth = 1000;
  const svgHeight = 210;

  // Layout zones
  // Left: string labels (E, B, G, D, A, E)
  // White fretboard starts after string labels
  const labelX = 26;
  const boardStartX = 56;
  const boardEndX = svgWidth - 14;
  const boardWidth = boardEndX - boardStartX;

  const topStringY = 32;
  const bottomStringY = 172;
  const stringSpanY = bottomStringY - topStringY;
  const numStrings = 6;
  const stringSpacing = stringSpanY / (numStrings - 1); // 28px

  const numFrets = 5;
  const fretWidth = boardWidth / numFrets;

  // Strings from high e (top, row 0) to low E (bottom, row 5)
  const stringNames = ['E', 'B', 'G', 'D', 'A', 'E'];
  // Gauges: row 0 (high e) is 1.6px, row 5 (low E) is 3.8px
  const stringGauges = [1.6, 2.0, 2.4, 2.8, 3.3, 3.8];

  // Inlay marker dots at frets 3 and 5 (between string row 2 and 3)
  const inlayFrets = [3, 5];
  const inlayY = topStringY + 2.5 * stringSpacing;

  const getStringY = (stringIndex: number) => {
    // stringIndex: 0 = low E, 5 = high e
    const row = 5 - stringIndex;
    return topStringY + row * stringSpacing;
  };

  const getNutMarker = (stringIndex: number): 'O' | 'X' | null => {
    if (isBlank || !chord) return null;
    const f = chord.diagram.frets[stringIndex];
    if (f === -1) return 'X';
    if (f === 0) return 'O';
    return null;
  };

  return (
    <div className="w-full select-none flex items-center justify-center">
      <svg
        viewBox={`0 0 ${svgWidth} ${svgHeight}`}
        className="w-full h-auto drop-shadow-md"
        xmlns="http://www.w3.org/2000/svg"
      >
        <defs>
          {/* Finger marker soft cyan drop shadow */}
          <filter id="cyanGlow" x="-30%" y="-30%" width="160%" height="160%">
            <feDropShadow dx="0" dy="4" stdDeviation="5" floodColor="#38bdf8" floodOpacity="0.45" />
          </filter>
        </defs>

        {/* ── Fret Numbers above fretboard ──────────────────────────── */}
        {Array.from({ length: numFrets }).map((_, i) => {
          const fretNum = i + 1;
          const cx = boardStartX + (fretNum - 0.5) * fretWidth;
          return (
            <text
              key={`fret-num-${fretNum}`}
              x={cx}
              y={topStringY - 18}
              textAnchor="middle"
              dominantBaseline="central"
              fontSize="12"
              fontWeight="600"
              fontFamily="system-ui, -apple-system, sans-serif"
              fill="#64748b"
            >
              {fretNum}
            </text>
          );
        })}

        {/* ── White Fretboard Slat (as in reference image) ──────────── */}
        <rect
          x={boardStartX}
          y={topStringY - 12}
          width={boardWidth}
          height={stringSpanY + 24}
          rx={10}
          fill="#FFFFFF"
        />

        {/* ── Vertical Fret Wire Lines (Cyan) ───────────────────────── */}
        {Array.from({ length: numFrets }).map((_, i) => {
          const fretNum = i + 1;
          const x = boardStartX + fretNum * fretWidth;
          return (
            <line
              key={`fret-wire-${fretNum}`}
              x1={x}
              y1={topStringY - 12}
              x2={x}
              y2={bottomStringY + 12}
              stroke="#38bdf8"
              strokeWidth="1.5"
            />
          );
        })}

        {/* ── Nut Bar on left edge of white fretboard (Solid Black) ── */}
        <line
          x1={boardStartX + 2}
          y1={topStringY - 12}
          x2={boardStartX + 2}
          y2={bottomStringY + 12}
          stroke="#0f172a"
          strokeWidth="4"
          strokeLinecap="round"
        />

        {/* ── Inlay Dots (soft light cyan on frets 3 and 5) ─────────── */}
        {inlayFrets.map((fret) => {
          const cx = boardStartX + (fret - 0.5) * fretWidth;
          return (
            <circle
              key={`inlay-dot-${fret}`}
              cx={cx}
              cy={inlayY}
              r={4}
              fill="#bae6fd"
            />
          );
        })}

        {/* ── 6 Guitar Strings (Horizontal) ─────────────────────────── */}
        {Array.from({ length: numStrings }).map((_, row) => {
          const stringIndex = 5 - row;
          const y = topStringY + row * stringSpacing;
          const gauge = stringGauges[row];
          const isMutedIssue = stringStatus[stringIndex] === 'muted';
          const stringName = stringNames[row];
          const marker = getNutMarker(stringIndex);

          return (
            <g key={`string-row-${row}`}>
              {/* String Name in Cyan outside the white board on left */}
              <text
                x={labelX}
                y={y}
                dominantBaseline="central"
                textAnchor="middle"
                fontSize="13"
                fontWeight="700"
                fontFamily="system-ui, -apple-system, sans-serif"
                fill="#38bdf8"
              >
                {stringName}
              </text>

              {/* String Wire running horizontally across white board */}
              <line
                x1={boardStartX + 2}
                y1={y}
                x2={boardEndX}
                y2={y}
                stroke={isMutedIssue ? '#f59e0b' : '#94a3b8'}
                strokeWidth={gauge}
                strokeLinecap="butt"
              />

              {/* Subtle Open string indicator dot or symbol near nut */}
              {marker === 'O' && (
                <circle
                  cx={boardStartX + 12}
                  cy={y}
                  r={3.5}
                  fill="none"
                  stroke="#38bdf8"
                  strokeWidth="1.5"
                  opacity={0.7}
                />
              )}
            </g>
          );
        })}

        {/* ── Finger Position Markers (Matching Reference Image) ───── */}
        {!isBlank &&
          chord &&
          chord.fingerPlacements.map((fp) => {
            if (fp.fret <= 0 || fp.fret > numFrets) return null;

            // Center of fret column
            const cx = boardStartX + (fp.fret - 0.5) * fretWidth;
            const cy = getStringY(fp.stringIndex);
            const isMutedIssue = stringStatus[fp.stringIndex] === 'muted';
            const isAnchor = anchorFingers.some(
              (a) => a.string_index === fp.stringIndex && a.fret === fp.fret
            );

            return (
              <g key={`finger-${fp.fingerNumber}-${fp.stringIndex}-${fp.fret}`}>
                {/* Anchor outer ring for planted fingers across transitions */}
                {isAnchor && !isMutedIssue && (
                  <circle
                    cx={cx}
                    cy={cy}
                    r={23}
                    fill="none"
                    stroke="#10b981"
                    strokeWidth="2.5"
                    strokeDasharray="4 3"
                  />
                )}

                {/* Glowing Blue/Cyan Finger Badge */}
                <circle
                  cx={cx}
                  cy={cy}
                  r={18}
                  fill={isMutedIssue ? '#fef3c7' : isAnchor ? '#d1fae5' : '#e0f2fe'}
                  stroke={isMutedIssue ? '#f59e0b' : isAnchor ? '#10b981' : '#38bdf8'}
                  strokeWidth="2.5"
                  filter="url(#cyanGlow)"
                />

                {/* Clear Finger Number Inside Badge */}
                <text
                  x={cx}
                  y={cy}
                  textAnchor="middle"
                  dominantBaseline="central"
                  fill={isMutedIssue ? '#b45309' : isAnchor ? '#047857' : '#0284c7'}
                  fontSize="14"
                  fontWeight="800"
                  fontFamily="system-ui, -apple-system, sans-serif"
                >
                  {fp.fingerNumber}
                </text>
              </g>
            );
          })}
      </svg>
    </div>
  );
};
