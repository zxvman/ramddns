package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestForceRefreshDecision(t *testing.T) {
	if ForceRefreshIntervalSeconds != 21600 {
		t.Fatalf("ForceRefreshIntervalSeconds = %d, want 21600", ForceRefreshIntervalSeconds)
	}
	if !ForceRefreshDue(0, false, 1000) {
		t.Error("missing timestamp should be due")
	}
	if !ForceRefreshDue(-1, true, 1000) {
		t.Error("negative timestamp should be due")
	}
	if ForceRefreshDue(1000, true, 1000+ForceRefreshIntervalSeconds-1) {
		t.Error("before interval should not be due")
	}
	if !ForceRefreshDue(1000, true, 1000+ForceRefreshIntervalSeconds) {
		t.Error("at interval should be due")
	}
	if !ForceRefreshDue(1000, true, 1000+ForceRefreshIntervalSeconds+1) {
		t.Error("after interval should be due")
	}
	if ForceRefreshDue(1000, true, 999) {
		t.Error("clock rollback should not be due")
	}
}

func TestShouldSkipUpdate(t *testing.T) {
	tests := []struct {
		name           string
		ignoreCache    bool
		lastIP         string
		currentIP      string
		lastSuccess    int64
		hasLastSuccess bool
		now            int64
		want           bool
	}{
		{name: "same IP within interval", lastIP: "2001:db8::1", currentIP: "2001:db8::1", lastSuccess: 1000, hasLastSuccess: true, now: 5000, want: true},
		{name: "ignore cache", ignoreCache: true, lastIP: "2001:db8::1", currentIP: "2001:db8::1", lastSuccess: 1000, hasLastSuccess: true, now: 5000, want: false},
		{name: "changed IP", lastIP: "2001:db8::1", currentIP: "2001:db8::2", lastSuccess: 1000, hasLastSuccess: true, now: 5000, want: false},
		{name: "empty cached IP", lastIP: "", currentIP: "2001:db8::1", lastSuccess: 1000, hasLastSuccess: true, now: 5000, want: false},
		{name: "force refresh due", lastIP: "2001:db8::1", currentIP: "2001:db8::1", lastSuccess: 1000, hasLastSuccess: true, now: 1000 + ForceRefreshIntervalSeconds, want: false},
		{name: "missing timestamp", lastIP: "2001:db8::1", currentIP: "2001:db8::1", now: 5000, want: false},
		{name: "clock rollback", lastIP: "2001:db8::1", currentIP: "2001:db8::1", lastSuccess: 1000, hasLastSuccess: true, now: 999, want: true},
	}
	for _, tt := range tests {
		if got := ShouldSkipUpdate(tt.ignoreCache, tt.lastIP, tt.currentIP, tt.lastSuccess, tt.hasLastSuccess, tt.now); got != tt.want {
			t.Errorf("%s: ShouldSkipUpdate() = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestRefreshCacheFile(t *testing.T) {
	dir := t.TempDir()
	cachePath := filepath.Join(dir, "cache.lastip")
	path := GetRefreshCacheFilePath(cachePath)
	if path != filepath.Join(dir, RefreshCacheFileName) {
		t.Fatalf("GetRefreshCacheFilePath() = %q", path)
	}

	missing := LoadRefreshCache(path)
	if _, ok := missing.Get("host"); ok {
		t.Fatal("missing file should have no timestamp")
	}
	if err := missing.Put("host", 1765000000); err != nil {
		t.Fatalf("Put host: %v", err)
	}
	if err := missing.Put("vpn", 1764998200); err != nil {
		t.Fatalf("Put vpn: %v", err)
	}

	loaded := LoadRefreshCache(path)
	if ts, ok := loaded.Get("host"); !ok || ts != 1765000000 {
		t.Errorf("host = %d, %v; want 1765000000, true", ts, ok)
	}
	if ts, ok := loaded.Get("vpn"); !ok || ts != 1764998200 {
		t.Errorf("vpn = %d, %v; want 1764998200, true", ts, ok)
	}

	if err := loaded.Put("host", 1765000600); err != nil {
		t.Fatalf("update host: %v", err)
	}
	updated := LoadRefreshCache(path)
	if ts, ok := updated.Get("host"); !ok || ts != 1765000600 {
		t.Errorf("updated host = %d, %v; want 1765000600, true", ts, ok)
	}
	if ts, ok := updated.Get("vpn"); !ok || ts != 1764998200 {
		t.Errorf("preserved vpn = %d, %v; want 1764998200, true", ts, ok)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("mode = %o, want 600", perm)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	for _, entry := range entries {
		if entry.Name() != RefreshCacheFileName {
			t.Errorf("unexpected file left behind: %s", entry.Name())
		}
	}

	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatalf("write corrupt: %v", err)
	}
	corrupt := LoadRefreshCache(path)
	if len(corrupt.Times) != 0 {
		t.Errorf("corrupt file times = %v, want empty", corrupt.Times)
	}

	if err := os.WriteFile(path, []byte(`{"host":"abc","vpn":123,"bad":-5,"frac":1.5,"null":null}`), 0o600); err != nil {
		t.Fatalf("write mixed: %v", err)
	}
	mixed := LoadRefreshCache(path)
	if _, ok := mixed.Get("host"); ok {
		t.Error("string timestamp should be ignored")
	}
	if ts, ok := mixed.Get("vpn"); !ok || ts != 123 {
		t.Errorf("vpn = %d, %v; want 123, true", ts, ok)
	}
	for _, id := range []string{"bad", "frac", "null"} {
		if _, ok := mixed.Get(id); ok {
			t.Errorf("%s should be ignored", id)
		}
	}
}
