import { test } from "node:test";
import assert from "node:assert/strict";
import { scorePairs } from "../scripts/score-memory-views.mjs";

const base = {
  model: "fixture", host: "test", backend: "test", budget: 512, context_tokens: 300, tokens: 900,
  facts_hash: "sha256:" + "1".repeat(64), task_hash: "sha256:" + "2".repeat(64),
  verifier_receipt: "test", scope_violation: false, calls: 2, latency_ms: 20,
  repeated_errors: 0, false_transfers: 0, reprompts: 0,
};
const pair = {
  chain: "a", revision: 1, committed_at: "2026-01-01T10:00:00Z", task_revealed_at: "2026-01-01T11:00:00Z",
  forecast: { benefit: 1, harm: 0 }, before: { ...base, first_pass: false }, after: { ...base, first_pass: true },
};
test("paired improvement, harm and calibration", () => {
  const scored = scorePairs([pair, { ...pair, chain: "b", before: pair.after, after: pair.before }]);
  assert.equal(scored.before.first_pass, 0.5);
  assert.equal(scored.after.tokens_per_success, 1800);
  assert.equal(scored.delta, 0);
  assert.equal(scored.brier_benefit, 0.5);
  assert.equal(scored.brier_harm, 0.5);
  assert.deepEqual(scored.paired_bootstrap_95, [-1, 1]);
});
test("reject leakage, hindsight, duplicate chains and unmatched sources", () => {
  assert.throws(() => scorePairs([pair, pair]));
  assert.throws(() => scorePairs([{ ...pair, committed_at: pair.task_revealed_at }]));
  for (const change of [{ facts_hash: "sha256:" + "3".repeat(64) }, { scope_violation: true },
    { context_tokens: 513 }, { verifier_receipt: "" }, { model: "other" }]) {
    assert.throws(() => scorePairs([{ ...pair, after: { ...pair.after, ...change } }]));
  }
});
