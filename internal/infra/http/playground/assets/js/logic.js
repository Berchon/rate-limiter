export const MAX_TIMEOUT_MS = 2147483647;

export function escapePosixSingleQuoted(value) {
  return String(value).replace(/'/g, "'\\''");
}

export function sanitizeTokenInput(token) {
  return String(token || "").replace(/[\r\n]+/g, "").trim();
}

export function formatEnvVersionBadge(environment, version) {
  return [environment, version]
    .map((v) => String(v || "").trim())
    .filter(Boolean)
    .join(" · ");
}

export function isTokenExpired(knownToken, nowMs) {
  return Boolean(knownToken && Number.isFinite(knownToken.expiresAtMs) && knownToken.expiresAtMs <= nowMs);
}

export function clampBurstCount(rawValue) {
  const n = Math.trunc(Number(rawValue));
  if (!Number.isFinite(n) || n < 1) return 1;
  return Math.min(50, n);
}

export function buildCurlCommand({ origin, toggleOn, token, clientIP = "" }) {
  const base = origin && origin !== "null" ? origin : "";
  const url = `${base}/protected`;
  const parts = ["curl -i"];

  const cleanedIP = sanitizeTokenInput(clientIP);
  if (cleanedIP !== "") {
    parts.push(`-H '${escapePosixSingleQuoted(`X-Forwarded-For: ${cleanedIP}`)}'`);
  }

  if (toggleOn) {
    const trimmed = sanitizeTokenInput(token);
    const displayToken = trimmed !== "" ? trimmed : "<paste-or-generate-token>";
    parts.push(`-H '${escapePosixSingleQuoted(`API_KEY: ${displayToken}`)}'`);
  }

  parts.push(url);
  return parts.join(" ");
}

export function resolvePolicyBanner({ toggleOn, token, tokenLimitingEnabled, isKnownExpired }) {
  const trimmed = sanitizeTokenInput(token);

  if (toggleOn && trimmed === "") {
    return {
      bannerClass: "policy-banner policy-warn",
      title: "API_KEY Enabled — No Token Provided",
      description: "Generate an API key below or paste a token; empty API_KEY falls back to client IP limits."
    };
  }

  if (toggleOn && !tokenLimitingEnabled) {
    return {
      bannerClass: "policy-banner policy-warn",
      title: "IP Policy Active (Token Limiting Disabled)",
      description: "ENABLE_TOKEN_LIMITING=false on server; API_KEY header will be ignored in favor of IP policy."
    };
  }

  if (toggleOn && isKnownExpired) {
    return {
      bannerClass: "policy-banner policy-warn",
      title: "API_KEY Expired — Falling Back to IP Policy",
      description: "The attached token's TTL has expired; server evaluates requests using client IP limits."
    };
  }

  if (toggleOn) {
    return {
      bannerClass: "policy-banner policy-token",
      title: "API_KEY Override Active",
      description: "Valid token rules take precedence over IP rate-limit rules (unknown/expired tokens fall back to IP)."
    };
  }

  return {
    bannerClass: "policy-banner policy-ip",
    title: "IP Policy Active",
    description: "Requests are evaluated against the server's client IP rate-limit policy."
  };
}

export function resolveTokenMeta({ token, knownToken, nowMs }) {
  const trimmed = sanitizeTokenInput(token);

  if (trimmed === "") {
    return {
      colorVar: "var(--text-secondary)",
      text: "Toggle on with a valid token to override IP rate limits."
    };
  }

  if (!knownToken) {
    return {
      colorVar: "var(--text-secondary)",
      text: "Custom token provided — valid keys override IP limits; unknown keys fall back to IP."
    };
  }

  if (isTokenExpired(knownToken, nowMs)) {
    return {
      colorVar: "var(--warn)",
      text: "Token TTL expired — requests with this key now fall back to IP limits (generate a new key to override)."
    };
  }

  return {
    colorVar: "var(--ok)",
    text: `Active token: ${knownToken.maxRequests} req / ${knownToken.timeWindow}s · block ${knownToken.blockedDuration}s (expires ${knownToken.expiresAt})`
  };
}

export function resolveActiveBucketKey({ toggleOn, token, tokenLimitingEnabled, knownToken, nowMs, clientIP = "", trustProxy = true }) {
  const trimmed = sanitizeTokenInput(token);
  const ipKey = () => {
    const cleanedIP = sanitizeTokenInput(clientIP);
    if (trustProxy && cleanedIP !== "") {
      return `ip:${cleanedIP}`;
    }
    return "ip";
  };

  if (!toggleOn || trimmed === "" || !tokenLimitingEnabled) {
    return ipKey();
  }

  if (isTokenExpired(knownToken, nowMs)) {
    return ipKey();
  }

  return `token:${trimmed}`;
}

export function resolveEffectiveBucket({ bucketKey, knownToken, ipMaxConfigured, limitHeader, fallbackBucket = "ip" }) {
  const fellBackToIP =
    bucketKey.startsWith("token:") &&
    Boolean(knownToken) &&
    Number.isFinite(limitHeader) &&
    limitHeader > 0 &&
    Number.isFinite(ipMaxConfigured) &&
    ipMaxConfigured > 0 &&
    limitHeader === ipMaxConfigured &&
    knownToken.maxRequests !== ipMaxConfigured;

  if (fellBackToIP) {
    return { bucket: fallbackBucket, expiredOnServer: true };
  }

  return { bucket: bucketKey, expiredOnServer: false };
}

export function resolveStreamMode({ toggleOn, token, bucket }) {
  const trimmed = sanitizeTokenInput(token);
  if (!toggleOn || trimmed === "") {
    return "IP";
  }

  if (bucket === "ip" || bucket.startsWith("ip:")) {
    return "IP (fallback)";
  }

  return "TOKEN";
}

export function parseOptionalNumber(raw) {
  if (raw === null || raw === undefined) return NaN;
  if (typeof raw === "string" && raw.trim() === "") return NaN;
  return Number(raw);
}

export function readRateLimitHeaders(headers) {
  return {
    limit: headers.get("X-RateLimit-Limit"),
    remaining: headers.get("X-RateLimit-Remaining"),
    reset: headers.get("X-RateLimit-Reset"),
    retryAfter: headers.get("Retry-After")
  };
}

export function computeQuotaUsage(limitHeader, remainingHeader) {
  const limit = parseOptionalNumber(limitHeader);
  const remaining = parseOptionalNumber(remainingHeader);

  if (!Number.isFinite(limit) || limit <= 0 || !Number.isFinite(remaining)) {
    return { valid: false, limit: NaN, remaining: NaN, used: 0, pct: 0, colorVar: "var(--ok)" };
  }

  const used = Math.max(0, limit - remaining);
  const pct = Math.max(0, Math.min(100, Math.round((used / limit) * 100)));
  const colorVar = pct >= 100 ? "var(--err)" : pct >= 60 ? "var(--warn)" : "var(--ok)";

  return { valid: true, limit, remaining, used, pct, colorVar };
}

export function computeTimerHop(remainingMs, maxTimeoutMs = MAX_TIMEOUT_MS) {
  if (!Number.isFinite(remainingMs) || remainingMs <= 0) {
    return 0;
  }
  return Math.min(maxTimeoutMs, remainingMs + 50);
}

export function classifyHttpStatus(status) {
  if (status === 200) return "200";
  if (status === 429) return "429";
  return "err";
}

export function summarizeStream(entries, filter) {
  const counts = { all: entries.length, ok: 0, blocked: 0, err: 0 };
  for (const item of entries) {
    if (item.bucket === "200") counts.ok += 1;
    else if (item.bucket === "429") counts.blocked += 1;
    else counts.err += 1;
  }

  const visible = filter === "all" ? entries : entries.filter((item) => item.bucket === filter);
  return { counts, visible };
}
