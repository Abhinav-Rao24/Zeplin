'use client';

import { useState, useEffect, useRef, useCallback } from 'react';
import * as LiveKit from 'livekit-client';

export interface AnchorFinger {
  string_index: number;
  fret: number;
}

export interface FeatureAvailability {
  livekit: boolean;
  stt: boolean;
  tts: boolean;
  llm: boolean;
  per_string_diagnostics?: boolean;
}

export const DEV_AUDIO_FILE_MODE =
  process.env.NODE_ENV === 'development' &&
  process.env.NEXT_PUBLIC_DEV_AUDIO_FILE === 'true';

export interface DevWorkletEvent {
  id: number;
  onset_ms: number;
  detected_chord: string;
  confidence: number;
  bass_note: string;
}

export interface GuitarAudioState {
  connected: boolean;
  agentState: 'disconnected' | 'listening' | 'thinking' | 'speaking';
  targetChord: string;
  detectedChord: string;
  confidence: number;
  inversion: boolean;
  streak: number;
  feedbackText: string;
  userSpeech?: string;
  stringStatus: string[];
  anchorFingers: AnchorFinger[];
  features: FeatureAvailability;
  experimentalPerString: boolean;
  devWorkletEvents: DevWorkletEvent[];
}

export function useGuitarAudio() {
  const [state, setState] = useState<GuitarAudioState>({
    connected: false,
    agentState: 'disconnected',
    targetChord: 'E_Minor',
    detectedChord: '',
    confidence: 0,
    inversion: false,
    streak: 0,
    feedbackText: 'Welcome to Zeplin. Strum your guitar or talk to me!',
    userSpeech: '',
    stringStatus: ['ok', 'ok', 'ok', 'ok', 'ok', 'ok'],
    anchorFingers: [],
    features: { livekit: true, stt: true, tts: true, llm: true, per_string_diagnostics: false },
    experimentalPerString: false,
    devWorkletEvents: [],
  });

  useEffect(() => {
    fetch('/api/status')
      .then((r) => (r.ok ? r.json() : null))
      .then((data) => {
        if (data?.features) {
          setState((prev) => ({
            ...prev,
            features: data.features,
            experimentalPerString: Boolean(data.features.per_string_diagnostics),
          }));
        }
      })
      .catch(() => {});
  }, []);

  const roomRef = useRef<LiveKit.Room | null>(null);
  const audioCtxRef = useRef<AudioContext | null>(null);
  const dspNodeRef = useRef<AudioWorkletNode | null>(null);
  const localTrackRef = useRef<LiveKit.LocalAudioTrack | null>(null);
  const recognitionRef = useRef<{ stop: () => void } | null>(null);
  const bufferSourceRef = useRef<AudioBufferSourceNode | null>(null);
  const mediaDestRef = useRef<MediaStreamAudioDestinationNode | null>(null);
  const devEventSeqRef = useRef(0);
  const [devAudioPlaying, setDevAudioPlaying] = useState(false);

  const startSession = useCallback(async () => {
    try {
      // 1. AudioContext at 48kHz for local DSP chord recognition
      const audioCtx = new AudioContext({ sampleRate: 48000, latencyHint: 'interactive' });
      audioCtxRef.current = audioCtx;
      if (audioCtx.state === 'suspended') await audioCtx.resume();

      let micStream: MediaStream | null = null;
      if (DEV_AUDIO_FILE_MODE) {
        // Dev-only audio file mode: replace microphone with MediaStreamAudioDestinationNode
        const mediaDest = audioCtx.createMediaStreamDestination();
        mediaDestRef.current = mediaDest;
        micStream = mediaDest.stream;
      } else {
        // Acquire raw mic via getUserMedia so the track stays alive the whole time.
        // echoCancellation and noiseSuppression MUST be false: WebRTC AEC treats
        // acoustic resonance, prolonged guitar sustain, and chords played through speakers as echo.
        micStream = await navigator.mediaDevices.getUserMedia({
          audio: {
            echoCancellation: false,
            noiseSuppression: false,
            autoGainControl: true,
            sampleRate: 48000,
          },
        });
      }

      const rawTrack = micStream.getAudioTracks()[0];
      // Wrap in a LiveKit LocalAudioTrack (userProvidedTrack=true means LiveKit won't stop it)
      const localAudioTrack = new LiveKit.LocalAudioTrack(rawTrack, undefined, true);
      localTrackRef.current = localAudioTrack;

      // 2. Feed the audio graph into the DSP worklet
      try {
        await audioCtx.audioWorklet.addModule('/worklet/guitar-dsp-processor.js');
        const dspNode = new AudioWorkletNode(audioCtx, 'guitar-dsp-processor', {
          numberOfInputs: 1,
          numberOfOutputs: 1,
          channelCount: 1,
        });
        dspNodeRef.current = dspNode;

        // Connect through a zero-gain node to destination so Chrome's audio engine
        // continuously pulls processing quantums through the worklet
        const silentGain = audioCtx.createGain();
        silentGain.gain.value = 0;
        if (!DEV_AUDIO_FILE_MODE) {
          const source = audioCtx.createMediaStreamSource(micStream);
          source.connect(dspNode);
        }
        dspNode.connect(silentGain);
        silentGain.connect(audioCtx.destination);

        const lastSentRef = { chord: '', time: 0 };

        dspNode.port.onmessage = (e) => {
          const msg = e.data;
          if (msg.event === 'chord_detected') {
            console.log(
              `[Guitar DSP] onset_ms=${msg.onset_ms} detected_chord=${msg.detected_chord} confidence=${Number(msg.confidence).toFixed(2)} bass=${msg.bass_note}`
            );
            setState((prev) => ({
              ...prev,
              detectedChord: msg.detected_chord,
              confidence: msg.confidence,
              inversion: msg.inversion,
              devWorkletEvents: DEV_AUDIO_FILE_MODE
                ? [
                    ...prev.devWorkletEvents,
                    {
                      id: ++devEventSeqRef.current,
                      onset_ms: Number(msg.onset_ms) || 0,
                      detected_chord: String(msg.detected_chord || ''),
                      confidence: Number(msg.confidence) || 0,
                      bass_note: String(msg.bass_note || ''),
                    },
                  ]
                : prev.devWorkletEvents,
            }));

            // ── DataChannel Throttling ──────────────────────────────────────────
            // Avoid saturating WebRTC DataChannel: only dispatch if either:
            // 1. The detected chord changed, OR
            // 2. At least 250ms have elapsed since the last transmission
            const now = Date.now();
            const chordChanged = msg.detected_chord !== lastSentRef.chord;
            const timeElapsed = now - lastSentRef.time >= 250;

            if ((chordChanged || timeElapsed) && roomRef.current && roomRef.current.state === LiveKit.ConnectionState.Connected) {
              lastSentRef.chord = msg.detected_chord;
              lastSentRef.time = now;
              try {
                roomRef.current.localParticipant.publishData(
                  new TextEncoder().encode(JSON.stringify(msg)),
                  { reliable: true }
                );
                console.log('[DataChannel] Dispatched chord to Go core:', msg.detected_chord);
              } catch (err) {
                console.error('DataChannel publish failed:', err);
              }
            }
          }
        };
        dspNode.port.start();
      } catch (dspErr) {
        console.warn('AudioWorklet registration notice:', dspErr);
      }

      // 4. Fetch token from Go backend
      let token = '';
      let livekitUrl = 'ws://localhost:7880';
      try {
        const res = await fetch('/api/token?identity=student-1');
        if (res.ok) {
          const data = await res.json();
          token = data.token;
          livekitUrl = data.url || livekitUrl;
          if (data.features) {
            setState((prev) => ({ ...prev, features: data.features }));
          }
        }
      } catch (e) {
        console.warn('Backend /api/token not reached:', e);
      }

      if (token) {
        const room = new LiveKit.Room({
          adaptiveStream: true,
          dynacast: true,
        });
        roomRef.current = room;

        room.on(LiveKit.RoomEvent.Connected, async () => {
          setState((prev) => ({
            ...prev,
            connected: true,
            agentState: 'listening',
            feedbackText: 'Zeplin connected. Strum your guitar or talk to me!',
          }));

          // Publish the local audio track
          try {
            await room.localParticipant.publishTrack(localAudioTrack, { name: 'student-audio' });
            console.log('[LiveKit] Student audio track published to room.');
          } catch (pubErr) {
            console.error('Failed to publish audio track:', pubErr);
          }

          // Unlock browser audio playback (required by Chrome/Edge autoplay policy)
          room.startAudio().catch((err) => {
            console.warn('[LiveKit] room.startAudio() deferred until user gesture:', err);
          });

          // Single handshake with target chord
          setTimeout(() => {
            try {
              room.localParticipant.publishData(
                new TextEncoder().encode(
                  JSON.stringify({ event: 'student_connected', chord: 'E_Minor' })
                ),
                { reliable: true }
              );
            } catch (e) {
              console.error('Handshake publish error:', e);
            }
          }, 250);
        });

        // Attach agent voice track (Deepgram TTS via LiveKit)
        room.on(LiveKit.RoomEvent.TrackSubscribed, (track: LiveKit.RemoteTrack) => {
          if (track.kind === LiveKit.Track.Kind.Audio) {
            const el = track.attach() as HTMLAudioElement;
            el.autoplay = true;
            el.muted = false;
            el.volume = 1.0;
            el.dataset.zeplinAudio = 'true';
            document.body.appendChild(el);
            el.play().catch((err) => {
              console.warn('[LiveKit] Audio play() blocked; calling room.startAudio():', err);
              room.startAudio().catch(() => {});
            });
            console.log('[LiveKit] Agent audio track attached to DOM and playing.');
          }
        });

        room.on(LiveKit.RoomEvent.TrackUnsubscribed, (track: LiveKit.RemoteTrack) => {
          if (track.kind === LiveKit.Track.Kind.Audio) {
            track.detach().forEach((el) => el.remove());
          }
        });

        room.on(LiveKit.RoomEvent.Disconnected, () => {
          setState((prev) => ({ ...prev, connected: false, agentState: 'disconnected' }));
        });

        // DataChannel updates from Go orchestrator
        room.on(LiveKit.RoomEvent.DataReceived, (payload: Uint8Array) => {
          try {
            const text = new TextDecoder().decode(payload);
            const msg = JSON.parse(text);
            if (msg.event === 'lesson_state_update') {
              const fb = msg.feedback_text || '';
              setState((prev) => ({
                ...prev,
                targetChord: msg.target_chord || prev.targetChord,
                streak: msg.current_streak ?? prev.streak,
                feedbackText: fb || prev.feedbackText,
                stringStatus: msg.string_status || prev.stringStatus,
                anchorFingers: msg.anchor_fingers || [],
                experimentalPerString: msg.experimental_per_string ?? prev.experimentalPerString,
                agentState: fb ? 'speaking' : 'listening',
              }));

              if (Array.isArray(msg.target_frets) && msg.target_frets.length === 6 && dspNodeRef.current) {
                dspNodeRef.current.port.postMessage({
                  type: 'set_target_frets',
                  frets: msg.target_frets,
                });
              }

              if (fb) {
                // Inform AudioWorklet that agent is speaking to raise speaker bleed rejection threshold
                if (dspNodeRef.current) {
                  dspNodeRef.current.port.postMessage({ type: 'set_agent_state', state: 'speaking' });
                }
                setTimeout(() => {
                  setState((prev) => ({ ...prev, agentState: 'listening' }));
                  if (dspNodeRef.current) {
                    dspNodeRef.current.port.postMessage({ type: 'set_agent_state', state: 'listening' });
                  }
                }, 4000);
              }
            }
          } catch (err) {
            console.error('DataChannel parse error:', err);
          }
        });

        await room.connect(livekitUrl, token);
      } else {
        setState((prev) => ({
          ...prev,
          connected: true,
          agentState: 'listening',
          feedbackText: 'Listening for your chords (standalone mode)...',
        }));
      }

      // Note: Browser SpeechRecognition is intentionally not used here.
      // It conflicts with our getUserMedia mic stream on Chrome/Windows.
      // All speech-to-text is handled server-side by Deepgram STT via the
      // LiveKit audio track, which fires transcript callbacks and routes them
      // through the orchestrator brain via orch.HandleSpeech.
      console.log('[Zeplin] Mic active. Speaking into Deepgram STT via LiveKit RTP pipeline.');
    } catch (err) {
      console.error('Failed to start guitar session:', err);
      setState((prev) => ({
        ...prev,
        connected: false,
        feedbackText: 'Microphone access denied. Please click to allow mic permissions.',
      }));
    }
  }, []);

  const stopAudioFile = useCallback(() => {
    if (bufferSourceRef.current) {
      try {
        bufferSourceRef.current.stop();
        bufferSourceRef.current.disconnect();
      } catch {}
      bufferSourceRef.current = null;
    }
    setDevAudioPlaying(false);
  }, []);

  const playAudioFile = useCallback(
    async (file: File) => {
      if (!DEV_AUDIO_FILE_MODE) return;
      if (!audioCtxRef.current || !dspNodeRef.current) {
        await startSession();
      }
      const audioCtx = audioCtxRef.current;
      const dspNode = dspNodeRef.current;
      if (!audioCtx || !dspNode) {
        console.error('[DevAudio] AudioContext or DSP worklet not initialized');
        return;
      }
      if (audioCtx.state === 'suspended') {
        await audioCtx.resume();
      }

      stopAudioFile();
      setState((prev) => ({ ...prev, devWorkletEvents: [] }));

      const arrayBuf = await file.arrayBuffer();
      const audioBuffer = await audioCtx.decodeAudioData(arrayBuf);
      const bufSource = audioCtx.createBufferSource();
      bufSource.buffer = audioBuffer;
      bufSource.connect(dspNode);
      if (mediaDestRef.current) {
        bufSource.connect(mediaDestRef.current);
      }
      bufSource.onended = () => {
        if (bufferSourceRef.current === bufSource) {
          bufferSourceRef.current = null;
          setDevAudioPlaying(false);
        }
      };
      bufferSourceRef.current = bufSource;
      setDevAudioPlaying(true);
      bufSource.start(0);
      console.log(`[DevAudio] Playing ${file.name} (${audioBuffer.duration.toFixed(2)}s @ ${audioBuffer.sampleRate}Hz)`);
    },
    [startSession, stopAudioFile]
  );

  const endSession = useCallback(() => {
    stopAudioFile();
    if (recognitionRef.current) {
      try {
        recognitionRef.current.stop();
      } catch {}
      recognitionRef.current = null;
    }
    if (localTrackRef.current) {
      localTrackRef.current.stop();
      localTrackRef.current = null;
    }
    if (roomRef.current) {
      roomRef.current.disconnect();
      roomRef.current = null;
    }
    document.querySelectorAll('audio[data-zeplin-audio="true"]').forEach((el) => el.remove());
    if (audioCtxRef.current) {
      audioCtxRef.current.close();
      audioCtxRef.current = null;
    }
    setState((prev) => ({
      ...prev,
      connected: false,
      agentState: 'disconnected',
      userSpeech: '',
      feedbackText: 'Session stopped. Click below to start practicing.',
    }));
    setIsMicMuted(false);
  }, []);

  const [isMicMuted, setIsMicMuted] = useState(false);

  const toggleMic = useCallback(async () => {
    if (!localTrackRef.current) return;
    const currentlyMuted = localTrackRef.current.isMuted;
    if (currentlyMuted) {
      await localTrackRef.current.unmute();
      setIsMicMuted(false);
      console.log('[LiveKit] Microphone unmuted.');
    } else {
      await localTrackRef.current.mute();
      setIsMicMuted(true);
      console.log('[LiveKit] Microphone muted.');
    }
  }, []);

  // Web Audio Chord Synthesizer ("Repeat" chord audio)
  const playChordAudio = useCallback((notes: string[]) => {
    try {
      const ctx = new (window.AudioContext ||
        (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext)();
      const noteFreqs: Record<string, number> = {
        E2: 82.41,
        A2: 110.0,
        D3: 146.83,
        G3: 196.0,
        B3: 246.94,
        E4: 329.63,
        G2: 98.0,
        B2: 123.47,
        C3: 130.81,
        C4: 261.63,
        G4: 392.0,
        F4: 349.23,
        'F#4': 369.99,
        'C#4': 277.18,
        'G#3': 207.65,
      };

      notes.forEach((note, i) => {
        const freq = noteFreqs[note] || 220;
        const osc = ctx.createOscillator();
        const gain = ctx.createGain();

        osc.type = 'triangle';
        osc.frequency.setValueAtTime(freq, ctx.currentTime);

        const startTime = ctx.currentTime + i * 0.04; // strum sweep
        const duration = 1.4;

        gain.gain.setValueAtTime(0, startTime);
        gain.gain.linearRampToValueAtTime(0.18, startTime + 0.02);
        gain.gain.exponentialRampToValueAtTime(0.001, startTime + duration);

        osc.connect(gain);
        gain.connect(ctx.destination);

        osc.start(startTime);
        osc.stop(startTime + duration);
      });
    } catch (e) {
      console.error('Failed to play chord audio:', e);
    }
  }, []);

  const changeTargetChord = useCallback((chordId: string) => {
    setState((prev) => ({
      ...prev,
      targetChord: chordId,
      streak: 0,
      agentState: 'listening',
      feedbackText: `Target changed to ${chordId.replace('_', ' ')}. Strum cleanly when ready.`,
    }));

    if (roomRef.current && roomRef.current.state === LiveKit.ConnectionState.Connected) {
      try {
        roomRef.current.localParticipant.publishData(
          new TextEncoder().encode(JSON.stringify({ event: 'set_target_chord', chord: chordId })),
          { reliable: true }
        );
      } catch (e) {
        console.error('Failed to set target chord:', e);
      }
    }
  }, []);

  useEffect(() => {
    return () => {
      endSession();
    };
  }, [endSession]);

  return {
    state,
    isMicMuted,
    toggleMic,
    startSession,
    endSession,
    changeTargetChord,
    playChordAudio,
    setState,
    devAudioPlaying,
    playAudioFile,
    stopAudioFile,
  };
}
