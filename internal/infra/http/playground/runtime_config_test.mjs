import test from "node:test";
import assert from "node:assert/strict";

import {
  MAX_RUNTIME_REQUESTS,
  MAX_RUNTIME_SECONDS,
  RUNTIME_STEPS,
  buildRuntimePayload,
  clampStep,
  createRuntimeConfigController,
  diffRuntimeConfig,
  formatRuntimeValue,
  stepForField,
  validateRuntimeValues
} from "./assets/js/runtime-config.js";

function validDraft(overrides = {}) {
  return {
    rate_limit_algorithm: "fixed_window",
    fail_open: false,
    trust_proxy: true,
    rate_by_ip_time_window: 5,
    rate_by_ip_max_requests: 2,
    rate_by_ip_blocked_duration: 60,
    enable_token_limiting: true,
    default_token_ttl: 40,
    ...overrides
  };
}

function makeFakeElement(tag = "DIV", initial = {}) {
  const listeners = new Map();
  const classes = new Set();
  const attrs = new Map();

  return {
    tagName: tag,
    value: "",
    checked: false,
    hidden: false,
    disabled: false,
    textContent: "",
    className: "",
    dataset: {},
    children: [],
    ...initial,
    classList: {
      toggle(name, force) {
        if (force) classes.add(name);
        else classes.delete(name);
      },
      contains(name) {
        return classes.has(name);
      }
    },
    setAttribute(name, val) {
      attrs.set(name, String(val));
    },
    removeAttribute(name) {
      attrs.delete(name);
    },
    getAttribute(name) {
      return attrs.has(name) ? attrs.get(name) : null;
    },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    async dispatch(type, event = {}) {
      const fns = listeners.get(type) || [];
      for (const fn of fns) {
        await fn(event);
      }
    },
    replaceChildren() {
      this.children = [];
    },
    appendChild(child) {
      this.children.push(child);
      return child;
    }
  };
}

function withFakeDocument(fn) {
  const prev = globalThis.document;
  globalThis.document = {
    createElement(tag) {
      return makeFakeElement(tag.toUpperCase());
    }
  };
  return Promise.resolve()
    .then(fn)
    .finally(() => {
      if (prev === undefined) delete globalThis.document;
      else globalThis.document = prev;
    });
}

function createFakeElements() {
  return {
    rcToggle: makeFakeElement("BUTTON"),
    rcBody: makeFakeElement("DIV", { hidden: true }),
    runtimeForm: makeFakeElement("FORM"),
    rcStepButtons: RUNTIME_STEPS.map(() => makeFakeElement("BUTTON")),
    rcPanels: RUNTIME_STEPS.map(() => makeFakeElement("SECTION")),
    rcApply: makeFakeElement("BUTTON"),
    rcReset: makeFakeElement("BUTTON"),
    rcStatus: makeFakeElement("P"),
    rcReview: makeFakeElement("UL"),
    rcAlgButtons: [
      makeFakeElement("BUTTON", { dataset: { alg: "fixed_window" } }),
      makeFakeElement("BUTTON", { dataset: { alg: "sliding_window" } })
    ],
    rcAlgHint: makeFakeElement("P"),
    rcInputs: {
      rate_by_ip_time_window: makeFakeElement("INPUT"),
      rate_by_ip_max_requests: makeFakeElement("INPUT"),
      rate_by_ip_blocked_duration: makeFakeElement("INPUT"),
      enable_token_limiting: makeFakeElement("INPUT"),
      default_token_ttl: makeFakeElement("INPUT"),
      fail_open: makeFakeElement("INPUT"),
      trust_proxy: makeFakeElement("INPUT")
    }
  };
}

test("validateRuntimeValues accepts valid bounds and rejects invalid values", () => {
  assert.equal(validateRuntimeValues(validDraft()).valid, true);
  assert.equal(
    validateRuntimeValues(
      validDraft({
        rate_limit_algorithm: "sliding_window",
        rate_by_ip_time_window: MAX_RUNTIME_SECONDS,
        rate_by_ip_max_requests: MAX_RUNTIME_REQUESTS,
        rate_by_ip_blocked_duration: MAX_RUNTIME_SECONDS,
        default_token_ttl: MAX_RUNTIME_SECONDS
      })
    ).valid,
    true
  );

  const invalidCases = [
    ["empty time window", { rate_by_ip_time_window: "" }, "rate_by_ip_time_window"],
    ["zero max requests", { rate_by_ip_max_requests: 0 }, "rate_by_ip_max_requests"],
    ["fractional blocked duration", { rate_by_ip_blocked_duration: 1.5 }, "rate_by_ip_blocked_duration"],
    ["above max requests", { rate_by_ip_max_requests: MAX_RUNTIME_REQUESTS + 1 }, "rate_by_ip_max_requests"],
    ["above max token ttl", { default_token_ttl: MAX_RUNTIME_SECONDS + 1 }, "default_token_ttl"],
    ["unsupported algorithm", { rate_limit_algorithm: "token_bucket" }, "rate_limit_algorithm"]
  ];

  for (const [label, override, expectedField] of invalidCases) {
    const result = validateRuntimeValues(validDraft(override));
    assert.equal(result.valid, false, label);
    assert.ok(result.errors.some((e) => e.field === expectedField), label);
  }
});

