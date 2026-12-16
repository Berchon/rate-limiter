package storage

import "time"

type slidingLogEntry struct {
	timestamps []time.Time
	expiresAt  time.Time
}

type slidingWindowStrategy struct {
	logs map[string]slidingLogEntry
}

func newSlidingWindowStrategy() *slidingWindowStrategy {
	return &slidingWindowStrategy{
		logs: make(map[string]slidingLogEntry),
	}
}

func (s *slidingWindowStrategy) record(key string, now time.Time, maxRequests, timeWindowSec int) (bool, int, int64) {
	window := secondsToDuration(timeWindowSec)
	if maxRequests <= 0 {
		return false, 0, int64(durationToSeconds(window))
	}

	windowStart := now.Add(-window)
	entries := pruneExpiredTimestamps(s.logs[key].timestamps, windowStart)
	if len(entries) >= maxRequests {
		s.logs[key] = slidingLogEntry{
			timestamps: entries,
			expiresAt:  entries[len(entries)-1].Add(window),
		}
		resetSec := slidingResetSeconds(entries[0], now, window)
		return false, 0, resetSec
	}

	entries = insertSortedTimestamp(entries, now)
	s.logs[key] = slidingLogEntry{
		timestamps: entries,
		expiresAt:  entries[len(entries)-1].Add(window),
	}

	resetSec := slidingResetSeconds(entries[0], now, window)
	return true, maxRequests - len(entries), resetSec
}

func insertSortedTimestamp(entries []time.Time, now time.Time) []time.Time {
	if len(entries) == 0 || !now.Before(entries[len(entries)-1]) {
		return append(entries, now)
	}

	pos := len(entries)
	for pos > 0 && now.Before(entries[pos-1]) {
		pos--
	}
	entries = append(entries, time.Time{})
	copy(entries[pos+1:], entries[pos:])
	entries[pos] = now
	return entries
}

func (s *slidingWindowStrategy) delete(key string) {
	delete(s.logs, key)
}

func (s *slidingWindowStrategy) hasState(key string) bool {
	_, ok := s.logs[key]
	return ok
}

func (s *slidingWindowStrategy) pruneExpired(now time.Time) {
	for key, entry := range s.logs {
		if !now.Before(entry.expiresAt) {
			delete(s.logs, key)
		}
	}
}

func pruneExpiredTimestamps(entries []time.Time, windowStart time.Time) []time.Time {
	idx := 0
	for idx < len(entries) && !entries[idx].After(windowStart) {
		idx++
	}
	if idx == 0 {
		return entries
	}
	n := copy(entries, entries[idx:])
	clear(entries[n:])
	return entries[:n]
}

func slidingResetSeconds(oldest, now time.Time, window time.Duration) int64 {
	return clampedResetSeconds(oldest.Add(window), now, window)
}
