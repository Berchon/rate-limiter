export const TOOLTIPS = {
  "param-ip-window":
    "Length, in seconds, of the counting window for each client IP. Requests from the same IP are counted together until this window resets.",
  "param-ip-max":
    "Maximum number of requests a single client IP can make within the time window before being temporarily blocked.",
  "param-ip-blocked":
    "How many seconds a client IP remains blocked after exceeding its request limit. During this period, all requests from that IP receive HTTP 429 with a Retry-After header.",
  "param-token-limiting":
    "Controls whether API keys can override IP limits. On: a valid API_KEY header uses the token's own limits instead of the IP limits. Off: API_KEY headers are ignored and every request uses IP limits.",
  "param-token-ttl":
    "Default lifetime, in seconds, automatically assigned to new API keys created with Token TTL set to 0. Existing keys keep the TTL they were created with.",
  "param-fail-open":
    "Defines how the service behaves if the storage backend becomes unavailable. On (fail-open): requests are allowed through without rate limiting. Off (fail-closed): requests are rejected with HTTP 503 Service Unavailable.",
  "param-trust-proxy":
    "Controls whether the server honors client-supplied X-Forwarded-For headers when identifying the client IP. On: uses the first valid IP from X-Forwarded-For (needed behind reverse proxies like Render/NGINX). Off: uses only the direct TCP RemoteAddr to prevent IP spoofing.",
  "param-algorithm":
    "Chooses how requests are counted over time. Fixed Window resets the counter at fixed intervals (lighter, but allows bursts near window boundaries). Sliding Window tracks exact request timestamps over a rolling window (stricter, prevents boundary bursts). Switching starts fresh counters for the new algorithm while preserving active blocks.",

  "card-runtime-config":
    "Edit the 8 live rate-limit and proxy settings across 4 tabs and apply them anytime without restarting the server. Changes take effect on the next request and remain active until the server restarts.",
  "card-api-key":
    "Create an individual API key with custom limits and test sending it. When token limiting is enabled, a valid key takes precedence over IP limits.",
  "card-simulator":
    "Send single requests or traffic bursts to the rate-limited /protected endpoint and observe how the limiter responds in real time.",
  "card-thermometer":
    "Visualizes quota consumption in the current window and remaining reset/block time using the X-RateLimit-* headers from the latest response.",
  "card-stream":
    "Chronological log of every request sent from this playground, with the newest response at the top.",

  "chip-storage":
    "Where rate-limit counters and API keys are stored. Redis: shared across instances and persists across restarts. Memory: kept in-process for a single instance. Read-only at runtime.",
  "chip-algorithm":
    "Active counting strategy. Fixed Window counts requests in discrete intervals; Sliding Window tracks exact timestamps across a rolling window.",
  "chip-fail-policy":
    "Active behavior when storage is unavailable. Fail-open allows traffic through; Fail-closed rejects requests with HTTP 503. Click to edit.",
  "chip-trust-proxy":
    "Shows whether X-Forwarded-For headers are trusted for client IP extraction (on) or ignored in favor of direct RemoteAddr (off). Click to edit.",
  "chip-ip-limit":
    "Active fallback policy applied by client IP: maximum requests allowed per window and block duration when exceeded.",
  "chip-token-limiting":
    "Shows whether API keys override IP limits (enabled) or are ignored (disabled), along with the default lifetime used when creating keys with TTL 0.",

  health:
    "Calls GET /health to verify that the server is reachable and measures the round-trip latency.",

  "token-window":
    "Length, in seconds, of the counting window for this specific API key.",
  "token-max":
    "Maximum number of requests allowed with this API key inside its time window before it gets blocked.",
  "token-blocked":
    "How many seconds this API key remains blocked (HTTP 429) after exceeding its limit.",
  "token-ttl":
    "How many seconds this API key remains valid before expiring and falling back to IP limits. Enter 0 to use the server's default token lifetime.",
  presets:
    "Quick templates to fill the API key form: Strict (2 req / 10s), Standard (5 req / 10s), or Burst (15 req / 20s).",
  "attach-api-key":
    "On: sends the API_KEY header below with every simulated request to test token limits. Off: omits the header so requests are evaluated by client IP.",

  "burst-mode":
    "Controls how burst requests are sent. Sequential: sends one request after another in order. Concurrent: fires all requests in parallel to test race-free enforcement.",
  "burst-count":
    "Number of requests to send when clicking Fire Burst (from 1 to 50).",
  "sim-client-ip":
    "Optional IP address sent in the X-Forwarded-For header so you can test IP isolation or verify how Proxy Trust handles forwarded headers. Leave blank to use your real connection IP.",
  "curl-preview":
    "Live curl command matching the current simulated request (including X-Forwarded-For and API_KEY headers when set), ready to copy and run in your terminal.",

  "metric-status":
    "HTTP status code of the latest response. 200: allowed. 429: rate-limit exceeded. 503: storage backend unavailable (fail-closed).",
  "metric-latency":
    "Round-trip duration of the latest request as measured by the browser.",
  "metric-limit":
    "X-RateLimit-Limit header: maximum requests allowed in the current window for the active IP or token policy.",
  "metric-remaining":
    "X-RateLimit-Remaining header: how many requests are still available before hitting the limit.",
  "metric-reset":
    "X-RateLimit-Reset header: seconds remaining until the current window resets or the active block expires.",
  "metric-retry":
    "Retry-After header: seconds the client must wait before retrying. Returned only on HTTP 429 responses.",
  "stream-filters":
    "Filter the request stream by outcome: All (every request), 200 OK (allowed), 429 Blocked (rate limited), or 5xx / Err (server or network errors)."
};