test("buildRuntimePayload, formatRuntimeValue, diffRuntimeConfig, stepForField, and clampStep", () => {
  const payload = buildRuntimePayload(validDraft({ rate_by_ip_max_requests: "10", fail_open: 1 }));
  assert.equal(payload.rate_by_ip_max_requests, 10);
  assert.equal(payload.fail_open, true);

  assert.equal(formatRuntimeValue("fail_open", true), "on");
  assert.equal(formatRuntimeValue("enable_token_limiting", false), "off");
  assert.equal(formatRuntimeValue("rate_limit_algorithm", "sliding_window"), "sliding_window");
  assert.equal(formatRuntimeValue("rate_by_ip_max_requests", "7"), "7");

  assert.deepEqual(diffRuntimeConfig(null, validDraft()), []);
  assert.deepEqual(diffRuntimeConfig(validDraft(), validDraft()), []);

  const diff = diffRuntimeConfig(
    validDraft(),
    validDraft({ rate_by_ip_max_requests: 9, fail_open: true, trust_proxy: false, rate_limit_algorithm: "sliding_window" })
  );
  assert.deepEqual(diff, [
    { field: "rate_by_ip_max_requests", label: "RATE_BY_IP_MAX_REQUESTS", from: "2", to: "9" },
    { field: "fail_open", label: "FAIL_OPEN", from: "off", to: "on" },
    { field: "trust_proxy", label: "TRUST_PROXY", from: "on", to: "off" },
    { field: "rate_limit_algorithm", label: "RATE_LIMIT_ALGORITHM", from: "fixed_window", to: "sliding_window" }
  ]);

  assert.equal(stepForField("rate_by_ip_time_window"), 0);
  assert.equal(stepForField("default_token_ttl"), 1);
  assert.equal(stepForField("fail_open"), 2);
  assert.equal(stepForField("trust_proxy"), 2);
  assert.equal(stepForField("rate_limit_algorithm"), 3);
  assert.equal(stepForField("unknown"), 0);

  assert.equal(clampStep(-3), 0);
  assert.equal(clampStep("2"), 2);
  assert.equal(clampStep(99), 3);
  assert.equal(clampStep("nope"), 0);
});

