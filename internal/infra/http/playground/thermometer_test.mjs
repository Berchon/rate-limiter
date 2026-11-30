import test from "node:test";
import assert from "node:assert/strict";

import { createPlaygroundState } from "./assets/js/state.js";
import { createThermometerController } from "./assets/js/thermometer.js";

function createFakeElements() {
  const node = () => ({ textContent: "", className: "", style: {} });
  return {
    quotaBar: node(),
    ttlBar: node(),
    quotaPct: node(),
    quotaSummary: node(),
    retryCountdown: node(),
    statStatus: node(),
    statLatency: node(),
    statLimit: node(),
    statRemaining: node(),
    statReset: node(),
    statRetry: node()
  };
}

function makeHeaders(map) {
  return {
    get(key) {
      return Object.prototype.hasOwnProperty.call(map, key) ? map[key] : null;
    }
  };
}

test("renderActiveBucket renders idle defaults when active bucket has no snapshot", () => {
  const el = createFakeElements();
  const state = createPlaygroundState();
  const controller = createThermometerController(el, state, () => "ip", () => 5);

  controller.renderActiveBucket();

  assert.equal(el.quotaBar.style.width, "0%");
  assert.equal(el.quotaBar.style.background, "var(--ok)");
  assert.equal(el.ttlBar.style.width, "0%");
  assert.equal(el.quotaPct.textContent, "0%");
  assert.equal(el.quotaSummary.textContent, "0 of 5 requests used");
  assert.equal(el.retryCountdown.textContent, "Idle");
  assert.equal(el.statLimit.textContent, "5");
  assert.equal(el.statRemaining.textContent, "5");
  assert.equal(el.statReset.textContent, "—");
  assert.equal(el.statRetry.textContent, "—");
});

test("recordSnapshot renders allowed 200 and blocked 429 snapshots and isolates buckets", () => {
  const el = createFakeElements();
  const state = createPlaygroundState();
  let bucket = "ip";
  const controller = createThermometerController(el, state, () => bucket, () => 2);

  try {
    controller.recordSnapshot(
      "ip",
      200,
      12,
      makeHeaders({
        "X-RateLimit-Limit": "2",
        "X-RateLimit-Remaining": "1",
        "X-RateLimit-Reset": "5"
      })
    );

    assert.equal(el.statStatus.textContent, "200");
    assert.equal(el.statStatus.style.color, "var(--ok)");
    assert.equal(el.statLatency.textContent, "12ms");
    assert.equal(el.quotaPct.textContent, "50%");
    assert.equal(el.quotaSummary.textContent, "1 of 2 requests used");
    assert.equal(el.retryCountdown.className, "ttl-pill ttl-pill-active tabular");
    assert.match(el.retryCountdown.textContent, /^Resets in \ds$/);
    assert.equal(el.statRetry.textContent, "—");

    bucket = "token:abc";
    controller.recordSnapshot(
      "token:abc",
      429,
      8,
      makeHeaders({
        "X-RateLimit-Limit": "1",
        "X-RateLimit-Remaining": "0",
        "X-RateLimit-Reset": "10",
        "Retry-After": "10"
      })
    );

    assert.equal(el.statStatus.textContent, "429");
    assert.equal(el.statStatus.style.color, "var(--err)");
    assert.equal(el.quotaPct.textContent, "100%");
    assert.equal(el.retryCountdown.className, "ttl-pill ttl-pill-blocked tabular");
    assert.match(el.retryCountdown.textContent, /^Blocked · retry in \d+s$/);
    assert.match(el.statRetry.textContent, /^\d+s$/);
  } finally {
    bucket = "unused-cleanup";
    controller.renderActiveBucket();
  }
});

