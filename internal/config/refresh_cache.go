package config

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
)

const (
	// ForceRefreshIntervalSeconds is the fixed interval after which a source is
	// force-refreshed even when its IP is unchanged: 6 hours, about four times a day.
	ForceRefreshIntervalSeconds int64 = 6 * 60 * 60
	RefreshCacheFileName              = "cache.refresh.json"
)

// GetRefreshCacheFilePath returns the refresh timestamp file stored next to the IP cache.
func GetRefreshCacheFilePath(cacheFilePath string) string {
	return filepath.Join(filepath.Dir(cacheFilePath), RefreshCacheFileName)
}

// RefreshCache stores the last successful DNS update time per source as Unix seconds.
type RefreshCache struct {
	Path  string
	Times map[string]int64
}

// LoadRefreshCache reads the refresh cache. Missing or corrupt content yields an empty cache.
func LoadRefreshCache(path string) *RefreshCache {
	c := &RefreshCache{Path: path, Times: map[string]int64{}}
	content, err := os.ReadFile(path)
	if err != nil {
		return c
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(bytes.TrimSpace(content), &raw); err != nil {
		return c
	}
	for id, value := range raw {
		trimmed := bytes.TrimSpace(value)
		if len(trimmed) == 0 || trimmed[0] < '0' || trimmed[0] > '9' {
			continue
		}
		var timestamp int64
		if err := json.Unmarshal(trimmed, &timestamp); err != nil || timestamp < 0 {
			continue
		}
		c.Times[id] = timestamp
	}
	return c
}

// Get returns the last successful update time for a source.
func (c *RefreshCache) Get(id string) (int64, bool) {
	if c == nil || c.Times == nil {
		return 0, false
	}
	timestamp, ok := c.Times[id]
	return timestamp, ok
}

// Put records a successful update time and atomically writes the whole map,
// preserving timestamps for other sources.
func (c *RefreshCache) Put(id string, unixSeconds int64) error {
	if c.Times == nil {
		c.Times = map[string]int64{}
	}
	c.Times[id] = unixSeconds
	content, err := json.Marshal(c.Times)
	if err != nil {
		return err
	}
	return writeFileAtomic(c.Path, append(content, '\n'), 0o600)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// ForceRefreshDue reports whether a source with the given last success time is due.
// Missing timestamps are due; clock rollback is treated as not due.
func ForceRefreshDue(lastSuccess int64, hasLastSuccess bool, now int64) bool {
	if !hasLastSuccess || lastSuccess < 0 {
		return true
	}
	if now < lastSuccess {
		return false
	}
	return now-lastSuccess >= ForceRefreshIntervalSeconds
}

// ShouldSkipUpdate reports whether the DNS update can be skipped: cache is
// enabled, the IP is unchanged, and the force refresh is not due.
func ShouldSkipUpdate(ignoreCache bool, lastIP, currentIP string, lastSuccess int64, hasLastSuccess bool, now int64) bool {
	if ignoreCache || lastIP == "" || lastIP != currentIP {
		return false
	}
	return !ForceRefreshDue(lastSuccess, hasLastSuccess, now)
}
