// The client half of barge-in.
//
// The server decides whether a strum interrupts (lessons.BargeInRmsDBFS and
// BargeInMinConfidence, published at GET /api/status under "barge_in"). The
// client applies the same rule the moment the worklet reports a chord, so the
// spoken line stops on the same audio block the server would have used, without
// waiting for a round trip.
//
// Plain JavaScript on purpose: this file is unit-tested with `node --test`
// without a bundler, so the rule that decides "shut up now" has a test that
// runs in CI and in the terminal.

export const BARGE_IN_DEFAULTS = Object.freeze({
  rms_dbfs: -28,
  confidence: 0.7,
});

/**
 * True when this chord event should cut Zeplin off mid-sentence.
 * Mirrors lessons/orchestrator.go: rms >= -28 dBFS and confidence >= 0.70.
 * A quiet brush or speaker bleed stays below the RMS gate on purpose.
 *
 * @param {{rms_dbfs?: number, confidence?: number}} evt
 * @param {{rms_dbfs?: number, confidence?: number}} [thresholds]
 * @returns {boolean}
 */
export function shouldBargeIn(evt, thresholds = BARGE_IN_DEFAULTS) {
  if (!evt) return false;
  const rms = Number(evt.rms_dbfs);
  const conf = Number(evt.confidence);
  if (!Number.isFinite(rms) || !Number.isFinite(conf)) return false;
  const rmsGate = Number.isFinite(thresholds?.rms_dbfs)
    ? thresholds.rms_dbfs
    : BARGE_IN_DEFAULTS.rms_dbfs;
  const confGate = Number.isFinite(thresholds?.confidence)
    ? thresholds.confidence
    : BARGE_IN_DEFAULTS.confidence;
  return rms >= rmsGate && conf >= confGate;
}

/**
 * Reads the thresholds the server published, falling back to the defaults so a
 * server that predates this field still behaves the same way.
 *
 * @param {{barge_in?: {rms_dbfs?: number, confidence?: number}}} status
 */
export function bargeInThresholds(status) {
  const b = status?.barge_in;
  return {
    rms_dbfs: Number.isFinite(b?.rms_dbfs) ? b.rms_dbfs : BARGE_IN_DEFAULTS.rms_dbfs,
    confidence: Number.isFinite(b?.confidence) ? b.confidence : BARGE_IN_DEFAULTS.confidence,
  };
}
