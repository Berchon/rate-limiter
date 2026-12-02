async function parseJSONSafely(res) {
  try {
    const text = await res.text();
    if (!text) return null;
    return JSON.parse(text);
  } catch {
    return null;
  }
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

export async function updateRuntimeConfig(payload) {
  const res = await fetch("/playground/config", {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload)
  });
  const data = await parseJSONSafely(res);
  return { ok: res.ok, status: res.status, data };
}

export async function createAPIKey(payload) {
  const res = await fetch("/api-key", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload)
  });
  const data = await parseJSONSafely(res);
  return { ok: res.ok, status: res.status, data };
}

export async function fetchProtected(token) {
  const headers = {};
  const cleaned = token ? String(token).replace(/[\r\n]+/g, "").trim() : "";
  if (cleaned) {
    headers["API_KEY"] = cleaned;
  }

  const startedAt = performance.now();
  const res = await fetch("/protected", { headers });
  const latencyMs = Math.max(1, Math.round(performance.now() - startedAt));
  const bodyText = await res.text();
  return { status: res.status, latencyMs, headers: res.headers, bodyText };
}
