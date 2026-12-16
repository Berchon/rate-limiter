import { createAPIKey, fetchHealth, fetchProtected, fetchRuntimeConfig, updateRuntimeConfig } from "./api.js";
import { buildEmptyState, buildStreamRow, copyWithFeedback, queryElements, setClampedText } from "./dom.js";
import {
  buildCurlCommand,
  clampBurstCount,
  classifyHttpStatus,
  computeTimerHop,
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
} from "./logic.js";
import { createPlaygroundState } from "./state.js";
import { createRuntimeConfigController } from "./runtime-config.js";
import { createThermometerController } from "./thermometer.js";
import { initTooltips } from "./tooltips.js";

const el = queryElements();
const state = createPlaygroundState();
let tokenExpiryTimer = null;

function currentToken() {
  return sanitizeTokenInput(el.inputToken.value);
}

function currentClientIP() {
  return sanitizeTokenInput(el.inputClientIp ? el.inputClientIp.value : "");
}

function activeBucket() {
  const token = currentToken();
  return resolveActiveBucketKey({
    toggleOn: el.toggleApiKey.checked,
    token,
    tokenLimitingEnabled: state.tokenLimitingEnabled,
    knownToken: state.knownTokens.get(token),
    nowMs: Date.now(),
    clientIP: currentClientIP(),
    trustProxy: state.trustProxy !== false
  });
}

function expectedLimitForActiveBucket() {
  if (activeBucket().startsWith("token:")) {
    const known = state.knownTokens.get(currentToken());
    if (known) {
      return known.maxRequests;
    }
  }
  return state.ipMaxConfigured;
}

const thermometer = createThermometerController(el, state, activeBucket, expectedLimitForActiveBucket);

function setHealthBadge(text, kind) {
  el.healthText.textContent = text;
  el.healthBadge.className = `status-pill status-${kind} tabular`;
}

async function checkHealth() {
  setHealthBadge("Checking...", "neutral");
  try {
    const { ok, status, latencyMs, data } = await fetchHealth();
    if (ok && data && data.status) {
      setHealthBadge(`${data.status} · ${latencyMs}ms`, "ok");
    } else {
      setHealthBadge(`HTTP ${status}`, "err");
    }
  } catch {
    setHealthBadge("Unreachable", "err");
  }
}

function renderRuntimeConfig(cfg) {
  if (el.envVersionBadge) {
    const badgeText = formatEnvVersionBadge(cfg.environment, cfg.version);
    el.envVersionBadge.textContent = badgeText;
    el.envVersionBadge.hidden = badgeText === "";
  }

  state.tokenLimitingEnabled = Boolean(cfg.enable_token_limiting);
  state.trustProxy = cfg.trust_proxy !== false;
  state.ipMaxConfigured = Number(cfg.rate_by_ip_max_requests) || 0;

  el.cfgStorage.textContent = cfg.storage_type || "—";
  el.cfgAlgorithm.textContent = cfg.rate_limit_algorithm || "—";
  el.cfgFailPolicy.textContent = cfg.fail_open ? "fail-open (allow)" : "fail-closed (503)";
  el.cfgFailPolicy.style.color = cfg.fail_open ? "var(--warn)" : "var(--ok)";
  if (el.cfgTrustProxy) {
    el.cfgTrustProxy.textContent = state.trustProxy ? "trust X-Forwarded-For" : "RemoteAddr only";
    el.cfgTrustProxy.style.color = state.trustProxy ? "var(--text-primary)" : "var(--ok)";
  }
  el.cfgIpLimit.textContent = `${cfg.rate_by_ip_max_requests} req / ${cfg.rate_by_ip_time_window}s · block ${cfg.rate_by_ip_blocked_duration}s`;
  el.cfgTokenLimiting.textContent = cfg.enable_token_limiting
    ? `enabled (TTL ${cfg.default_token_ttl}s)`
    : "disabled (IP only)";

  syncPolicyAndCurl();
}