test("createRuntimeConfigController navigates all 4 steps, previews diffs, validates, resets, and applies", async () => {
  await withFakeDocument(async () => {
    const el = createFakeElements();
    const saved = [];
    const appliedCallbacks = [];
    let saveResponse = null;

    const controller = createRuntimeConfigController(el, {
      saveConfig: async (payload) => {
        saved.push(payload);
        return saveResponse(payload);
      },
      onApplied: (cfg) => appliedCallbacks.push(cfg)
    });

    assert.equal(controller.getStep(), 0);
    assert.equal(controller.isOpen(), false);
    assert.equal(el.rcBody.hidden, true);
    assert.equal(el.rcToggle.textContent, "Edit Settings");
    assert.equal(el.rcApply.hidden, false);
    assert.equal(el.rcApply.disabled, true);
    assert.equal(el.rcPanels[0].hidden, false);
    assert.equal(el.rcPanels[1].hidden, true);

    // Toggle button opens/closes panel and openStep opens directly to the target tab.
    await el.rcToggle.dispatch("click");
    assert.equal(controller.isOpen(), true);
    assert.equal(el.rcBody.hidden, false);
    assert.equal(el.rcToggle.textContent, "Hide Settings");
    controller.setOpen(false);
    assert.equal(controller.isOpen(), false);
    controller.openStep(2);
    assert.equal(controller.isOpen(), true);
    assert.equal(controller.getStep(), 2);
    assert.equal(el.rcStepButtons[2].getAttribute("aria-selected"), "true");

    // Calling apply or reset before initial config loads reports loading state safely.
    assert.equal(await controller.apply(), false);
    assert.equal(el.rcStatus.textContent, "Configuration is still loading.");
    controller.reset();
    assert.equal(el.rcStatus.textContent, "Configuration is still loading.");

    const initial = { storage_type: "memory", ...validDraft() };
    controller.load(initial);
    assert.equal(el.rcInputs.rate_by_ip_max_requests.value, "2");
    assert.equal(el.rcInputs.trust_proxy.checked, true);
    assert.equal(el.rcReview.children[0].textContent, "No pending changes.");
    assert.equal(el.rcApply.disabled, true);

    // No-op apply (even via submit from any tab) does not call saveConfig.
    controller.goToStep(0);
    await el.runtimeForm.dispatch("submit", { preventDefault() {} });
    assert.equal(saved.length, 0);
    assert.equal(el.rcStatus.textContent, "No changes to apply.");

    // Invalid value jumps to the tab owning the invalid field and marks aria-invalid.
    el.rcInputs.default_token_ttl.value = "0";
    assert.equal(await controller.apply(), false);
    assert.equal(controller.getStep(), 1);
    assert.equal(el.rcInputs.default_token_ttl.getAttribute("aria-invalid"), "true");
    assert.match(el.rcStatus.textContent, /DEFAULT_TOKEN_TTL/);

    // Reset restores server values and clears aria-invalid.
    await el.rcReset.dispatch("click");
    assert.equal(el.rcInputs.default_token_ttl.value, "40");
    assert.equal(el.rcInputs.default_token_ttl.getAttribute("aria-invalid"), null);

    // Edit across tabs and verify live diff list and Apply button label update immediately.
    el.rcInputs.rate_by_ip_max_requests.value = "12";
    await el.rcInputs.rate_by_ip_max_requests.dispatch("input");
    el.rcInputs.fail_open.checked = true;
    await el.rcInputs.fail_open.dispatch("change");
    el.rcInputs.trust_proxy.checked = false;
    await el.rcInputs.trust_proxy.dispatch("change");
    await el.rcAlgButtons[1].dispatch("click");

    assert.equal(el.rcApply.disabled, false);
    assert.equal(el.rcApply.textContent, "Apply (4 changes)");
    assert.equal(el.rcReview.children.length, 4);
    assert.equal(el.rcReview.children[0].textContent, "RATE_BY_IP_MAX_REQUESTS: 2 → 12");
    assert.equal(el.rcReview.children[1].textContent, "FAIL_OPEN: off → on");
    assert.equal(el.rcReview.children[2].textContent, "TRUST_PROXY: on → off");
    assert.equal(el.rcReview.children[3].textContent, "RATE_LIMIT_ALGORITHM: fixed_window → sliding_window");
    assert.equal(el.rcAlgButtons[1].getAttribute("aria-pressed"), "true");

    // Server error keeps previous applied state and displays error message from any active tab.
    saveResponse = async () => ({ ok: false, status: 400, data: { error: "bad parameter" } });
    controller.goToStep(0);
    await el.runtimeForm.dispatch("submit", { preventDefault() {} });
    assert.equal(saved.length, 1);
    assert.equal(appliedCallbacks.length, 0);
    assert.equal(el.rcStatus.textContent, "Error (400): bad parameter");

    // Network error surfaces cleanly.
    saveResponse = async () => {
      throw new Error("connection refused");
    };
    assert.equal(await controller.apply(), false);
    assert.equal(el.rcStatus.textContent, "Network error: connection refused");

    // Non-JSON 200 response is handled as an error rather than crashing on null data.
    saveResponse = async () => ({ ok: true, status: 200, data: null });
    assert.equal(await controller.apply(), false);
    assert.equal(el.rcStatus.textContent, "Error (200): failed to apply configuration");

    // Successful save updates applied snapshot and invokes onApplied.
    saveResponse = async (payload) => ({ ok: true, status: 200, data: { storage_type: "memory", ...payload } });
    assert.equal(await controller.apply(), true);
    assert.equal(appliedCallbacks.length, 1);
    assert.equal(appliedCallbacks[0].rate_by_ip_max_requests, 12);
    assert.equal(appliedCallbacks[0].trust_proxy, false);
    assert.equal(appliedCallbacks[0].rate_limit_algorithm, "sliding_window");
    assert.equal(el.rcReview.children[0].textContent, "No pending changes.");
    assert.equal(el.rcApply.disabled, true);
    assert.match(el.rcStatus.textContent, /Applied 4 changes/);
  });
});
