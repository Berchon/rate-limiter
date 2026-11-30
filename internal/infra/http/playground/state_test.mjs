import test from "node:test";
import assert from "node:assert/strict";

import { createPlaygroundState } from "./assets/js/state.js";

test("createPlaygroundState returns isolated default state instances", () => {
  const s1 = createPlaygroundState();
  const s2 = createPlaygroundState();

  assert.equal(s1.tokenLimitingEnabled, true);
  assert.equal(s1.ipMaxConfigured, 0);
  assert.equal(s1.burstMode, "sequential");
  assert.equal(s1.activeFilter, "all");
  assert.equal(s1.currentCurlCommand, "curl -i /protected");
  assert.ok(s1.knownTokens instanceof Map);
  assert.ok(s1.bucketSnapshots instanceof Map);
  assert.ok(Array.isArray(s1.entries));

  s1.knownTokens.set("tok-1", { maxRequests: 5 });
  s1.entries.push({ status: 200 });
  assert.equal(s2.knownTokens.size, 0);
  assert.equal(s2.entries.length, 0);
});
