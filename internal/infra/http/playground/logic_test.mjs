import test from "node:test";
import assert from "node:assert/strict";

import {
  MAX_TIMEOUT_MS,
  buildCurlCommand,
  clampBurstCount,
  classifyHttpStatus,
  computeQuotaUsage,
  computeTimerHop,
  escapePosixSingleQuoted,
  formatEnvVersionBadge,
  isTokenExpired,
  parseOptionalNumber,
  readRateLimitHeaders,
  resolveActiveBucketKey,
  resolveEffectiveBucket,
  resolvePolicyBanner,
  resolveStreamMode,
  resolveTokenMeta,
  sanitizeTokenInput,
  summarizeStream
} from "./assets/js/logic.js";

test("buildCurlCommand uses dynamic origin or relative path without localhost hardcoding", () => {
  assert.equal(
    buildCurlCommand({ origin: "https://rate-limiter.onrender.com", toggleOn: false, token: "" }),
    "curl -i https://rate-limiter.onrender.com/protected"
  );

  assert.equal(
    buildCurlCommand({ origin: "", toggleOn: false, token: "" }),
    "curl -i /protected"
  );

  assert.equal(
    buildCurlCommand({ origin: "https://api.example.com", toggleOn: true, token: "" }),
    "curl -i -H 'API_KEY: <paste-or-generate-token>' https://api.example.com/protected"
  );

  assert.equal(
    buildCurlCommand({ origin: "https://api.example.com", toggleOn: true, token: "abc'$(rm -rf /)" }),
    "curl -i -H 'API_KEY: abc'\\''$(rm -rf /)' https://api.example.com/protected"
  );

  assert.equal(
    buildCurlCommand({ origin: "https://api.example.com", toggleOn: false, token: "", clientIP: "203.0.113.10" }),
    "curl -i -H 'X-Forwarded-For: 203.0.113.10' https://api.example.com/protected"
  );

  assert.equal(
    buildCurlCommand({ origin: "https://api.example.com", toggleOn: true, token: "tok-1", clientIP: "203.0.113.10" }),
    "curl -i -H 'X-Forwarded-For: 203.0.113.10' -H 'API_KEY: tok-1' https://api.example.com/protected"
  );

  assert.equal(escapePosixSingleQuoted("a'b'c"), "a'\\''b'\\''c");
  assert.equal(
    resolveActiveBucketKey({ toggleOn: false, token: "", tokenLimitingEnabled: true, knownToken: null, nowMs: 1000, clientIP: "203.0.113.10", trustProxy: true }),
    "ip:203.0.113.10"
  );
  assert.equal(
    resolveActiveBucketKey({ toggleOn: false, token: "", tokenLimitingEnabled: true, knownToken: null, nowMs: 1000, clientIP: "203.0.113.10", trustProxy: false }),
    "ip"
  );
  assert.equal(
    resolveStreamMode({ toggleOn: true, token: "expired-tok", bucket: "ip:203.0.113.10" }),
    "IP (fallback)"
  );
  assert.deepEqual(
    resolveEffectiveBucket({
      bucketKey: "token:expired-tok",
      knownToken: { maxRequests: 10 },
      ipMaxConfigured: 2,
      limitHeader: 2,
      fallbackBucket: "ip:203.0.113.10"
    }),
    { bucket: "ip:203.0.113.10", expiredOnServer: true }
  );
});

test("resolvePolicyBanner covers IP, token override, empty token, disabled flag, and expired token", () => {
  const ipState = resolvePolicyBanner({
    toggleOn: false,
    token: "tok-1",
    tokenLimitingEnabled: true,
    isKnownExpired: false
  });
  assert.equal(ipState.bannerClass, "policy-banner policy-ip");
  assert.equal(ipState.title, "IP Policy Active");

  const tokenState = resolvePolicyBanner({
    toggleOn: true,
    token: "tok-1",
    tokenLimitingEnabled: true,
    isKnownExpired: false
  });
  assert.equal(tokenState.bannerClass, "policy-banner policy-token");
  assert.equal(tokenState.title, "API_KEY Override Active");

  const emptyState = resolvePolicyBanner({
    toggleOn: true,
    token: "   ",
    tokenLimitingEnabled: true,
    isKnownExpired: false
  });
  assert.equal(emptyState.bannerClass, "policy-banner policy-warn");
  assert.match(emptyState.title, /No Token Provided/);

  const disabledState = resolvePolicyBanner({
    toggleOn: true,
    token: "tok-1",
    tokenLimitingEnabled: false,
    isKnownExpired: false
  });
  assert.equal(disabledState.bannerClass, "policy-banner policy-warn");
  assert.match(disabledState.title, /Token Limiting Disabled/);

  const expiredState = resolvePolicyBanner({
    toggleOn: true,
    token: "tok-1",
    tokenLimitingEnabled: true,
    isKnownExpired: true
  });
  assert.equal(expiredState.bannerClass, "policy-banner policy-warn");
  assert.match(expiredState.title, /Expired/);
});

