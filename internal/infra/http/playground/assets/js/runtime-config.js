import { parseOptionalNumber } from "./logic.js";

export const MAX_RUNTIME_SECONDS = 365 * 24 * 60 * 60;
export const MAX_RUNTIME_REQUESTS = 1000000;

export const ALGORITHMS = {
  fixed_window: {
    label: "Fixed Window",
    hint: "Counts requests in discrete windows. Cheapest option, but a client can burst at the window edges."
  },
  sliding_window: {
    label: "Sliding Window",
    hint: "Tracks every request timestamp over a rolling window. Smoother and stricter, at the cost of more stored state."
  }
};

export const RUNTIME_STEPS = [
  { id: "ip", title: "IP Limits", fields: ["rate_by_ip_time_window", "rate_by_ip_max_requests", "rate_by_ip_blocked_duration"] },
  { id: "tokens", title: "Token Policy", fields: ["enable_token_limiting", "default_token_ttl"] },
  { id: "resilience", title: "Resilience", fields: ["fail_open", "trust_proxy"] },
  { id: "algorithm", title: "Algorithm", fields: ["rate_limit_algorithm"] }
];

export const FIELD_LABELS = {
  rate_by_ip_time_window: "RATE_BY_IP_TIME_WINDOW",
  rate_by_ip_max_requests: "RATE_BY_IP_MAX_REQUESTS",
  rate_by_ip_blocked_duration: "RATE_BY_IP_BLOCKED_DURATION",
  enable_token_limiting: "ENABLE_TOKEN_LIMITING",
  default_token_ttl: "DEFAULT_TOKEN_TTL",
  fail_open: "FAIL_OPEN",
  trust_proxy: "TRUST_PROXY",
  rate_limit_algorithm: "RATE_LIMIT_ALGORITHM"
};

const NUMERIC_BOUNDS = {
  rate_by_ip_time_window: MAX_RUNTIME_SECONDS,
  rate_by_ip_max_requests: MAX_RUNTIME_REQUESTS,
  rate_by_ip_blocked_duration: MAX_RUNTIME_SECONDS,
  default_token_ttl: MAX_RUNTIME_SECONDS
};

const BOOLEAN_FIELDS = ["enable_token_limiting", "fail_open", "trust_proxy"];
const NUMERIC_INPUT_FIELDS = Object.keys(NUMERIC_BOUNDS);

export function validateRuntimeValues(values) {
  const errors = [];

  for (const [field, max] of Object.entries(NUMERIC_BOUNDS)) {
    const n = parseOptionalNumber(values[field]);
    if (!Number.isInteger(n) || n < 1 || n > max) {
      errors.push({ field, message: `${FIELD_LABELS[field]} must be a whole number between 1 and ${max}.` });
    }
  }

  if (!Object.hasOwn(ALGORITHMS, values.rate_limit_algorithm)) {
    errors.push({ field: "rate_limit_algorithm", message: `${FIELD_LABELS.rate_limit_algorithm} must be fixed_window or sliding_window.` });
  }

  return { valid: errors.length === 0, errors };
}

export function buildRuntimePayload(values) {
  return {
    rate_limit_algorithm: values.rate_limit_algorithm,
    fail_open: Boolean(values.fail_open),
    trust_proxy: Boolean(values.trust_proxy),
    rate_by_ip_time_window: Number(values.rate_by_ip_time_window),
    rate_by_ip_max_requests: Number(values.rate_by_ip_max_requests),
    rate_by_ip_blocked_duration: Number(values.rate_by_ip_blocked_duration),
    enable_token_limiting: Boolean(values.enable_token_limiting),
    default_token_ttl: Number(values.default_token_ttl)
  };
}

export function formatRuntimeValue(field, value) {
  if (BOOLEAN_FIELDS.includes(field)) return value ? "on" : "off";
  if (field === "rate_limit_algorithm") return String(value);
  return String(Number(value));
}

export function diffRuntimeConfig(applied, draft) {
  if (!applied) return [];

  const payload = buildRuntimePayload(draft);
  const changes = [];
  for (const step of RUNTIME_STEPS) {
    for (const field of step.fields) {
      if (payload[field] !== applied[field]) {
        changes.push({
          field,
          label: FIELD_LABELS[field],
          from: formatRuntimeValue(field, applied[field]),
          to: formatRuntimeValue(field, payload[field])
        });
      }
    }
  }
  return changes;
}

export function stepForField(field) {
  const index = RUNTIME_STEPS.findIndex((step) => step.fields.includes(field));
  return index === -1 ? 0 : index;
}

export function clampStep(step) {
  const n = Math.trunc(Number(step));
  if (!Number.isFinite(n) || n < 0) return 0;
  return Math.min(RUNTIME_STEPS.length - 1, n);
}

