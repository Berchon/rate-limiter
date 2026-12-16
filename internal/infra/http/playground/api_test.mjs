import test from "node:test";
import assert from "node:assert/strict";

import { createAPIKey, fetchHealth, fetchProtected, fetchRuntimeConfig, updateRuntimeConfig } from "./assets/js/api.js";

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
      await fetchProtected("tok-123", "  203.0.113.10\r\n ");

      assert.deepEqual(calls[0], { API_KEY: "tok-123" });
      assert.deepEqual(calls[1], {});
      assert.deepEqual(calls[2], {});
      assert.deepEqual(calls[3], { API_KEY: "tok-123", "X-Forwarded-For": "203.0.113.10" });
    }
  );
});

test("updateRuntimeConfig sends PUT /playground/config JSON and handles success and errors", async () => {
  const payload = {
    rate_limit_algorithm: "sliding_window",
    fail_open: true,
    rate_by_ip_time_window: 10,
    rate_by_ip_max_requests: 5,
    rate_by_ip_blocked_duration: 30,
    enable_token_limiting: false,
    default_token_ttl: 60
  };
  let capturedUrl = null;
  let capturedInit = null;

  await withMockFetch(
    async (url, init) => {
      capturedUrl = url;
      capturedInit = init;
      return {
        ok: true,
        status: 200,
        text: async () => JSON.stringify({ storage_type: "memory", ...payload })
      };
    },
    async () => {
      const res = await updateRuntimeConfig(payload);
      assert.equal(capturedUrl, "/playground/config");
      assert.equal(capturedInit.method, "PUT");
      assert.equal(capturedInit.headers["Content-Type"], "application/json");
      assert.deepEqual(JSON.parse(capturedInit.body), payload);
      assert.equal(res.ok, true);
      assert.equal(res.status, 200);
      assert.equal(res.data.storage_type, "memory");
      assert.equal(res.data.rate_limit_algorithm, "sliding_window");
    }
  );

  await withMockFetch(
    async () => ({
      ok: false,
      status: 400,
      text: async () => JSON.stringify({ error: "invalid runtime settings" })
    }),
    async () => {
      const res = await updateRuntimeConfig(payload);
      assert.equal(res.ok, false);
      assert.equal(res.status, 400);
      assert.deepEqual(res.data, { error: "invalid runtime settings" });
    }
  );

  await withMockFetch(
    async () => ({
      ok: false,
      status: 500,
      text: async () => "Internal Server Error"
    }),
    async () => {
      const res = await updateRuntimeConfig(payload);
      assert.equal(res.ok, false);
      assert.equal(res.status, 500);
      assert.equal(res.data, null);
    }
  );
});