const runtimeConfig = createRuntimeConfigController(el, {
  saveConfig: updateRuntimeConfig,
  onApplied: renderRuntimeConfig
});

async function loadRuntimeConfig() {
  try {
    const cfg = await fetchRuntimeConfig();
    if (!cfg) return;

    renderRuntimeConfig(cfg);
    runtimeConfig.load(cfg);
  } catch {
    // Keep default placeholders when config fetch fails.
  }
}

function setTokenMetaMessage(text, colorVar) {
  el.tokenMeta.style.color = colorVar;
  setClampedText(el.tokenMeta, text);
}

function syncTokenMeta() {
  const token = currentToken();
  const meta = resolveTokenMeta({
    token,
    knownToken: state.knownTokens.get(token),
    nowMs: Date.now()
  });
  setTokenMetaMessage(meta.text, meta.colorVar);
}

function syncPolicyAndCurl() {
  const token = currentToken();
  const clientIP = currentClientIP();
  const toggleOn = el.toggleApiKey.checked;
  const known = state.knownTokens.get(token);
  const isKnownExpired = isTokenExpired(known, Date.now());

  el.btnCopyToken.disabled = token === "";
  if (el.btnClearIp) {
    el.btnClearIp.disabled = clientIP === "";
  }

  const banner = resolvePolicyBanner({
    toggleOn,
    token,
    tokenLimitingEnabled: state.tokenLimitingEnabled,
    isKnownExpired
  });
  el.policyBanner.className = banner.bannerClass;
  setClampedText(el.policyTitle, banner.title);
  setClampedText(el.policyDesc, banner.description);

  state.currentCurlCommand = buildCurlCommand({
    origin: window.location.origin,
    toggleOn,
    token,
    clientIP
  });
  setClampedText(el.curlPreview, state.currentCurlCommand);

  thermometer.renderActiveBucket();
}

function watchTokenExpiry(token, expiresAtMs) {
  if (tokenExpiryTimer) {
    clearTimeout(tokenExpiryTimer);
    tokenExpiryTimer = null;
  }

  const hopMs = computeTimerHop(expiresAtMs - Date.now());
  if (hopMs <= 0) return;

  tokenExpiryTimer = setTimeout(() => {
    if (Date.now() < expiresAtMs) {
      watchTokenExpiry(token, expiresAtMs);
      return;
    }
    if (currentToken() === token) {
      syncTokenMeta();
      syncPolicyAndCurl();
    }
  }, hopMs);
}

function readTokenFormPayload() {
  return {
    time_window: Number(el.inputWindow.value),
    max_requests: Number(el.inputMax.value),
    blocked_duration: Number(el.inputBlocked.value),
    token_ttl: Number(el.inputTtl.value)
  };
}

function activateCreatedToken(data) {
  const expiresAtMs = Date.parse(data.expires_at);
  state.knownTokens.set(data.token, {
    maxRequests: Number(data.max_requests),
    timeWindow: Number(data.time_window),
    blockedDuration: Number(data.blocked_duration),
    expiresAt: data.expires_at,
    expiresAtMs
  });

  el.inputToken.value = data.token;
  el.toggleApiKey.checked = true;
  syncTokenMeta();
  watchTokenExpiry(data.token, expiresAtMs);
  syncPolicyAndCurl();
}

async function requestNewToken() {
  el.btnCreateToken.disabled = true;
  try {
    const { ok, status, data } = await createAPIKey(readTokenFormPayload());
    if (!ok) {
      const errMsg = data && data.error ? data.error : "failed to create token";
      setTokenMetaMessage(`Error (${status}): ${errMsg}`, "var(--err)");
      return false;
    }

    activateCreatedToken(data);
    return true;
  } catch (err) {
    setTokenMetaMessage(`Network error: ${err.message}`, "var(--err)");
    return false;
  } finally {
    el.btnCreateToken.disabled = false;
  }
}

