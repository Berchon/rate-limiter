import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

import { TOOLTIPS, computeTooltipPosition, initTooltips } from "./assets/js/tooltips.js";

function makeFakeEnv() {
  const docListeners = new Map();
  const winListeners = new Map();
  const bodyChildren = [];

  function makeNode(tag) {
    const attrs = new Map();
    return {
      tagName: tag.toUpperCase(),
      id: "",
      className: "",
      textContent: "",
      hidden: false,
      style: {},
      dataset: {},
      setAttribute(k, v) {
        attrs.set(k, String(v));
      },
      removeAttribute(k) {
        attrs.delete(k);
      },
      getAttribute(k) {
        return attrs.has(k) ? attrs.get(k) : null;
      },
      getBoundingClientRect() {
        return { top: 0, left: 0, bottom: 40, right: 200, width: 200, height: 40 };
      }
    };
  }

  const doc = {
    body: {
      appendChild(child) {
        bodyChildren.push(child);
        return child;
      }
    },
    createElement: makeNode,
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    dispatch(type, event = {}) {
      for (const fn of docListeners.get(type) || []) fn(event);
    }
  };

  const win = {
    innerWidth: 1024,
    innerHeight: 768,
    addEventListener(type, fn) {
      if (!winListeners.has(type)) winListeners.set(type, []);
      winListeners.get(type).push(fn);
    },
    dispatch(type, event = {}) {
      for (const fn of winListeners.get(type) || []) fn(event);
    }
  };

  function makeTipButton(tipKey, rect = { top: 200, left: 400, bottom: 216, right: 416, width: 16, height: 16 }) {
    const btn = makeNode("button");
    btn.dataset.tip = tipKey;
    btn.getBoundingClientRect = () => rect;
    btn.closest = (selector) => (selector === ".help-tip" ? btn : null);
    return btn;
  }

  return { doc, win, bodyChildren, makeTipButton };
}

test("every data-tip attribute in index.html maps to a non-empty entry in TOOLTIPS and is never nested inside a label", () => {
  const html = readFileSync(new URL("./assets/index.html", import.meta.url), "utf8");
  const matches = [...html.matchAll(/data-tip="([^"]+)"/g)].map((m) => m[1]);

  assert.ok(matches.length >= 20, "index.html should expose help tooltips across parameters and UI elements");
  for (const key of matches) {
    assert.equal(typeof TOOLTIPS[key], "string", `missing tooltip text for data-tip="${key}"`);
    assert.ok(TOOLTIPS[key].trim().length > 0, `empty tooltip text for data-tip="${key}"`);
  }

  const envVarPattern = /\b(RATE_BY_IP_|ENABLE_TOKEN_LIMITING|DEFAULT_TOKEN_TTL|FAIL_OPEN|TRUST_PROXY|RATE_LIMIT_ALGORITHM|STORAGE_TYPE)\b/;
  for (const [key, text] of Object.entries(TOOLTIPS)) {
    assert.equal(envVarPattern.test(text), false, `tooltip "${key}" must not expose environment variable key names`);
  }

  const labelBlocks = [...html.matchAll(/<label\b[^>]*>[\s\S]*?<\/label>/gi)].map((m) => m[0]);
  for (const block of labelBlocks) {
    assert.equal(block.includes("help-tip"), false, `help-tip button must not be nested inside <label>: ${block}`);
  }
});

test("computeTooltipPosition prefers top placement, flips to bottom near top edge, and clamps to viewport", () => {
  const centered = computeTooltipPosition({
    anchor: { top: 200, bottom: 216, left: 400, width: 16 },
    tip: { width: 200, height: 40 },
    viewport: { width: 1000, height: 700 }
  });
  assert.equal(centered.placement, "top");
  assert.equal(centered.top, 152);
  assert.equal(centered.left, 308);

  const nearTopLeft = computeTooltipPosition({
    anchor: { top: 10, bottom: 26, left: 4, width: 16 },
    tip: { width: 240, height: 50 },
    viewport: { width: 1000, height: 700 }
  });
  assert.equal(nearTopLeft.placement, "bottom");
  assert.equal(nearTopLeft.top, 34);
  assert.equal(nearTopLeft.left, 8);

  const nearRightEdge = computeTooltipPosition({
    anchor: { top: 300, bottom: 316, left: 990, width: 16 },
    tip: { width: 240, height: 50 },
    viewport: { width: 1000, height: 700 }
  });
  assert.equal(nearRightEdge.left, 752);
});