test("resolveTokenMeta reflects empty, custom, active, and expired tokens", () => {
  assert.equal(resolveTokenMeta({ token: "", knownToken: null, nowMs: 1000 }).colorVar, "var(--text-secondary)");
  assert.match(resolveTokenMeta({ token: "custom-key", knownToken: null, nowMs: 1000 }).text, /Custom token/);

  const known = {
    maxRequests: 5,
    timeWindow: 10,
    blockedDuration: 15,
    expiresAt: "2026-11-28T20:00:00Z",
    expiresAtMs: 5000
  };
  const active = resolveTokenMeta({ token: "tok-1", knownToken: known, nowMs: 2000 });
  assert.equal(active.colorVar, "var(--ok)");
  assert.match(active.text, /5 req \/ 10s/);

  const expired = resolveTokenMeta({ token: "tok-1", knownToken: known, nowMs: 5000 });
  assert.equal(expired.colorVar, "var(--warn)");
  assert.match(expired.text, /Token TTL expired/);
});

test("resolveActiveBucketKey and resolveEffectiveBucket isolate IP vs Token and detect server fallback", () => {
  const known = { maxRequests: 5, expiresAtMs: 5000 };

  assert.equal(
    resolveActiveBucketKey({ toggleOn: true, token: "abc", tokenLimitingEnabled: true, knownToken: known, nowMs: 1000 }),
    "token:abc"
  );
  assert.equal(
    resolveActiveBucketKey({ toggleOn: true, token: "abc", tokenLimitingEnabled: true, knownToken: known, nowMs: 6000 }),
    "ip"
  );
  assert.equal(
    resolveActiveBucketKey({ toggleOn: false, token: "abc", tokenLimitingEnabled: true, knownToken: known, nowMs: 1000 }),
    "ip"
  );

  assert.deepEqual(
    resolveEffectiveBucket({ bucketKey: "token:abc", knownToken: known, ipMaxConfigured: 2, limitHeader: 2 }),
    { bucket: "ip", expiredOnServer: true }
  );
  assert.deepEqual(
    resolveEffectiveBucket({ bucketKey: "token:abc", knownToken: known, ipMaxConfigured: 2, limitHeader: 5 }),
    { bucket: "token:abc", expiredOnServer: false }
  );
});

test("resolveStreamMode distinguishes IP, TOKEN, and IP (fallback)", () => {
  assert.equal(resolveStreamMode({ toggleOn: false, token: "abc", bucket: "ip" }), "IP");
  assert.equal(resolveStreamMode({ toggleOn: true, token: "   ", bucket: "ip" }), "IP");
  assert.equal(resolveStreamMode({ toggleOn: true, token: "abc", bucket: "token:abc" }), "TOKEN");
  assert.equal(resolveStreamMode({ toggleOn: true, token: "abc", bucket: "ip" }), "IP (fallback)");
});

test("computeQuotaUsage calculates percentage, color thresholds, and guards missing headers", () => {
  assert.equal(computeQuotaUsage(null, null).valid, false);
  assert.equal(computeQuotaUsage("5", null).valid, false);
  assert.equal(computeQuotaUsage("0", "0").valid, false);

  const ok = computeQuotaUsage("5", "3");
  assert.equal(ok.valid, true);
  assert.equal(ok.used, 2);
  assert.equal(ok.pct, 40);
  assert.equal(ok.colorVar, "var(--ok)");

  const warn = computeQuotaUsage("5", "2");
  assert.equal(warn.pct, 60);
  assert.equal(warn.colorVar, "var(--warn)");

  const err = computeQuotaUsage("5", "0");
  assert.equal(err.pct, 100);
  assert.equal(err.colorVar, "var(--err)");
});

