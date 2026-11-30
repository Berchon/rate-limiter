import test from "node:test";
import assert from "node:assert/strict";

import { createAPIKey, fetchHealth, fetchProtected, fetchRuntimeConfig } from "./assets/js/api.js";

function withMockFetch(fn, run) {
  const originalFetch = globalThis.fetch;
  globalThis.fetch = fn;
  return Promise.resolve()
    .then(run)
    .finally(() => {
      globalThis.fetch = originalFetch;
    });
}

test("fetchHealth parses JSON, handles non-JSON error bodies, and floors latency", async () => {
  await withMockFetch(
    async () => ({
      ok: true,
      status: 200,
      text: async () => JSON.stringify({ status: "Healthy" })
    }),
    async () => {
      const res = await fetchHealth();
      assert.equal(res.ok, true);
      assert.equal(res.status, 200);
      assert.ok(res.latencyMs >= 1);
      assert.deepEqual(res.data, { status: "Healthy" });
    }
  );

  await withMockFetch(
    async () => ({
      ok: false,
      status: 502,
      text: async () => "<html>Bad Gateway</html>"
    }),
    async () => {
      const res = await fetchHealth();
      assert.equal(res.ok, false);
      assert.equal(res.status, 502);
      assert.equal(res.data, null);
    }
  );
});

test("fetchRuntimeConfig returns null on non-ok or invalid JSON responses", async () => {
  await withMockFetch(
    async () => ({ ok: false, status: 500, text: async () => "err" }),
    async () => {
      assert.equal(await fetchRuntimeConfig(), null);
    }
  );

  await withMockFetch(
    async () => ({ ok: true, status: 200, text: async () => "{not-json" }),
    async () => {
      assert.equal(await fetchRuntimeConfig(), null);
    }
  );
});

test("createAPIKey posts JSON and safely handles non-JSON error responses", async () => {
  let capturedInit = null;
  await withMockFetch(
    async (_url, init) => {
      capturedInit = init;
      return { ok: false, status: 503, text: async () => "Service Unavailable" };
    },
    async () => {
      const res = await createAPIKey({ time_window: 10, max_requests: 5, blocked_duration: 10, token_ttl: 30 });
      assert.equal(capturedInit.method, "POST");
      assert.equal(capturedInit.headers["Content-Type"], "application/json");
      assert.equal(res.ok, false);
      assert.equal(res.status, 503);
      assert.equal(res.data, null);
    }
  );
});

test("fetchProtected attaches sanitized API_KEY header and omits empty tokens", async () => {
  const calls = [];
  await withMockFetch(
    async (_url, init) => {
      calls.push(init.headers);
      return { status: 200, headers: new Headers(), text: async () => "protected content" };
    },
    async () => {
      await fetchProtected("  tok-123\r\n  ");
      await fetchProtected("   ");
      await fetchProtected("");

      assert.deepEqual(calls[0], { API_KEY: "tok-123" });
      assert.deepEqual(calls[1], {});
      assert.deepEqual(calls[2], {});
    }
  );
});
