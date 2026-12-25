// Zeplin chord detector demo. Loads the shipped AudioWorklet, feeds it the
// microphone or a WAV file, and renders what the detector posts. No network
// calls, no keys, no server.

const NOTES = ['C', 'C#', 'D', 'D#', 'E', 'F', 'F#', 'G', 'G#', 'A', 'A#', 'B'];
const el = (id) => document.getElementById(id);

let ctx = null;
let node = null;
let micStream = null;
let source = null;
let speechActive = false;

const chromaCells = NOTES.map((n) => {
  const cell = document.createElement('div');
  const bar = document.createElement('span');
  const label = document.createElement('small');
  label.textContent = n;
  cell.appendChild(bar);
  cell.appendChild(label);
  el('chroma').appendChild(cell);
  return bar;
});

function log(line) {
  const box = el('log');
  const stamp = new Date().toLocaleTimeString();
  box.innerHTML = `<div>${stamp} ${line}</div>` + box.innerHTML;
  while (box.childElementCount > 40) box.removeChild(box.lastChild);
}

async function ensureContext() {
  if (!ctx) {
    ctx = new AudioContext({ sampleRate: 48000, latencyHint: 'interactive' });
    await ctx.audioWorklet.addModule('./guitar-dsp-processor.js');
    node = new AudioWorkletNode(ctx, 'guitar-dsp-processor', { numberOfOutputs: 1, outputChannelCount: [1] });
    // The worklet needs a live graph; a muted sink keeps it running without echo.
    const sink = ctx.createGain();
    sink.gain.value = 0;
    node.connect(sink).connect(ctx.destination);
    node.port.onmessage = (event) => {
      const msg = event.data;
      if (msg.event === 'chord_detected') renderChord(msg);
    };
    log(`audio graph ready at ${ctx.sampleRate} Hz`);
  }
  if (ctx.state === 'suspended') await ctx.resume();
}

function renderChord(msg) {
  el('chord').textContent = (msg.detected_chord || '').replace('_', ' ');
  el('meta').textContent =
    `confidence ${msg.confidence} · centroid ${msg.spectral_centroid_hz} Hz · ` +
    `harmonic ${msg.harmonic_ratio} · ${msg.rms_dbfs} dBFS` +
    (msg.inversion ? ' · inversion' : '');
  if (Array.isArray(msg.chroma)) {
    msg.chroma.forEach((v, i) => { chromaCells[i].style.height = `${Math.round(v * 96)}px`; });
  }
  log(`chord ${msg.detected_chord} at ${msg.confidence}`);
}

async function startMic() {
  await ensureContext();
  if (!micStream) {
    micStream = await navigator.mediaDevices.getUserMedia({
      audio: { echoCancellation: false, noiseSuppression: false, autoGainControl: false },
    });
    source = ctx.createMediaStreamSource(micStream);
    source.connect(node);
    log('microphone connected');
  }
  el('mic').textContent = 'Stop microphone';
}

async function stopMic() {
  if (source) { source.disconnect(); source = null; }
  if (micStream) { micStream.getTracks().forEach((t) => t.stop()); micStream = null; }
  el('mic').textContent = 'Start microphone';
  log('microphone stopped');
}

async function playFile(file) {
  await ensureContext();
  const bytes = await file.arrayBuffer();
  const buffer = await ctx.decodeAudioData(bytes);
  if (source) { source.disconnect(); source = null; }
  const player = ctx.createBufferSource();
  player.buffer = buffer;
  player.connect(node);
  player.start();
  log(`playing ${file.name} (${buffer.duration.toFixed(1)} s, ${buffer.numberOfChannels} ch)`);
}

el('mic').addEventListener('click', async () => {
  try {
    if (micStream) await stopMic(); else await startMic();
  } catch (err) {
    log(`microphone failed: ${err.message}`);
    el('meta').textContent = 'Microphone unavailable. The WAV button works without it.';
  }
});

el('file').addEventListener('click', () => el('wav').click());
el('wav').addEventListener('change', async (event) => {
  const file = event.target.files && event.target.files[0];
  if (!file) return;
  try { await playFile(file); } catch (err) { log(`file failed: ${err.message}`); }
});

el('speech').addEventListener('click', () => {
  speechActive = !speechActive;
  el('speech').setAttribute('aria-pressed', String(speechActive));
  if (node) node.port.postMessage({ type: 'set_speech_active', active: speechActive });
  log(`speech window ${speechActive ? 'open (detector muted)' : 'closed'}`);
  if (speechActive) {
    el('chord').textContent = '\u2014';
    el('meta').textContent = 'Speech window open: the detector is muted, exactly as in the app';
  }
});
