import { CHORD_LIBRARY, ChordData, LESSON_SEQUENCE } from './chords';
import { ApiChord, ApiStep } from './api';

// The server owns the load-bearing facts about a chord (which frets, which
// strings ring, which notes sound). This module merges those with the
// presentation-only material already in chords.ts (subtitle voice, strumming
// pattern, reminder) so there is exactly one source of truth for the shape.

export const STRING_NAMES = ['low E', 'A', 'D', 'G', 'B', 'high e'] as const;
export const FINGER_NAMES = ['', 'index', 'middle', 'ring', 'pinky'] as const;

export const PITCH_CLASSES = [
  'C', 'C#', 'D', 'D#', 'E', 'F', 'F#', 'G', 'G#', 'A', 'A#', 'B',
] as const;

export interface Placement {
  finger: number;
  fingerName: string;
  string: number;
  stringName: string;
  fret: number;
}

export interface Chord extends ChordData {
  pitchClasses: number[];
  mutedStrings: number[];
  placements: Placement[];
  displayName: string;
}

function shortName(displayName: string): string {
  const [root, quality] = displayName.split(' ');
  return quality && quality.toLowerCase().startsWith('m') ? `${root}m` : root;
}

function placementsFrom(frets: number[], fingers: number[]): Placement[] {
  const out: Placement[] = [];
  frets.forEach((fret, i) => {
    if (fret <= 0) return;
    out.push({
      finger: fingers[i] ?? 0,
      fingerName: FINGER_NAMES[fingers[i] ?? 0] || 'first',
      string: i,
      stringName: STRING_NAMES[i],
      fret,
    });
  });
  return out.sort((a, b) => a.fret - b.fret || a.string - b.string);
}

function subtitleFor(frets: number[]): string {
  const muted = frets.filter((f) => f < 0).length;
  if (muted === 0) return 'Strum all six strings';
  const names = frets
    .map((f, i) => (f < 0 ? STRING_NAMES[i] : null))
    .filter(Boolean)
    .join(' and ');
  return `Strum ${6 - muted} strings · mute the ${names}`;
}

// buildCatalog merges the server's chord table with the local presentation
// data. Any chord the server does not know is dropped rather than rendered
// from a stale local copy.
export function buildCatalog(apiChords: ApiChord[]): Record<string, Chord> {
  const out: Record<string, Chord> = {};
  for (const c of apiChords) {
    const presentation = CHORD_LIBRARY[c.id];
    const base: ChordData =
      presentation ??
      ({
        id: c.id,
        name: c.display_name,
        letter: shortName(c.display_name),
        subtitle: subtitleFor(c.frets),
        fingerPlacements: [],
        diagram: { frets: c.frets, fingers: c.fingers },
        strummingPattern: { name: 'Steady 4/4', meter: '4/4', beats: [] },
        reminder: 'Place each finger, then strum once.',
        notes: c.notes,
      } as ChordData);

    out[c.id] = {
      ...base,
      id: c.id,
      name: c.display_name,
      displayName: c.display_name,
      letter: shortName(c.display_name),
      subtitle: subtitleFor(c.frets),
      diagram: { frets: c.frets, fingers: c.fingers },
      notes: c.notes,
      pitchClasses: c.pitch_classes,
      mutedStrings: c.muted_strings,
      placements: placementsFrom(c.frets, c.fingers),
    };
  }
  return out;
}

// orderedChordIds returns the eight chords in a stable teaching-friendly order.
export function orderedChordIds(catalog: Record<string, Chord>): string[] {
  const preferred = [...LESSON_SEQUENCE];
  const rest = Object.keys(catalog).filter((id) => !preferred.includes(id));
  return [...preferred.filter((id) => catalog[id]), ...rest];
}

export function stepLabel(step: ApiStep | undefined, catalog: Record<string, Chord>): string {
  if (!step) return 'Getting ready';
  const chord = catalog[step.target_chord];
  if (step.exercise === 'chord_transition' && step.second_chord) {
    const second = catalog[step.second_chord];
    return `${chord?.displayName ?? step.target_chord} to ${second?.displayName ?? step.second_chord}`;
  }
  return chord?.displayName ?? step.target_chord;
}
