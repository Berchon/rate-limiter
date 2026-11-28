export function createPlaygroundState() {
  return {
    burstMode: "sequential",
    activeFilter: "all",
    tokenLimitingEnabled: true,
    ipMaxConfigured: 0,
    currentCurlCommand: "curl -i /protected",
    knownTokens: new Map(),
    bucketSnapshots: new Map(),
    entries: []
  };
}