export function createRuntimeConfigController(el, deps) {
  let applied = null;
  let step = 0;
  let algorithm = "fixed_window";
  let busy = false;
  let open = el.rcBody ? !el.rcBody.hidden : true;

  function readDraft() {
    const draft = { rate_limit_algorithm: algorithm };
    for (const field of NUMERIC_INPUT_FIELDS) {
      draft[field] = el.rcInputs[field].value;
    }
    for (const field of BOOLEAN_FIELDS) {
      draft[field] = el.rcInputs[field].checked;
    }
    return draft;
  }

  function setStatus(text, kind) {
    el.rcStatus.textContent = text;
    el.rcStatus.className = `helper-text rc-status rc-status-${kind}`;
  }

  function markInvalid(fields) {
    for (const [field, input] of Object.entries(el.rcInputs)) {
      if (fields.includes(field)) {
        input.setAttribute("aria-invalid", "true");
      } else {
        input.removeAttribute("aria-invalid");
      }
    }
  }

  function renderStep() {
    el.rcPanels.forEach((panel, index) => {
      panel.hidden = index !== step;
    });
    el.rcStepButtons.forEach((button, index) => {
      const selected = index === step;
      button.classList.toggle("stepper-active", selected);
      button.setAttribute("aria-selected", String(selected));
    });
  }

  function renderOpenState() {
    if (el.rcBody) {
      el.rcBody.hidden = !open;
    }
    if (el.rcToggle) {
      el.rcToggle.setAttribute("aria-expanded", String(open));
      el.rcToggle.textContent = open ? "Hide Settings" : "Edit Settings";
    }
  }

  function setOpen(next) {
    open = Boolean(next);
    renderOpenState();
    return open;
  }

  function openStep(next) {
    goToStep(next);
    setOpen(true);
    return step;
  }

  function renderAlgorithm() {
    el.rcAlgButtons.forEach((button) => {
      const selected = button.dataset.alg === algorithm;
      button.classList.toggle("seg-active", selected);
      button.setAttribute("aria-pressed", String(selected));
    });
    el.rcAlgHint.textContent = ALGORITHMS[algorithm] ? ALGORITHMS[algorithm].hint : "";
  }

  function renderApplyButton(changeCount) {
    el.rcApply.disabled = busy || changeCount === 0;
    el.rcApply.textContent = changeCount > 0
      ? `Apply (${changeCount} change${changeCount === 1 ? "" : "s"})`
      : "Apply Configuration";
  }

  function renderReview() {
    const changes = diffRuntimeConfig(applied, readDraft());
    el.rcReview.replaceChildren();
    renderApplyButton(changes.length);

    if (changes.length === 0) {
      el.rcReview.appendChild(buildReviewItem("No pending changes.", "rc-review-empty"));
      return;
    }
    for (const change of changes) {
      el.rcReview.appendChild(buildReviewItem(`${change.label}: ${change.from} → ${change.to}`, "rc-review-change"));
    }
  }

  function buildReviewItem(text, className) {
    const item = document.createElement("li");
    item.className = className;
    item.textContent = text;
    return item;
  }

  function goToStep(next) {
    step = clampStep(next);
    renderStep();
    return step;
  }

  function setAlgorithm(next) {
    if (!Object.hasOwn(ALGORITHMS, next)) return;
    algorithm = next;
    renderAlgorithm();
    renderReview();
  }

  function load(cfg) {
    applied = cfg;
    for (const field of NUMERIC_INPUT_FIELDS) {
      el.rcInputs[field].value = String(cfg[field]);
    }
    for (const field of BOOLEAN_FIELDS) {
      el.rcInputs[field].checked = Boolean(cfg[field]);
    }
    algorithm = Object.hasOwn(ALGORITHMS, cfg.rate_limit_algorithm) ? cfg.rate_limit_algorithm : "fixed_window";
    markInvalid([]);
    renderAlgorithm();
    renderReview();
  }

  function reset() {
    if (!applied) {
      setStatus("Configuration is still loading.", "info");
      return;
    }
    load(applied);
    setStatus("Form reset to the values currently applied on the server.", "info");
  }

  async function apply() {
    if (busy) return false;
    if (!applied) {
      setStatus("Configuration is still loading.", "info");
      return false;
    }

    const draft = readDraft();
    const { valid, errors } = validateRuntimeValues(draft);
    markInvalid(errors.map((e) => e.field));
    if (!valid) {
      goToStep(stepForField(errors[0].field));
      setStatus(errors[0].message, "err");
      return false;
    }

    const changes = diffRuntimeConfig(applied, draft);
    if (changes.length === 0) {
      setStatus("No changes to apply.", "info");
      return false;
    }

    busy = true;
    el.rcApply.disabled = true;
    try {
      const { ok, status, data } = await deps.saveConfig(buildRuntimePayload(draft));
      if (!ok || !data) {
        const message = data && data.error ? data.error : "failed to apply configuration";
        setStatus(`Error (${status}): ${message}`, "err");
        return false;
      }

      load(data);
      deps.onApplied(data);
      setStatus(`Applied ${changes.length} change${changes.length === 1 ? "" : "s"} — effective from the next request.`, "ok");
      return true;
    } catch (err) {
      setStatus(`Network error: ${err.message}`, "err");
      return false;
    } finally {
      busy = false;
      renderReview();
    }
  }

  function bindEvents() {
    if (el.rcToggle) {
      el.rcToggle.addEventListener("click", () => setOpen(!open));
    }
    el.rcStepButtons.forEach((button, index) => {
      button.addEventListener("click", () => goToStep(index));
    });
    el.rcReset.addEventListener("click", reset);
    el.rcAlgButtons.forEach((button) => {
      button.addEventListener("click", () => setAlgorithm(button.dataset.alg));
    });
    for (const input of Object.values(el.rcInputs)) {
      input.addEventListener("input", renderReview);
      input.addEventListener("change", renderReview);
    }
    el.runtimeForm.addEventListener("submit", async (event) => {
      event.preventDefault();
      await apply();
    });
  }

  bindEvents();
  renderStep();
  renderOpenState();
  renderApplyButton(0);

  return {
    load,
    apply,
    reset,
    goToStep,
    setOpen,
    openStep,
    setAlgorithm,
    readDraft,
    isOpen: () => open,
    getStep: () => step
  };
}
