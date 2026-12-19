'use client';

// Types and transport for Zeplin's practice API.
//
// One shape describes the whole screen: curriculum position, chord shape,
// what the engine heard, the coaching line, the score and the measured
// latency. The UI renders from it and holds no second copy that could drift.

export interface StepInfo {
  id: number;
  index: number;
  total: number;
  name: string;
  exercise: string;
  target_chord: string;
  second_chord?: string;
  reps_to_advance: number;
}

export interface CoachLine {
  id: string;
  kind: string;
  stage: number;
  text: string;
  reason?: string;
  at_ms: number;
}

export interface SessionStats {
  strums: number;
  clean: number;
  accuracy: number;
  best_transition_ms: number;
  last_transition_ms: number;
  mistakes?: Record<string, number>;
  seconds_practicing: number;
}

export interface LatencyStats {
  last_decision_ms: number;
  p50_decision_ms: number;
  p95_decision_ms: number;
  samples: number;
}

export interface TransitionStats {
  from_chord: string;
  to_chord: string;
  last_ms: number;
  best_ms: number;
  avg_ms: number;
  attempts: number;
}

export interface LessonState {
  version: number;
  event_id: string;
  event: string;
  session_id?: string;
  mode?: string;
  speech_active?: boolean;
  target_chord: string;
  target_frets?: number[];
  current_streak: number;
  feedback_text: string;
  string_status: string[];
  anchor_fingers?: { string_index: number; fret: number }[];
  experimental_per_string?: boolean;
  step?: StepInfo;
  detected_chord?: string;
  confidence?: number;
  runner_up_chord?: string;
  runner_up_score?: number;
  chroma?: number[];
  inversion?: boolean;
  bass_note?: string;
  coach?: CoachLine;
  stats?: SessionStats;
  latency?: LatencyStats;
  tuning?: { offset_cents: number; calibrated: boolean };
  transition?: TransitionStats;
  complete?: boolean;
}

export interface Features {
  livekit: boolean;
  stt: boolean;
  tts: boolean;
  llm: boolean;
  per_string_diagnostics?: boolean;
}

export interface StatusResponse {
  features: Features;
  missing_keys?: string[];
  mode: 'local' | 'livekit';
  api_version: number;
  barge_in?: { rms_dbfs: number; confidence: number };
  voice_note?: string;
}

export interface ApiChord {
  id: string;
  name: string;
  display_name: string;
  root: number;
  pitch_classes: number[];
  frets: number[];
  fingers: number[];
  muted_strings: number[];
  notes: string[];
}

export interface ApiStep {
  id: number;
  index: number;
  name: string;
  exercise: string;
  target_chord: string;
  second_chord?: string;
  reps_to_advance: number;
}

export interface ChordEventPayload {
  version: number;
  event_id: string;
  event: 'chord_detected';
  onset_ms: number;
  timestamp_ms: number;
  detected_chord: string;
  bass_note: string;
  bass_hz: number;
  confidence: number;
  runner_up_chord?: string;
  runner_up_score?: number;
  chroma?: number[];
  inversion: boolean;
  tuning_offset_cents: number;
  rms_dbfs: number;
  spectral_centroid_hz: number;
  harmonic_ratio: number;
  string_band_energy: number[];
  string_buzz_ratio: number[];
  string_broadband_energy: number[];
}

async function getJSON<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    ...init,
    headers: { 'Content-Type': 'application/json', ...(init?.headers || {}) },
  });
  if (!res.ok) {
    const detail = await res.text().catch(() => '');
    throw new Error(`${init?.method || 'GET'} ${url} failed (${res.status}) ${detail.slice(0, 180)}`);
  }
  return (await res.json()) as T;
}

export const api = {
  status: () => getJSON<StatusResponse>('/api/status'),
  chords: () => getJSON<{ chords: ApiChord[] }>('/api/chords'),
  curriculum: () => getJSON<{ steps: ApiStep[] }>('/api/curriculum'),
  startSession: (student = 'student-1') =>
    getJSON<{ session_id: string; mode: string; features: Features; state: LessonState }>(
      '/api/session',
      { method: 'POST', body: JSON.stringify({ student }) }
    ),
  strum: (sessionId: string, evt: ChordEventPayload) =>
    getJSON<LessonState>(`/api/session/${encodeURIComponent(sessionId)}/strum`, {
      method: 'POST',
      body: JSON.stringify(evt),
    }),
  setTarget: (sessionId: string, chord: string) =>
    getJSON<LessonState>(`/api/session/${encodeURIComponent(sessionId)}/target`, {
      method: 'POST',
      body: JSON.stringify({ chord }),
    }),
  next: (sessionId: string) =>
    getJSON<LessonState>(`/api/session/${encodeURIComponent(sessionId)}/next`, { method: 'POST' }),
  end: (sessionId: string) =>
    getJSON<{ summary: SessionStats; state: LessonState }>(
      `/api/session/${encodeURIComponent(sessionId)}/end`,
      { method: 'POST' }
    ),
  metrics: () =>
    getJSON<{ latency: LatencyStats; events: Record<string, number>; tts: Record<string, number> }>(
      '/api/metrics'
    ),
};
