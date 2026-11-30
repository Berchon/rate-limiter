import test from "node:test";
import assert from "node:assert/strict";

import { buildEmptyState, buildStreamRow, copyWithFeedback, setClampedText } from "./assets/js/dom.js";

function withFakeDocument(fn) {
  const previousDocument = globalThis.document;
  globalThis.document = {
    createElement(tag) {
      return {
        tagName: tag.toUpperCase(),
        className: "",
        textContent: "",
        title: "",
        children: [],
        appendChild(child) {
          this.children.push(child);
          return child;
        }
      };
    },
    createTextNode(text) {
      return { nodeType: 3, textContent: String(text) };
    }
  };

  try {
    fn();
  } finally {
    if (previousDocument === undefined) {
      delete globalThis.document;
    } else {
      globalThis.document = previousDocument;
    }
  }
}

test("setClampedText assigns both textContent and title", () => {
  const node = { textContent: "", title: "" };
  setClampedText(node, "Active token policy");
  assert.equal(node.textContent, "Active token policy");
  assert.equal(node.title, "Active token policy");
});

test("buildEmptyState creates empty-state container with heading and hint", () => {
  withFakeDocument(() => {
    const el = buildEmptyState("No traffic recorded yet.", "Press Send Request.");
    assert.equal(el.className, "empty-state");
    assert.equal(el.children.length, 2);
    assert.equal(el.children[0].tagName, "P");
    assert.equal(el.children[0].textContent, "No traffic recorded yet.");
    assert.equal(el.children[1].tagName, "SPAN");
    assert.equal(el.children[1].textContent, "Press Send Request.");
  });
});

test("buildStreamRow renders status badges, header metadata, retry suffix, and fallbacks", () => {
  withFakeDocument(() => {
    const cases = [
      {
        name: "200 OK without retry-after",
        item: {
          status: 200,
          mode: "IP",
          time: "12:00:00",
          latencyMs: 9,
          remaining: "1",
          limit: "2",
          reset: "5",
          retryAfter: null,
          bodyText: "protected content"
        },
        wantBadgeClass: "badge badge-ok",
        wantBadgeText: "HTTP 200",
        wantRightText: "Rem 1/2 · Reset 5s"
      },
      {
        name: "429 Too Many Requests with retry-after",
        item: {
          status: 429,
          mode: "TOKEN",
          time: "12:00:01",
          latencyMs: 4,
          remaining: "0",
          limit: "5",
          reset: "30",
          retryAfter: "30",
          bodyText: '{"error":"rate limited"}'
        },
        wantBadgeClass: "badge badge-err",
        wantBadgeText: "HTTP 429",
        wantRightText: "Rem 0/5 · Reset 30s · Retry 30s"
      },
      {
        name: "503 Service Unavailable with missing quota headers",
        item: {
          status: 503,
          mode: "IP",
          time: "12:00:02",
          latencyMs: 11,
          remaining: null,
          limit: null,
          reset: null,
          retryAfter: null,
          bodyText: '{"error":"service temporarily unavailable"}'
        },
        wantBadgeClass: "badge badge-warn",
        wantBadgeText: "HTTP 503",
        wantRightText: "Rem —/— · Reset —s"
      },
      {
        name: "network error status 0",
        item: {
          status: 0,
          mode: "IP (fallback)",
          time: "12:00:03",
          latencyMs: 0,
          remaining: null,
          limit: null,
          reset: null,
          retryAfter: null,
          bodyText: "Network error: failed to fetch"
        },
        wantBadgeClass: "badge badge-warn",
        wantBadgeText: "NET ERR",
        wantRightText: "Rem —/— · Reset —s"
      }
    ];

    for (const tc of cases) {
      const row = buildStreamRow(tc.item);
      assert.equal(row.className, "stream-row tabular", tc.name);
      assert.equal(row.children.length, 2, tc.name);

      const [top, body] = row.children;
      assert.equal(top.className, "stream-row-top", tc.name);
      const [left, right] = top.children;
      assert.equal(left.className, "stream-row-left", tc.name);
      assert.equal(right.className, "stream-row-right", tc.name);

      const [badge, modeTag, metaText] = left.children;
      assert.equal(badge.className, tc.wantBadgeClass, tc.name);
      assert.equal(badge.textContent, tc.wantBadgeText, tc.name);
      assert.equal(modeTag.className, "mode-tag", tc.name);
      assert.equal(modeTag.textContent, tc.item.mode, tc.name);
      assert.equal(metaText.textContent, `${tc.item.time} · ${tc.item.latencyMs}ms`, tc.name);

      assert.equal(right.textContent, tc.wantRightText, tc.name);
      assert.equal(body.className, "stream-row-body", tc.name);
      assert.equal(body.textContent, tc.item.bodyText, tc.name);
    }
  });
});

test("copyWithFeedback preserves original label across rapid double-clicks", async () => {
  const originalNavigator = globalThis.navigator;
  const originalSetTimeout = globalThis.setTimeout;
  const originalClearTimeout = globalThis.clearTimeout;

  const timers = new Map();
  let nextId = 1;
  globalThis.setTimeout = (fn) => {
    const id = nextId++;
    timers.set(id, fn);
    return id;
  };
  globalThis.clearTimeout = (id) => {
    timers.delete(id);
  };
  Object.defineProperty(globalThis, "navigator", {
    configurable: true,
    value: { clipboard: { writeText: async () => {} } }
  });

  try {
    const button = { textContent: "Copy" };
    await copyWithFeedback(button, "tok-1");
    assert.equal(button.textContent, "Copied!");

    // Second click while "Copied!" is still displayed must not overwrite originalLabel.
    await copyWithFeedback(button, "tok-1");
    assert.equal(button.textContent, "Copied!");
    assert.equal(timers.size, 1);

    const [remainingTimer] = timers.values();
    remainingTimer();
    assert.equal(button.textContent, "Copy");
  } finally {
    Object.defineProperty(globalThis, "navigator", { configurable: true, value: originalNavigator });
    globalThis.setTimeout = originalSetTimeout;
    globalThis.clearTimeout = originalClearTimeout;
  }
});