async function handleToggleApiKeyChange() {
  if (el.toggleApiKey.checked && currentToken() === "") {
    el.toggleApiKey.disabled = true;
    setTokenMetaMessage("Generating a fresh API key automatically...", "var(--text-secondary)");
    try {
      const created = await requestNewToken();
      if (!created) {
        syncPolicyAndCurl();
      }
    } finally {
      el.toggleApiKey.disabled = false;
    }
    return;
  }
  syncPolicyAndCurl();
}

function recordStreamEntry(entry) {
  const time = new Date().toLocaleTimeString([], { hour12: false });

  state.entries.unshift({
    ...entry,
    time,
    bucket: classifyHttpStatus(entry.status)
  });

  if (state.entries.length > 60) {
    state.entries.pop();
  }
  renderStream();
}

function renderStream() {
  const { counts, visible } = summarizeStream(state.entries, state.activeFilter);

  el.countAll.textContent = `${counts.all}`;
  el.count200.textContent = `${counts.ok}`;
  el.count429.textContent = `${counts.blocked}`;
  el.countErr.textContent = `${counts.err}`;

  el.requestLog.replaceChildren();
  if (visible.length === 0) {
    const empty = state.entries.length === 0;
    const message = empty ? "No traffic recorded yet." : "No requests match this filter.";
    const hint = empty
      ? "Press Send Request or Ctrl + Enter to inspect live rate-limit headers."
      : "Switch back to All or trigger new requests.";
    el.requestLog.appendChild(buildEmptyState(message, hint));
    return;
  }

  const fragment = document.createDocumentFragment();
  for (const item of visible) {
    fragment.appendChild(buildStreamRow(item));
  }
  el.requestLog.appendChild(fragment);
}

function markServerTokenExpired(known) {
  known.expiresAtMs = Date.now() - 1;
  syncTokenMeta();
  syncPolicyAndCurl();
}

function recordProtectedSuccess(toggleOn, token, bucket, status, latencyMs, headers, rlHeaders, bodyText) {
  thermometer.recordSnapshot(bucket, status, latencyMs, headers);
  recordStreamEntry({
    mode: resolveStreamMode({
      toggleOn,
      token,
      bucket
    }),
    status,
    latencyMs,
    ...rlHeaders,
    bodyText
  });
}

function recordProtectedError(toggleOn, token, bucketKey, err) {
  recordStreamEntry({
    mode: resolveStreamMode({
      toggleOn,
      token,
      bucket: bucketKey
    }),
    status: 0,
    latencyMs: 0,
    limit: null,
    remaining: null,
    reset: null,
    retryAfter: null,
    bodyText: `Network error: ${err.message}`
  });
}

async function sendProtectedRequest() {
  const toggleOn = el.toggleApiKey.checked;
  const token = currentToken();
  const clientIP = currentClientIP();
  const bucketKey = activeBucket();
  const attachedToken = toggleOn && token !== "" ? token : "";

  try {
    const { status, latencyMs, headers, bodyText } = await fetchProtected(attachedToken, clientIP);
    const known = state.knownTokens.get(token);
    const rlHeaders = readRateLimitHeaders(headers);
    const fallbackBucket = resolveActiveBucketKey({
      toggleOn: false,
      token: "",
      tokenLimitingEnabled: false,
      knownToken: null,
      nowMs: 0,
      clientIP,
      trustProxy: state.trustProxy !== false
    });
    const resolved = resolveEffectiveBucket({
      bucketKey,
      knownToken: known,
      ipMaxConfigured: state.ipMaxConfigured,
      limitHeader: parseOptionalNumber(rlHeaders.limit),
      fallbackBucket
    });

    if (resolved.expiredOnServer && known) {
      markServerTokenExpired(known);
    }

    recordProtectedSuccess(toggleOn, token, resolved.bucket, status, latencyMs, headers, rlHeaders, bodyText);
  } catch (err) {
    recordProtectedError(toggleOn, token, bucketKey, err);
  }
}

