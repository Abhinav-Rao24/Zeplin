/* eslint-disable @typescript-eslint/no-require-imports */
// Regression test for the AudioWorklet's chord front end, run in plain Node.
// It loads the real worklet source, feeds it synthesised audio, and asserts on
// the events it posts: a strummed triad must be detected, and an open speech
// window must silence the detector completely.
const test = require('node:test');
const assert = require('node:assert');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const WORKLET = path.join(__dirname, '..', '..', 'public', 'worklet', 'guitar-dsp-processor.js');

function loadProcessor() {
  const events = [];
  const sandbox = { console };
  sandbox.AudioWorkletProcessor = class {
    constructor() {
      this.port = {
        postMessage: (m) => { if (m.event === 'chord_detected') events.push(m); },
        onmessage: null,
        start() {},
      };
    }
  };
  sandbox.registerProcessor = (name, cls) => { sandbox.__Proc = cls; };
  sandbox.sampleRate = 48000;
  sandbox.currentTime = 0;
  vm.createContext(sandbox);
  vm.runInContext(fs.readFileSync(WORKLET, 'utf8'), sandbox);
  return { proc: new sandbox.__Proc({}), events, sandbox };
}

// A plucked string is harmonic-rich, and that matters to two of the worklet's
// gates (spectral centroid, harmonic concentration), so the fixture carries the
// first four harmonics rather than a bare sine.
function pluck(freqs, seconds = 1.2, sr = 48000) {
  const n = Math.round(seconds * sr);
  const out = new Float32Array(n);
  for (const f of freqs) {
    for (let k = 1; k <= 4; k++) {
      const amp = 0.14 / k;
      for (let i = 0; i < n; i++) {
        const t = i / sr;
        const env = Math.exp(-3.2 * t);
        out[i] += amp * env * Math.sin(2 * Math.PI * f * k * t);
      }
    }
  }
  return out;
}

function run(samples, { speechActive = false } = {}) {
  const { proc, events, sandbox } = loadProcessor();
  if (speechActive) proc.port.onmessage({ data: { type: 'set_speech_active', active: true } });
  const block = new Float32Array(128);
  for (let off = 0; off + 128 <= samples.length; off += 128) {
    sandbox.currentTime = off / 48000;
    block.set(samples.subarray(off, off + 128));
    proc.process([[block]], [[new Float32Array(128)]], {});
  }
  return events;
}

test('a strummed A major triad is detected', () => {
  // A2, E3, A3, C#4: an open A major shape.
  const events = run(pluck([110.0, 164.81, 220.0, 277.18]));
  assert.ok(events.length > 0, 'expected at least one chord event');
  assert.strictEqual(events[0].detected_chord, 'A_Major');
});

test('a strummed E minor triad is detected', () => {
  // E2, B2, E3, G3: an open E minor shape.
  const events = run(pluck([82.41, 123.47, 164.81, 196.0]));
  assert.ok(events.length > 0, 'expected at least one chord event');
  assert.strictEqual(events[0].detected_chord, 'E_Minor');
});

test('an open speech window silences the detector', () => {
  const samples = pluck([110.0, 164.81, 220.0, 277.18]);
  assert.strictEqual(run(samples).length > 0, true, 'control: same audio detects without the window');
  assert.strictEqual(run(samples, { speechActive: true }).length, 0);
});

test('closing the speech window restores detection', () => {
  const { proc, events, sandbox } = loadProcessor();
  const samples = pluck([110.0, 164.81, 220.0, 277.18]);
  proc.port.onmessage({ data: { type: 'set_speech_active', active: true } });
  const block = new Float32Array(128);
  for (let off = 0; off + 128 <= samples.length; off += 128) {
    sandbox.currentTime = off / 48000;
    block.set(samples.subarray(off, off + 128));
    proc.process([[block]], [[new Float32Array(128)]], {});
  }
  assert.strictEqual(events.length, 0, 'nothing while the window is open');
  proc.port.onmessage({ data: { type: 'set_speech_active', active: false } });
  for (let off = 0; off + 128 <= samples.length; off += 128) {
    sandbox.currentTime = (samples.length + off) / 48000;
    block.set(samples.subarray(off, off + 128));
    proc.process([[block]], [[new Float32Array(128)]], {});
  }
  assert.ok(events.length > 0, 'detection returns once the window closes');
});
