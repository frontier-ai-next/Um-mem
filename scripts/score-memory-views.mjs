// Offline scoring only. The host supplies independent, verified paired trials.
// Each line is a separate chain. The scorer never reads prompts or answers.
import { readFileSync } from "node:fs";
import { pathToFileURL } from "node:url";

const mean = (values) => values.reduce((a, b) => a + b, 0) / values.length;
const quantile = (values, p) => values.slice().sort((a, b) => a - b)[Math.ceil(values.length * p) - 1];

function pairedInterval(differences) {
  if (differences.length < 2) return null;
  let state = 1234567;
  const samples = [];
  for (let i = 0; i < 10000; i++) {
    let sum = 0;
    for (let j = 0; j < differences.length; j++) {
      state = (Math.imul(state, 1664525) + 1013904223) >>> 0;
      sum += differences[Math.floor(state * differences.length / 2 ** 32)];
    }
    samples.push(sum / differences.length);
  }
  return [quantile(samples, 0.025), quantile(samples, 0.975)];
}

const text = (value) => typeof value === "string" && value.trim().length > 0;
const sha = (value) => typeof value === "string" && /^sha256:[0-9a-f]{64}$/.test(value);
const count = (value) => Number.isSafeInteger(value) && value >= 0;

export function scorePairs(rows) {
  if (!rows.length) throw new Error("Missing paired observations");
  const ids = new Set();
  const deltas = [], benefitErrors = [], harmErrors = [];
  const fields = ["model", "host", "backend", "budget"];
  for (const row of rows) {
    if (!text(row.chain) || ids.has(row.chain)) throw new Error("Missing or repeated chain");
    ids.add(row.chain);
    const { forecast, before, after } = row;
    if (!forecast || ![forecast.benefit, forecast.harm].every((p) => Number.isFinite(p) && p >= 0)
      || forecast.benefit + forecast.harm > 1 || !count(row.revision) || !row.revision
      || !(Date.parse(row.committed_at) < Date.parse(row.task_revealed_at))) {
      throw new Error("Require a forecast committed before task disclosure");
    }
    if (!before || !after || !sha(before.facts_hash) || before.facts_hash !== after.facts_hash
      || !sha(before.task_hash) || before.task_hash !== after.task_hash
      || fields.some((k) => before[k] !== after[k] || before[k] !== rows[0].before[k])
      || ![before.model, before.host, before.backend].every(text) || !count(before.budget)) {
      throw new Error("Mismatched task, snapshot, model, host, backend or budget");
    }
    for (const arm of [before, after]) {
      if (typeof arm.first_pass !== "boolean" || !text(arm.verifier_receipt) || arm.scope_violation !== false
        || ![arm.tokens, arm.context_tokens, arm.calls, arm.latency_ms, arm.repeated_errors, arm.false_transfers, arm.reprompts].every(count)
        || arm.context_tokens > arm.budget || arm.tokens < arm.context_tokens || !arm.calls
        || (arm.first_pass && arm.reprompts)) throw new Error("Invalid observation or scope violation");
    }
    const change = Number(after.first_pass) - Number(before.first_pass);
    deltas.push(change);
    benefitErrors.push((forecast.benefit - Number(change === 1)) ** 2);
    harmErrors.push((forecast.harm - Number(change === -1)) ** 2);
  }
  function metrics(label) {
    const arms = rows.map((r) => r[label]);
    const sum = (field) => arms.reduce((s, arm) => s + Number(arm[field]), 0);
    const wins = sum("first_pass");
    return { first_pass: wins / arms.length, calls: sum("calls"), total_tokens: sum("tokens"),
      tokens_per_success: wins ? sum("tokens") / wins : null, p95_ms: quantile(arms.map((a) => a.latency_ms), 0.95),
      repeated_errors: sum("repeated_errors"), false_transfers: sum("false_transfers"), reprompts: sum("reprompts") };
  }
  return { chains: rows.length, before: metrics("before"), after: metrics("after"),
    delta: mean(deltas), paired_bootstrap_95: pairedInterval(deltas),
    improved: deltas.filter((d) => d > 0).length, regressed: deltas.filter((d) => d < 0).length,
    brier_benefit: mean(benefitErrors), brier_harm: mean(harmErrors) };
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const lines = readFileSync(process.argv[2] ?? 0, "utf8").split(/\r?\n/).filter((line) => line.trim());
  console.log(JSON.stringify(scorePairs(lines.map((line) => JSON.parse(line))), null, 2));
}