async function fireBurst() {
  const count = clampBurstCount(el.inputBurst.value);
  el.btnBurst.disabled = true;
  el.btnSingle.disabled = true;

  try {
    if (state.burstMode === "concurrent") {
      await Promise.all(Array.from({ length: count }, () => sendProtectedRequest()));
    } else {
      for (let i = 0; i < count; i += 1) {
        await sendProtectedRequest();
      }
    }
  } finally {
    el.btnBurst.disabled = false;
    el.btnSingle.disabled = false;
  }
}

function applyPresetChip(chip) {
  el.presetChips.forEach((item) => item.classList.remove("preset-active"));
  chip.classList.add("preset-active");
  el.inputWindow.value = chip.dataset.window;
  el.inputMax.value = chip.dataset.max;
  el.inputBlocked.value = chip.dataset.blocked;
  el.inputTtl.value = chip.dataset.ttl;
}

function setBurstMode(mode) {
  state.burstMode = mode;
  el.modeSeq.classList.toggle("seg-active", mode === "sequential");
  el.modeConc.classList.toggle("seg-active", mode === "concurrent");
}

function setActiveFilter(selectedTab) {
  state.activeFilter = selectedTab.dataset.filter;
  el.filterTabs.forEach((item) => item.classList.toggle("filter-active", item === selectedTab));
  renderStream();
}

function clearStreamLog() {
  state.entries.length = 0;
  renderStream();
}

function handleKeydown(event) {
  if ((event.ctrlKey || event.metaKey) && event.key === "Enter") {
    event.preventDefault();
    if (!el.btnSingle.disabled) {
      sendProtectedRequest();
    }
  }
}

function bindEvents() {
  el.btnHealth.addEventListener("click", checkHealth);
  el.tokenForm.addEventListener("submit", async (event) => {
    event.preventDefault();
    await requestNewToken();
  });
  el.toggleApiKey.addEventListener("change", handleToggleApiKeyChange);
  el.inputToken.addEventListener("input", () => {
    const token = currentToken();
    const known = state.knownTokens.get(token);
    if (known && !isTokenExpired(known, Date.now())) {
      watchTokenExpiry(token, known.expiresAtMs);
    }
    syncTokenMeta();
    syncPolicyAndCurl();
  });

  el.presetChips.forEach((chip) => {
    chip.addEventListener("click", () => applyPresetChip(chip));
  });
  [el.modeSeq, el.modeConc].forEach((button) => {
    button.addEventListener("click", () => setBurstMode(button.dataset.mode));
  });
  el.filterTabs.forEach((tab) => {
    tab.addEventListener("click", () => setActiveFilter(tab));
  });

  el.editableChips.forEach((chip) => {
    chip.addEventListener("click", (event) => {
      if (event.target.closest(".help-tip")) return;
      runtimeConfig.openStep(Number(chip.dataset.rcStep));
      if (el.rcCard && typeof el.rcCard.scrollIntoView === "function") {
        el.rcCard.scrollIntoView({ behavior: "smooth", block: "nearest" });
      }
    });
  });

  if (el.inputClientIp) {
    el.inputClientIp.addEventListener("input", syncPolicyAndCurl);
  }
  if (el.btnClearIp) {
    el.btnClearIp.addEventListener("click", () => {
      el.inputClientIp.value = "";
      syncPolicyAndCurl();
    });
  }

  el.btnCopyToken.addEventListener("click", () => copyWithFeedback(el.btnCopyToken, currentToken()));
  el.btnCopyCurl.addEventListener("click", () => copyWithFeedback(el.btnCopyCurl, state.currentCurlCommand));
  el.btnSingle.addEventListener("click", sendProtectedRequest);
  el.btnBurst.addEventListener("click", fireBurst);
  el.btnClearLog.addEventListener("click", clearStreamLog);
  document.addEventListener("keydown", handleKeydown);
}

bindEvents();
initTooltips(document, window);
syncTokenMeta();
syncPolicyAndCurl();
checkHealth();
loadRuntimeConfig();