test("initTooltips handles hover, keyboard focus, click pinning, Escape, and resize", () => {
  const { doc, win, bodyChildren, makeTipButton } = makeFakeEnv();
  const tips = initTooltips(doc, win);
  const btn = makeTipButton("param-ip-max");

  assert.equal(bodyChildren.length, 1);
  assert.equal(tips.bubble.hidden, true);
  assert.equal(tips.bubble.getAttribute("role"), "tooltip");

  // Hover opens and closes tooltip.
  doc.dispatch("mouseover", { target: btn });
  assert.equal(tips.bubble.hidden, false);
  assert.equal(tips.bubble.textContent, TOOLTIPS["param-ip-max"]);
  assert.equal(btn.getAttribute("aria-describedby"), "tooltip-bubble");

  doc.dispatch("mouseout", { target: btn });
  assert.equal(tips.bubble.hidden, true);
  assert.equal(btn.getAttribute("aria-describedby"), null);

  // Click pins tooltip so mouseout does not close it; clicking again toggles it off.
  let prevented = false;
  doc.dispatch("click", { target: btn, preventDefault: () => { prevented = true; } });
  assert.equal(prevented, true);
  assert.equal(tips.bubble.hidden, false);

  doc.dispatch("mouseout", { target: btn });
  assert.equal(tips.bubble.hidden, false);

  doc.dispatch("click", { target: btn, preventDefault() {} });
  assert.equal(tips.bubble.hidden, true);

  // Pinning and dismissing via click outside or Escape.
  doc.dispatch("click", { target: btn, preventDefault() {} });
  assert.equal(tips.bubble.hidden, false);
  doc.dispatch("click", { target: { closest: () => null } });
  assert.equal(tips.bubble.hidden, true);

  // Focus opens, Escape dismisses.
  doc.dispatch("focusin", { target: btn });
  assert.equal(tips.bubble.hidden, false);
  doc.dispatch("keydown", { key: "Escape" });
  assert.equal(tips.bubble.hidden, true);

  // Resize dismisses visible tooltip.
  doc.dispatch("focusin", { target: btn });
  assert.equal(tips.bubble.hidden, false);
  win.dispatch("resize");
  assert.equal(tips.bubble.hidden, true);

  // Unknown tooltip key stays hidden.
  const unknownBtn = makeTipButton("nonexistent");
  doc.dispatch("mouseover", { target: unknownBtn });
  assert.equal(tips.bubble.hidden, true);

  // Handoff: mouseout or focusout on an inactive button must not dismiss another active tooltip.
  const btnA = makeTipButton("param-ip-window");
  const btnB = makeTipButton("param-ip-blocked");
  doc.dispatch("mouseover", { target: btnA });
  doc.dispatch("focusin", { target: btnB });
  assert.equal(tips.bubble.textContent, TOOLTIPS["param-ip-blocked"]);
  assert.equal(btnA.getAttribute("aria-describedby"), null);
  assert.equal(btnB.getAttribute("aria-describedby"), "tooltip-bubble");

  doc.dispatch("mouseout", { target: btnA });
  assert.equal(tips.bubble.hidden, false, "mouseout from inactive button A must not hide button B's tooltip");
  assert.equal(tips.bubble.textContent, TOOLTIPS["param-ip-blocked"]);

  doc.dispatch("focusout", { target: btnA });
  assert.equal(tips.bubble.hidden, false, "focusout from inactive button A must not hide button B's tooltip");

  doc.dispatch("focusout", { target: btnB });
  assert.equal(tips.bubble.hidden, true);
});