export function computeTooltipPosition({ anchor, tip, viewport, gap = 8, margin = 8 }) {
  let placement = "top";
  let top = anchor.top - tip.height - gap;
  if (top < margin) {
    placement = "bottom";
    top = anchor.bottom + gap;
  }
  top = Math.max(margin, Math.min(top, viewport.height - tip.height - margin));

  const centered = anchor.left + anchor.width / 2 - tip.width / 2;
  const left = Math.max(margin, Math.min(centered, viewport.width - tip.width - margin));

  return { top, left, placement };
}

function findTipButton(target) {
  return target && typeof target.closest === "function" ? target.closest(".help-tip") : null;
}

export function initTooltips(doc, win) {
  const bubble = doc.createElement("div");
  bubble.id = "tooltip-bubble";
  bubble.className = "tooltip-bubble";
  bubble.setAttribute("role", "tooltip");
  bubble.hidden = true;
  doc.body.appendChild(bubble);

  let activeButton = null;
  let pinned = false;

  function hide() {
    if (activeButton) {
      activeButton.removeAttribute("aria-describedby");
      activeButton = null;
    }
    bubble.hidden = true;
  }

  function dismiss() {
    pinned = false;
    hide();
  }

  function show(button) {
    const text = TOOLTIPS[button.dataset.tip];
    if (!text) {
      hide();
      return;
    }

    if (activeButton && activeButton !== button) {
      activeButton.removeAttribute("aria-describedby");
    }
    activeButton = button;
    button.setAttribute("aria-describedby", bubble.id);

    bubble.textContent = text;
    bubble.hidden = false;

    const size = bubble.getBoundingClientRect();
    const position = computeTooltipPosition({
      anchor: button.getBoundingClientRect(),
      tip: { width: size.width, height: size.height },
      viewport: { width: win.innerWidth, height: win.innerHeight }
    });
    bubble.style.top = `${position.top}px`;
    bubble.style.left = `${position.left}px`;
    bubble.dataset.placement = position.placement;
  }

  doc.addEventListener("mouseover", (event) => {
    const button = findTipButton(event.target);
    if (button && !pinned) show(button);
  });
  doc.addEventListener("mouseout", (event) => {
    if (findTipButton(event.target) === activeButton && !pinned) hide();
  });
  doc.addEventListener("focusin", (event) => {
    const button = findTipButton(event.target);
    if (button) show(button);
  });
  doc.addEventListener("focusout", (event) => {
    if (findTipButton(event.target) === activeButton) dismiss();
  });
  doc.addEventListener("click", (event) => {
    const button = findTipButton(event.target);
    if (!button) {
      if (pinned) dismiss();
      return;
    }

    event.preventDefault();
    if (pinned && activeButton === button) {
      dismiss();
      return;
    }
    pinned = true;
    show(button);
  });
  doc.addEventListener("keydown", (event) => {
    if (event.key === "Escape") dismiss();
  });
  win.addEventListener("scroll", dismiss, true);
  win.addEventListener("resize", dismiss);

  return { show, hide: dismiss, bubble };
}
