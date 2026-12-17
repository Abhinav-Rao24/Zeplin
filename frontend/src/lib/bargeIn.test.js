import test from 'node:test';
import assert from 'node:assert/strict';
import { shouldBargeIn, bargeInThresholds, BARGE_IN_DEFAULTS } from './bargeIn.js';

// These are the cases that decide whether a student can shut Zeplin up by
// playing. They mirror the Go test TestStrumBargeInAndAcousticGuard.

test('a loud, confident strum interrupts', () => {
  assert.equal(shouldBargeIn({ rms_dbfs: -18, confidence: 0.91 }), true);
});

test('speaker bleed below the RMS gate does not interrupt', () => {
  assert.equal(shouldBargeIn({ rms_dbfs: -31, confidence: 0.95 }), false);
});

test('a loud but uncertain strum does not interrupt', () => {
  assert.equal(shouldBargeIn({ rms_dbfs: -16, confidence: 0.55 }), false);
});

test('the boundary is inclusive on both gates', () => {
  assert.equal(shouldBargeIn({ rms_dbfs: -28, confidence: 0.7 }), true);
  assert.equal(shouldBargeIn({ rms_dbfs: -28.01, confidence: 0.7 }), false);
  assert.equal(shouldBargeIn({ rms_dbfs: -28, confidence: 0.699 }), false);
});

test('missing or non-numeric measurements never interrupt', () => {
  assert.equal(shouldBargeIn(null), false);
  assert.equal(shouldBargeIn({}), false);
  assert.equal(shouldBargeIn({ rms_dbfs: NaN, confidence: 0.9 }), false);
  assert.equal(shouldBargeIn({ rms_dbfs: '-18', confidence: '0.9' }), true);
});

test('server-published thresholds win over the defaults', () => {
  const t = { rms_dbfs: -20, confidence: 0.8 };
  assert.equal(shouldBargeIn({ rms_dbfs: -24, confidence: 0.9 }, t), false);
  assert.equal(shouldBargeIn({ rms_dbfs: -20, confidence: 0.8 }, t), true);
});

test('a server that predates the field falls back to the same defaults', () => {
  assert.deepEqual(bargeInThresholds({}), BARGE_IN_DEFAULTS);
  assert.deepEqual(bargeInThresholds({ barge_in: { rms_dbfs: -30, confidence: 0.6 } }), {
    rms_dbfs: -30,
    confidence: 0.6,
  });
});
