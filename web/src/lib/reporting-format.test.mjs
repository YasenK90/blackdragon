import {
  formatCostMicros,
  formatLatencyMs,
  formatPercent,
  formatWholeNumber,
  reportingActionLabel,
  reportingErrorMessage,
  reportingStatusTone,
} from "./reporting-format.ts";
import assert from "node:assert/strict";
import test from "node:test";

test("unavailable measurements format as empty so the UI can show Unavailable, never zero", () => {
  assert.equal(formatPercent(null), "");
  assert.equal(formatPercent(undefined), "");
  assert.equal(formatLatencyMs(null), "");
  assert.equal(formatWholeNumber(null), "");
  assert.equal(formatCostMicros(null), "");
  assert.equal(formatPercent(0), "0.0%");
  assert.equal(formatLatencyMs(0), "0 ms");
  assert.equal(formatWholeNumber(0), "0");
  assert.equal(formatCostMicros(0), "$0.0000");
});

test("metric formatters keep units readable", () => {
  assert.equal(formatPercent(0.5), "50.0%");
  assert.equal(formatPercent(0.1234), "12.3%");
  assert.equal(formatLatencyMs(250), "250 ms");
  assert.equal(formatLatencyMs(1500), "1.50 s");
  assert.equal(formatWholeNumber(1234), "1,234");
  assert.equal(formatCostMicros(250000), "$0.2500");
});

test("statuses distinguish pending, failed, unavailable and approved", () => {
  assert.equal(reportingStatusTone("pending"), "pending");
  assert.equal(reportingStatusTone("approved"), "ok");
  assert.equal(reportingStatusTone("scored"), "ok");
  assert.equal(reportingStatusTone("failed"), "failed");
  assert.equal(reportingStatusTone("blocked"), "failed");
  assert.equal(reportingStatusTone("unavailable"), "unavailable");
  assert.equal(reportingStatusTone("mismatch"), "failed");
});

test("owner action and error helpers are stable", () => {
  assert.equal(reportingActionLabel("approve"), "Approve");
  assert.equal(reportingActionLabel("rollback_baseline"), "Restore baseline");
  assert.equal(reportingActionLabel("custom"), "custom");
  assert.equal(reportingErrorMessage(new Error("stale pointer")), "stale pointer");
  assert.equal(reportingErrorMessage({}), "Request failed");
});
