import { sanitizeTokenInput } from "./logic.js";

async function parseJSONSafely(res) {
  try {
    const text = await res.text();
    if (!text) return null;
    return JSON.parse(text);
  } catch {
    return null;
  }
}

async function sendJSON(url, method, payload) {
  const res = await fetch(url, {
    method,
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload)
  });
  const data = await parseJSONSafely(res);
  return { ok: res.ok, status: res.status, data };
}

export async function fetchHealth() {
  const startedAt = performance.now();
  const res = await fetch("/health");
  const latencyMs = Math.max(1, Math.round(performance.now() - startedAt));
  const data = await parseJSONSafely(res);
  return { ok: res.ok, status: res.status, latencyMs, data };
}

export async function fetchRuntimeConfig() {
  const res = await fetch("/playground/config");
  if (!res.ok) {
    return null;
  }
  return parseJSONSafely(res);
}

export function updateRuntimeConfig(payload) {
  return sendJSON("/playground/config", "PUT", payload);
}

export function createAPIKey(payload) {
  return sendJSON("/api-key", "POST", payload);
}

export async function fetchProtected(token, clientIP = "") {
  const headers = {};
  const cleaned = sanitizeTokenInput(token);
  if (cleaned) {
    headers["API_KEY"] = cleaned;
  }
  const cleanedIP = sanitizeTokenInput(clientIP);
  if (cleanedIP) {
    headers["X-Forwarded-For"] = cleanedIP;
  }

  const startedAt = performance.now();
  const res = await fetch("/protected", { headers });
  const latencyMs = Math.max(1, Math.round(performance.now() - startedAt));
  const bodyText = await res.text();
  return { status: res.status, latencyMs, headers: res.headers, bodyText };
}