test("computeTimerHop caps 32-bit overflow delays", () => {
  assert.equal(computeTimerHop(-100), 0);
  assert.equal(computeTimerHop(0), 0);
  assert.equal(computeTimerHop(1000), 1050);
  assert.equal(computeTimerHop(30 * 24 * 60 * 60 * 1000), MAX_TIMEOUT_MS);
});

test("classifyHttpStatus and summarizeStream count and filter entries accurately", () => {
  assert.equal(classifyHttpStatus(200), "200");
  assert.equal(classifyHttpStatus(429), "429");
  assert.equal(classifyHttpStatus(503), "err");
  assert.equal(classifyHttpStatus(0), "err");

  const entries = [
    { status: 200, bucket: "200" },
    { status: 429, bucket: "429" },
    { status: 200, bucket: "200" },
    { status: 503, bucket: "err" }
  ];

  const all = summarizeStream(entries, "all");
  assert.deepEqual(all.counts, { all: 4, ok: 2, blocked: 1, err: 1 });
  assert.equal(all.visible.length, 4);

  const only429 = summarizeStream(entries, "429");
  assert.equal(only429.visible.length, 1);
  assert.equal(only429.visible[0].status, 429);
});

test("sanitizeTokenInput, isTokenExpired, clampBurstCount, and formatEnvVersionBadge handle edge cases", () => {
  assert.equal(formatEnvVersionBadge("staging", "v1.1.0"), "staging · v1.1.0");
  assert.equal(formatEnvVersionBadge("local", ""), "local");
  assert.equal(formatEnvVersionBadge("", "dev"), "dev");
  assert.equal(formatEnvVersionBadge("", "  "), "");
  assert.equal(sanitizeTokenInput("  tok-1\r\n "), "tok-1");
  assert.equal(sanitizeTokenInput(null), "");

  assert.equal(isTokenExpired({ expiresAtMs: NaN }, 1000), false);
  assert.equal(isTokenExpired({ expiresAtMs: 1000 }, 1000), true);
  assert.equal(isTokenExpired({ expiresAtMs: 2000 }, 1000), false);

  assert.equal(clampBurstCount("3.7"), 3);
  assert.equal(clampBurstCount("0"), 1);
  assert.equal(clampBurstCount("-5"), 1);
  assert.equal(clampBurstCount("120"), 50);
  assert.equal(clampBurstCount("abc"), 1);
});

test("resolveEffectiveBucket and computeQuotaUsage guard missing/whitespace headers", () => {
  const knownToken = { maxRequests: 20 };

  assert.deepEqual(
    resolveEffectiveBucket({ bucketKey: "token:abc", knownToken, ipMaxConfigured: 0, limitHeader: NaN }),
    { bucket: "token:abc", expiredOnServer: false }
  );
  assert.deepEqual(
    resolveEffectiveBucket({ bucketKey: "token:abc", knownToken, ipMaxConfigured: 5, limitHeader: 0 }),
    { bucket: "token:abc", expiredOnServer: false }
  );

  assert.equal(computeQuotaUsage("", "0").valid, false);
  assert.equal(computeQuotaUsage("5", "   ").valid, false);
});

test("parseOptionalNumber and readRateLimitHeaders handle missing, blank, and valid values", () => {
  assert.ok(Number.isNaN(parseOptionalNumber(null)));
  assert.ok(Number.isNaN(parseOptionalNumber(undefined)));
  assert.ok(Number.isNaN(parseOptionalNumber("")));
  assert.ok(Number.isNaN(parseOptionalNumber("   ")));
  assert.ok(Number.isNaN(parseOptionalNumber("abc")));
  assert.equal(parseOptionalNumber("0"), 0);
  assert.equal(parseOptionalNumber("42"), 42);
  assert.equal(parseOptionalNumber(7), 7);

  const headers = new Headers({
    "X-RateLimit-Limit": "10",
    "X-RateLimit-Remaining": "4",
    "X-RateLimit-Reset": "12",
    "Retry-After": "30"
  });
  assert.deepEqual(readRateLimitHeaders(headers), {
    limit: "10",
    remaining: "4",
    reset: "12",
    retryAfter: "30"
  });

  assert.deepEqual(readRateLimitHeaders(new Headers()), {
    limit: null,
    remaining: null,
    reset: null,
    retryAfter: null
  });
});