test("renderActiveBucket resets expired snapshots via handleExpiredSnapshot for window and block states", () => {
  const el = createFakeElements();
  const state = createPlaygroundState();
  let bucket = "ip";
  const controller = createThermometerController(el, state, () => bucket, () => 4);

  const expiredNow = performance.now() - 10;

  state.bucketSnapshots.set("ip", {
    status: 200,
    latencyMs: 5,
    limit: "4",
    remaining: "2",
    reset: "5",
    retryAfter: null,
    usage: { valid: true, limit: 4, remaining: 2, used: 2, pct: 50, colorVar: "var(--ok)" },
    isBlocked: false,
    totalMs: 5000,
    deadline: expiredNow
  });

  controller.renderActiveBucket();
  assert.equal(state.bucketSnapshots.has("ip"), false);
  assert.equal(el.retryCountdown.textContent, "Window reset");
  assert.equal(el.statReset.textContent, "0s");
  assert.equal(el.statLimit.textContent, "4");

  bucket = "token:blk";
  state.bucketSnapshots.set("token:blk", {
    status: 429,
    latencyMs: 7,
    limit: "3",
    remaining: "0",
    reset: "10",
    retryAfter: "10",
    usage: { valid: true, limit: 3, remaining: 0, used: 3, pct: 100, colorVar: "var(--err)" },
    isBlocked: true,
    totalMs: 10000,
    deadline: expiredNow
  });

  controller.renderActiveBucket();
  assert.equal(state.bucketSnapshots.has("token:blk"), false);
  assert.equal(el.retryCountdown.textContent, "Ready to retry");
  assert.equal(el.statReset.textContent, "0s");
  assert.equal(el.statLimit.textContent, "3");
});

test("renderActiveBucket renders static footer when snapshot has no active countdown timer", () => {
  const el = createFakeElements();
  const state = createPlaygroundState();
  const controller = createThermometerController(el, state, () => "ip", () => 5);

  controller.recordSnapshot("ip", 503, 19, makeHeaders({}));

  assert.equal(el.statStatus.textContent, "503");
  assert.equal(el.statStatus.style.color, "var(--warn)");
  assert.equal(el.quotaBar.style.width, "0%");
  assert.equal(el.quotaPct.textContent, "0%");
  assert.equal(el.quotaSummary.textContent, "HTTP 503");
  assert.equal(el.retryCountdown.textContent, "Idle");
  assert.equal(el.retryCountdown.className, "ttl-pill tabular");
  assert.equal(el.ttlBar.style.width, "0%");
  assert.equal(el.statReset.textContent, "—");
  assert.equal(el.statRetry.textContent, "—");
});

test("startTicker does not leak interval on synchronous expiry and supports stop()", () => {
  const el = createFakeElements();
  const state = createPlaygroundState();
  let now = 1000;
  let intervalCalls = 0;
  let clearedCalls = 0;
  let activeTick = null;

  const clock = {
    now: () => now,
    setInterval: (fn) => {
      intervalCalls += 1;
      activeTick = fn;
      return 42;
    },
    clearInterval: () => {
      clearedCalls += 1;
      activeTick = null;
    }
  };

  const controller = createThermometerController(el, state, () => "ip", () => 5, clock);
  controller.recordSnapshot(
    "ip",
    200,
    5,
    makeHeaders({
      "X-RateLimit-Limit": "5",
      "X-RateLimit-Remaining": "4",
      "X-RateLimit-Reset": "10"
    })
  );
  assert.equal(intervalCalls, 1);
  assert.ok(activeTick !== null);

  now += 3000;
  activeTick();
  assert.equal(el.statReset.textContent, "7s");

  controller.stop();
  assert.equal(clearedCalls, 1);
  assert.equal(activeTick, null);

  const beforeIntervals = intervalCalls;
  state.bucketSnapshots.set("ip", {
    status: 200,
    latencyMs: 5,
    limit: "5",
    remaining: "4",
    reset: "1",
    retryAfter: null,
    usage: { valid: true, limit: 5, remaining: 4, used: 1, pct: 20, colorVar: "var(--ok)" },
    isBlocked: false,
    totalMs: 1000,
    deadline: now + 100
  });
  now += 50;
  let reads = 0;
  clock.now = () => {
    reads += 1;
    return reads === 1 ? now : now + 200;
  };
  controller.renderActiveBucket();
  assert.equal(intervalCalls, beforeIntervals);
});
