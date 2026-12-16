export function queryElements() {
  return {
    envVersionBadge: document.getElementById("env-version-badge"),
    healthBadge: document.getElementById("health-badge"),
    healthText: document.getElementById("health-text"),
    btnHealth: document.getElementById("btn-health"),
    cfgStorage: document.getElementById("cfg-storage"),
    cfgAlgorithm: document.getElementById("cfg-algorithm"),
    cfgFailPolicy: document.getElementById("cfg-fail-policy"),
    cfgTrustProxy: document.getElementById("cfg-trust-proxy"),
    cfgIpLimit: document.getElementById("cfg-ip-limit"),
    cfgTokenLimiting: document.getElementById("cfg-token-limiting"),
    editableChips: document.querySelectorAll(".runtime-chip-editable"),
    policyBanner: document.getElementById("policy-banner"),
    policyTitle: document.getElementById("policy-title"),
    policyDesc: document.getElementById("policy-desc"),
    presetChips: document.querySelectorAll(".preset-chip"),
    tokenForm: document.getElementById("token-form"),
    inputWindow: document.getElementById("input-window"),
    inputMax: document.getElementById("input-max"),
    inputBlocked: document.getElementById("input-blocked"),
    inputTtl: document.getElementById("input-ttl"),
    btnCreateToken: document.getElementById("btn-create-token"),
    toggleApiKey: document.getElementById("toggle-api-key"),
    inputToken: document.getElementById("input-token"),
    btnCopyToken: document.getElementById("btn-copy-token"),
    tokenMeta: document.getElementById("token-meta"),
    btnSingle: document.getElementById("btn-single"),
    modeSeq: document.getElementById("mode-seq"),
    modeConc: document.getElementById("mode-conc"),
    inputBurst: document.getElementById("input-burst"),
    btnBurst: document.getElementById("btn-burst"),
    inputClientIp: document.getElementById("input-client-ip"),
    btnClearIp: document.getElementById("btn-clear-ip"),
    curlPreview: document.getElementById("curl-preview"),
    btnCopyCurl: document.getElementById("btn-copy-curl"),
    quotaSummary: document.getElementById("quota-summary"),
    quotaPct: document.getElementById("quota-pct"),
    retryCountdown: document.getElementById("retry-countdown"),
    quotaBar: document.getElementById("quota-bar"),
    ttlBar: document.getElementById("ttl-bar"),
    statStatus: document.getElementById("stat-status"),
    statLatency: document.getElementById("stat-latency"),
    statLimit: document.getElementById("stat-limit"),
    statRemaining: document.getElementById("stat-remaining"),
    statReset: document.getElementById("stat-reset"),
    statRetry: document.getElementById("stat-retry"),
    filterTabs: document.querySelectorAll(".filter-tab"),
    countAll: document.getElementById("count-all"),
    count200: document.getElementById("count-200"),
    count429: document.getElementById("count-429"),
    countErr: document.getElementById("count-err"),
    requestLog: document.getElementById("request-log"),
    btnClearLog: document.getElementById("btn-clear-log"),
    ...queryRuntimeConfigElements()
  };
}

function queryRuntimeConfigElements() {
  return {
    rcCard: document.getElementById("rc-card"),
    rcToggle: document.getElementById("rc-toggle"),
    rcBody: document.getElementById("rc-body"),
    runtimeForm: document.getElementById("runtime-form"),
    rcStepButtons: document.querySelectorAll(".stepper-btn"),
    rcPanels: document.querySelectorAll(".rc-panel"),
    rcApply: document.getElementById("rc-apply"),
    rcReset: document.getElementById("rc-reset"),
    rcStatus: document.getElementById("rc-status"),
    rcReview: document.getElementById("rc-review"),
    rcAlgButtons: document.querySelectorAll(".rc-alg-btn"),
    rcAlgHint: document.getElementById("rc-alg-hint"),
    rcInputs: {
      rate_by_ip_time_window: document.getElementById("rc-ip-window"),
      rate_by_ip_max_requests: document.getElementById("rc-ip-max"),
      rate_by_ip_blocked_duration: document.getElementById("rc-ip-blocked"),
      enable_token_limiting: document.getElementById("rc-token-limiting"),
      default_token_ttl: document.getElementById("rc-token-ttl"),
      fail_open: document.getElementById("rc-fail-open"),
      trust_proxy: document.getElementById("rc-trust-proxy")
    }
  };
}

export function setClampedText(node, text) {
  node.textContent = text;
  node.title = text;
}

const copyButtonState = new WeakMap();

export async function copyWithFeedback(button, text) {
  if (!text) return;

  let entry = copyButtonState.get(button);
  if (!entry) {
    entry = { originalLabel: button.textContent, timer: null };
    copyButtonState.set(button, entry);
  }
  if (entry.timer) {
    clearTimeout(entry.timer);
    entry.timer = null;
  }

  try {
    if (!navigator.clipboard || typeof navigator.clipboard.writeText !== "function") {
      throw new Error("clipboard unavailable");
    }
    await navigator.clipboard.writeText(text);
    button.textContent = "Copied!";
  } catch {
    button.textContent = "Copy failed";
  }

  entry.timer = setTimeout(() => {
    button.textContent = entry.originalLabel;
    entry.timer = null;
  }, 1100);
}

export function buildEmptyState(message, hint) {
  const wrap = document.createElement("div");
  wrap.className = "empty-state";

  const heading = document.createElement("p");
  heading.textContent = message;

  const subtitle = document.createElement("span");
  subtitle.textContent = hint;

  wrap.appendChild(heading);
  wrap.appendChild(subtitle);
  return wrap;
}

function buildStatusBadge(status) {
  const badge = document.createElement("span");
  const kind = status === 200 ? "ok" : status === 429 ? "err" : "warn";
  badge.className = `badge badge-${kind}`;
  badge.textContent = status > 0 ? `HTTP ${status}` : "NET ERR";
  return badge;
}

function buildStreamRowTop(item) {
  const top = document.createElement("div");
  top.className = "stream-row-top";

  const left = document.createElement("span");
  left.className = "stream-row-left";

  const modeTag = document.createElement("span");
  modeTag.className = "mode-tag";
  modeTag.textContent = item.mode;

  left.appendChild(buildStatusBadge(item.status));
  left.appendChild(modeTag);
  left.appendChild(document.createTextNode(`${item.time} · ${item.latencyMs}ms`));

  const right = document.createElement("span");
  right.className = "stream-row-right";
  const retryPart = item.retryAfter ? ` · Retry ${item.retryAfter}s` : "";
  right.textContent = `Rem ${item.remaining ?? "—"}/${item.limit ?? "—"} · Reset ${item.reset ?? "—"}s${retryPart}`;

  top.appendChild(left);
  top.appendChild(right);
  return top;
}

export function buildStreamRow(item) {
  const row = document.createElement("div");
  row.className = "stream-row tabular";

  const body = document.createElement("div");
  body.className = "stream-row-body";
  body.textContent = item.bodyText;

  row.appendChild(buildStreamRowTop(item));
  row.appendChild(body);
  return row;
}
