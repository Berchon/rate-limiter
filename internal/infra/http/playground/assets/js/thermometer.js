import { computeQuotaUsage } from "./logic.js";

export function createThermometerController(
  el,
  state,
  getActiveBucket,
  getExpectedLimit,
  clock = {
    now: () => performance.now(),
    setInterval: (fn, ms) => setInterval(fn, ms),
    clearInterval: (id) => clearInterval(id)
  }
) {
  let windowTimer = null;

  function stopTicker() {
    if (windowTimer) {
      clock.clearInterval(windowTimer);
      windowTimer = null;
    }
  }

  function renderIdle(limit, countdownLabel) {
    stopTicker();
    el.quotaBar.style.width = "0%";
    el.quotaBar.style.background = "var(--ok)";
    el.ttlBar.style.width = "0%";
    el.quotaPct.textContent = "0%";
    el.quotaSummary.textContent = limit > 0 ? `0 of ${limit} requests used` : "No requests sent yet";
    el.retryCountdown.textContent = countdownLabel;
    el.retryCountdown.className = "ttl-pill tabular";
    el.statStatus.textContent = "—";
    el.statStatus.style.color = "var(--text-primary)";
    el.statLatency.textContent = "—";
    el.statLimit.textContent = limit > 0 ? `${limit}` : "—";
    el.statRemaining.textContent = limit > 0 ? `${limit}` : "—";
    el.statReset.textContent = countdownLabel === "Idle" ? "—" : "0s";
    el.statRetry.textContent = "—";
  }

  function handleExpiredSnapshot(bucketKey, snapshot, fallbackLimit) {
    stopTicker();
    state.bucketSnapshots.delete(bucketKey);
    const label = snapshot.isBlocked ? "Ready to retry" : "Window reset";
    renderIdle(snapshot.usage.limit || fallbackLimit, label);
  }

  function formatPositiveSeconds(raw) {
    if (raw === null || raw === undefined || String(raw).trim() === "") return "—";
    const num = Number(raw);
    return Number.isFinite(num) && num > 0 ? `${num}s` : "—";
  }

  function renderStaticFooter(snapshot) {
    stopTicker();
    el.retryCountdown.textContent = "Idle";
    el.retryCountdown.className = "ttl-pill tabular";
    el.ttlBar.style.width = "0%";
    el.statReset.textContent = formatPositiveSeconds(snapshot.reset);
    el.statRetry.textContent = formatPositiveSeconds(snapshot.retryAfter);
  }

  function startTicker(bucketKey, snapshot) {
    stopTicker();
    const prefix = snapshot.isBlocked ? "Blocked · retry in" : "Resets in";
    el.retryCountdown.className = snapshot.isBlocked
      ? "ttl-pill ttl-pill-blocked tabular"
      : "ttl-pill ttl-pill-active tabular";
    el.ttlBar.style.background = snapshot.isBlocked ? "var(--err)" : "#60a5fa";

    let keepRunning = true;
    const updateTick = () => {
      if (getActiveBucket() !== bucketKey) {
        keepRunning = false;
        stopTicker();
        return;
      }

      const leftMs = snapshot.deadline - clock.now();
      if (leftMs <= 0) {
        keepRunning = false;
        handleExpiredSnapshot(bucketKey, snapshot, getExpectedLimit());
        return;
      }

      const pct = Math.max(0, Math.min(100, (leftMs / snapshot.totalMs) * 100));
      const secLeft = Math.ceil(leftMs / 1000);
      el.ttlBar.style.width = `${pct.toFixed(1)}%`;
      el.retryCountdown.textContent = `${prefix} ${secLeft}s`;
      el.statReset.textContent = `${secLeft}s`;
      el.statRetry.textContent = snapshot.isBlocked ? `${secLeft}s` : "—";
    };

    updateTick();
    if (keepRunning) {
      windowTimer = clock.setInterval(updateTick, 100);
    }
  }

  function renderActiveBucket() {
    const key = getActiveBucket();
    const snapshot = state.bucketSnapshots.get(key);
    const fallbackLimit = getExpectedLimit();

    if (!snapshot) {
      renderIdle(fallbackLimit, "Idle");
      return;
    }

    const nowPerf = clock.now();
    if (snapshot.deadline > 0 && nowPerf >= snapshot.deadline) {
      handleExpiredSnapshot(key, snapshot, fallbackLimit);
      return;
    }

    paintSnapshotStats(snapshot);
    paintSnapshotUsage(snapshot);

    if (snapshot.deadline > nowPerf && snapshot.totalMs > 0) {
      startTicker(key, snapshot);
      return;
    }

    renderStaticFooter(snapshot);
  }

  function paintSnapshotStats(snapshot) {
    el.statStatus.textContent = `${snapshot.status}`;
    el.statStatus.style.color =
      snapshot.status === 200 ? "var(--ok)" : snapshot.status === 429 ? "var(--err)" : "var(--warn)";
    el.statLatency.textContent = `${snapshot.latencyMs}ms`;
    el.statLimit.textContent = snapshot.limit ?? "—";
    el.statRemaining.textContent = snapshot.remaining ?? "—";
  }

  function paintSnapshotUsage(snapshot) {
    if (!snapshot.usage.valid) {
      el.quotaBar.style.width = "0%";
      el.quotaPct.textContent = "0%";
      el.quotaSummary.textContent = `HTTP ${snapshot.status}`;
      return;
    }

    el.quotaBar.style.width = `${snapshot.usage.pct}%`;
    el.quotaBar.style.background = snapshot.usage.colorVar;
    el.quotaPct.textContent = `${snapshot.usage.pct}%`;
    el.quotaSummary.textContent = `${snapshot.usage.used} of ${snapshot.usage.limit} requests used`;
  }

  function recordSnapshot(bucketKey, status, latencyMs, headers) {
    const limit = headers.get("X-RateLimit-Limit");
    const remaining = headers.get("X-RateLimit-Remaining");
    const reset = headers.get("X-RateLimit-Reset");
    const retryAfter = headers.get("Retry-After");

    const usage = computeQuotaUsage(limit, remaining);
    const isBlocked = status === 429 && retryAfter !== null && Number(retryAfter) > 0;
    const countdownSec = isBlocked ? Number(retryAfter) : reset !== null ? Number(reset) : 0;
    const totalMs = Number.isFinite(countdownSec) && countdownSec > 0 ? countdownSec * 1000 : 0;
    const deadline = totalMs > 0 ? clock.now() + totalMs : 0;

    state.bucketSnapshots.set(bucketKey, {
      status,
      latencyMs,
      limit,
      remaining,
      reset,
      retryAfter,
      usage,
      isBlocked,
      totalMs,
      deadline
    });

    renderActiveBucket();
  }

  return { renderActiveBucket, recordSnapshot, stop: stopTicker };
}
