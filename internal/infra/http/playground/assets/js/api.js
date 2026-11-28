export async function fetchHealth() {
  const startedAt = performance.now();
  const res = await fetch("/health");
  const latencyMs = Math.max(1, Math.round(performance.now() - startedAt));
  const data = await res.json();
  return { ok: res.ok, status: res.status, latencyMs, data };
}

export async function fetchRuntimeConfig() {
  const res = await fetch("/playground/config");
  if (!res.ok) {
    return null;
  }
  return res.json();
}

export async function createAPIKey(payload) {
  const res = await fetch("/api-key", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload)
  });
  const data = await res.json();
  return { ok: res.ok, status: res.status, data };
}

export async function fetchProtected(token) {
  const headers = {};
  if (token) {
    headers["API_KEY"] = token;
  }

  const startedAt = performance.now();
  const res = await fetch("/protected", { headers });
  const latencyMs = Math.max(1, Math.round(performance.now() - startedAt));
  const bodyText = await res.text();
  return { status: res.status, latencyMs, headers: res.headers, bodyText };
}
