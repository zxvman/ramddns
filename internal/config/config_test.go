package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSplitFQDN(t *testing.T) {
	tests := []struct {
		in   string
		rr   string
		zone string
		ok   bool
	}{
		{in: "example.com", rr: "@", zone: "example.com", ok: true},
		{in: "Example.COM.", rr: "@", zone: "example.com", ok: true},
		{in: "www.example.com", rr: "www", zone: "example.com", ok: true},
		{in: "www.example.com.cn", rr: "www", zone: "example.com.cn", ok: true},
		{in: "example.com.cn", rr: "example", zone: "com.cn", ok: true},
		{in: "", ok: false},
		{in: "localhost", ok: false},
		{in: "www..example.com", ok: false},
		{in: "a b.com", ok: false},
	}
	for _, tt := range tests {
		rr, zone, err := splitFQDN(tt.in)
		if tt.ok {
			if err != nil {
				t.Errorf("splitFQDN(%q) error = %v", tt.in, err)
				continue
			}
			if rr != tt.rr || zone != tt.zone {
				t.Errorf("splitFQDN(%q) = %q, %q; want %q, %q", tt.in, rr, zone, tt.rr, tt.zone)
			}
		} else if err == nil {
			t.Errorf("splitFQDN(%q) = %q, %q; want error", tt.in, rr, zone)
		}
	}
}

func TestRecordFQDN(t *testing.T) {
	apex := &RecordConfig{Name: "@", Zone: "example.com"}
	if got := RecordFQDN(apex); got != "example.com" {
		t.Errorf("RecordFQDN(apex) = %q", got)
	}
	host := &RecordConfig{Name: "www", Zone: "example.com"}
	if got := RecordFQDN(host); got != "www.example.com" {
		t.Errorf("RecordFQDN(host) = %q", got)
	}
}

func TestParseConfig(t *testing.T) {
	raw := []byte(`{
	  "general": {
	    "proxy": "socks5://127.0.0.1:1080",
	    "urls": ["https://ipv6.icanhazip.com"]
	  },
	  "service": {
	    "cf": {
	      "provider": "cloudflare",
	      "token": "cf-token",
	      "zone_id": "zone123",
	      "ttl": 180,
	      "proxied": true,
	      "use_proxy": true
	    },
	    "ali": {
	      "provider": "aliyun",
	      "access_key_id": "ak",
	      "access_key_secret": "secret",
	      "ttl": 600,
	      "use_proxy": true
	    }
	  },
	  "apply": [
	    {"interface": "vtnet0", "service": "cf", "domain": ["example.com", "www.example.com"]},
	    {"interface": "vtnet0", "service": "ali", "domain": "www.example.cn"}
	  ]
	}`)

	cfg, err := parseConfig(raw)
	if err != nil {
		t.Fatalf("parseConfig() error = %v", err)
	}
	if len(cfg.Sources) != 1 || cfg.Sources[0].Interface != "vtnet0" || cfg.Proxy == "" {
		t.Fatalf("ip source or proxy not loaded: %+v", cfg)
	}
	if cfg.Sources[0].ID != "host" {
		t.Fatalf("default source id = %q", cfg.Sources[0].ID)
	}
	if cfg.ExplicitSources {
		t.Fatalf("single address source should not be explicit")
	}
	if len(cfg.Records) != 3 {
		t.Fatalf("records = %d, want 3", len(cfg.Records))
	}

	apex := cfg.Records[0]
	if apex.Provider != "cloudflare" || apex.Name != "@" || apex.Zone != "example.com" {
		t.Errorf("apex = %+v", apex)
	}
	if apex.APIToken != "cf-token" || !apex.Proxied || !apex.UseProxy || apex.TTL != 180 {
		t.Errorf("apex fields = %+v", apex)
	}

	www := cfg.Records[1]
	if www.Name != "www" || www.Zone != "example.com" || www.ZoneID != "zone123" || www.TTL != 180 {
		t.Errorf("www = %+v", www)
	}

	ali := cfg.Records[2]
	if ali.Provider != "aliyun" || ali.Name != "www" || ali.Zone != "example.cn" {
		t.Errorf("aliyun = %+v", ali)
	}
	if ali.AccessKeyID != "ak" || ali.AccessKeySecret != "secret" || !ali.UseProxy || ali.TTL != 600 {
		t.Errorf("aliyun fields = %+v", ali)
	}
	if GetRecordTTL(&www) != 180 || GetRecordTTL(&ali) != 600 {
		t.Errorf("default TTL cloudflare=%d aliyun=%d", GetRecordTTL(&www), GetRecordTTL(&ali))
	}
	if GetRecordProxy(cfg, &ali) != cfg.Proxy {
		t.Errorf("aliyun proxy = %q", GetRecordProxy(cfg, &ali))
	}
}

func TestParseConfigRejects(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "old env", raw: `{"env":{},"service":{"cf":{"provider":"cloudflare","token":"t"}},"apply":[{"interface":"eth0","domain":"example.com"}]}`, want: "unknown field"},
		{name: "no apply", raw: `{"service":{"cf":{"provider":"cloudflare","token":"t"}}}`, want: "apply"},
		{name: "empty apply", raw: `{"service":{"cf":{"provider":"cloudflare","token":"t"}},"apply":[]}`, want: "apply"},
		{name: "missing token", raw: `{"service":{"cf":{"provider":"cloudflare","token":""}},"apply":[{"interface":"eth0","domain":"example.com"}]}`, want: "token"},
		{name: "missing aliyun secret", raw: `{"service":{"ali":{"provider":"aliyun","access_key_id":"ak","access_key_secret":""}},"apply":[{"interface":"eth0","domain":"example.cn"}]}`, want: "access_key_secret"},
		{name: "proxy without url", raw: `{"service":{"cf":{"provider":"cloudflare","token":"t","use_proxy":true}},"apply":[{"interface":"eth0","domain":"example.com"}]}`, want: "use_proxy"},
		{name: "bad proxy scheme", raw: `{"general":{"proxy":"ftp://127.0.0.1"},"service":{"cf":{"provider":"cloudflare","token":"t"}},"apply":[{"interface":"eth0","domain":"example.com"}]}`, want: "unsupported proxy"},
		{name: "one label", raw: `{"service":{"cf":{"provider":"cloudflare","token":"t"}},"apply":[{"interface":"eth0","domain":"localhost"}]}`, want: "two labels"},
		{name: "netns without interface", raw: `{"general":{"urls":["https://ipv6.example"]},"service":{"cf":{"provider":"cloudflare","token":"t"}},"apply":[{"netns":"vpn","domain":"example.com"}]}`, want: "interface is required when netns is set"},
		{name: "netns dotdot", raw: `{"service":{"cf":{"provider":"cloudflare","token":"t"}},"apply":[{"netns":"../vpn","interface":"eth0","domain":"example.com"}]}`, want: "invalid netns name"},
		{name: "netns embedded dotdot", raw: `{"service":{"cf":{"provider":"cloudflare","token":"t"}},"apply":[{"netns":"a..b","interface":"eth0","domain":"example.com"}]}`, want: "invalid netns name"},
		{name: "netns path escape", raw: `{"service":{"cf":{"provider":"cloudflare","token":"t"}},"apply":[{"netns":"/etc/passwd","interface":"eth0","domain":"example.com"}]}`, want: "invalid netns name"},
		{name: "unknown service", raw: `{"service":{"cf":{"provider":"cloudflare","token":"t"}},"apply":[{"interface":"eth0","service":"ali","domain":"example.com"}]}`, want: "unknown service"},
		{name: "multi service missing alias", raw: `{"service":{"cf":{"provider":"cloudflare","token":"t"},"ali":{"provider":"aliyun","access_key_id":"ak","access_key_secret":"s"}},"apply":[{"interface":"eth0","domain":"example.com"}]}`, want: "service is required"},
		{name: "unused service", raw: `{"service":{"cf":{"provider":"cloudflare","token":"t"},"ali":{"provider":"aliyun","access_key_id":"ak","access_key_secret":"s"}},"apply":[{"interface":"eth0","service":"cf","domain":"example.com"}]}`, want: "not used by any apply"},
		{name: "domain object", raw: `{"service":{"cf":{"provider":"cloudflare","token":"t"}},"apply":[{"interface":"eth0","domain":{"name":"example.com"}}]}`, want: "domain must be a string"},
		{name: "no interface or urls", raw: `{"service":{"cf":{"provider":"cloudflare","token":"t"}},"apply":[{"domain":"example.com"}]}`, want: "interface"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseConfig([]byte(tt.raw))
			if err == nil {
				t.Fatal("parseConfig() error = nil")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want substring %q", err, tt.want)
			}
		})
	}
}

func TestParseNetNS(t *testing.T) {
	raw := []byte(`{
	  "service": {"cf": {"provider": "cloudflare", "token": "t"}},
	  "apply": [{"netns": "vpn", "interface": "vpn-mv", "domain": "example.com"}]
	}`)
	cfg, err := parseConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Sources) != 1 || cfg.Sources[0].NetNS != "vpn" || cfg.Sources[0].Interface != "vpn-mv" {
		t.Fatalf("ip source = %+v", cfg.Sources)
	}
	if cfg.Sources[0].ID != "vpn" {
		t.Fatalf("source id = %q", cfg.Sources[0].ID)
	}
}

func TestParseSources(t *testing.T) {
	raw := []byte(`{
	  "general": {"urls": ["https://ipv6.icanhazip.com"]},
	  "service": {"cf": {"provider": "cloudflare", "token": "t"}},
	  "apply": [
	    {"interface": "ens33", "domain": "nuz.example.com"},
	    {"netns": "vpn", "interface": "vpn-mv", "domain": "vpn.example.com"}
	  ]
	}`)
	cfg, err := parseConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ExplicitSources || len(cfg.Sources) != 2 {
		t.Fatalf("sources = %+v", cfg.Sources)
	}
	if cfg.Records[0].Source != "host" || cfg.Records[1].Source != "vpn" {
		t.Fatalf("record sources = %+v", cfg.Records)
	}
	if len(cfg.Sources[0].FallbackURLs) != 1 || len(cfg.Sources[1].FallbackURLs) != 1 {
		t.Fatalf("fallback inherit = %+v", cfg.Sources)
	}
	if err := ApplyRunFilter(cfg, "", "vpn"); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Sources) != 1 || cfg.Sources[0].ID != "vpn" {
		t.Fatalf("filtered = %+v", cfg.Sources)
	}
}

func TestParseURLsOnly(t *testing.T) {
	raw := []byte(`{
	  "general": {"urls": ["https://ipv6.example"]},
	  "service": {"cf": {"provider": "cloudflare", "token": "t"}},
	  "apply": [{"domain": "example.com"}]
	}`)
	cfg, err := parseConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Sources[0].ID != "host" || cfg.Sources[0].Interface != "" {
		t.Fatalf("urls-only source = %+v", cfg.Sources[0])
	}
}

func TestNetNSOSAndOverride(t *testing.T) {
	src := &IPSource{NetNS: "vpn", Interface: "eth0"}
	if err := validateIPSourceForOS("freebsd", src); err == nil || !strings.Contains(err.Error(), "netns is only supported on Linux") {
		t.Fatalf("freebsd error = %v", err)
	}
	if err := validateIPSourceForOS("linux", src); err != nil {
		t.Fatal(err)
	}

	cfg := &Config{Sources: []IPSource{{ID: "vpn", NetNS: "vpn", Interface: "eth0", FallbackURLs: []string{"https://ipv6.example"}}}}
	if err := ApplyNetNSOverride(cfg, ""); err != nil {
		t.Fatal(err)
	}
	if cfg.Sources[0].NetNS != "vpn" {
		t.Fatalf("empty override cleared netns: %+v", cfg.Sources[0])
	}
	if err := ApplyNetNSOverride(cfg, "other"); err != nil {
		t.Fatal(err)
	}
	if cfg.Sources[0].NetNS != "other" {
		t.Fatalf("override = %+v", cfg.Sources[0])
	}
	if err := ApplyNetNSOverride(cfg, "../vpn"); err == nil {
		t.Fatal("bad override was accepted")
	}
	if cfg.Sources[0].NetNS != "other" {
		t.Fatalf("failed override changed netns: %+v", cfg.Sources[0])
	}
}

func TestParseCacheFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cache.lastip")

	if got := ReadLastIP(path); got != "" {
		t.Errorf("missing cache = %q", got)
	}

	history := "# comment\n\n2026-05-01T10:30:00Z 2001:db8::1\n2026-05-02T10:30:00Z 2001:db8::2\n"
	if err := os.WriteFile(path, []byte(history), 0600); err != nil {
		t.Fatal(err)
	}
	if got := ReadLastIP(path); got != "2001:db8::2" {
		t.Errorf("history last IP = %q", got)
	}

	if err := WriteLastIP(path, "2001:db8::9"); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "2001:db8::9\n" {
		t.Errorf("written cache = %q", body)
	}
	if got := ReadLastIP(path); got != "2001:db8::9" {
		t.Errorf("bare IP = %q", got)
	}

	store := LoadSourceIPCache(path, []string{"host"}, 1)
	if store.Get("host") != "2001:db8::9" || store.Multi {
		t.Fatalf("single-source cache = %+v", store)
	}
	multiPath := filepath.Join(dir, "cache.multi")
	multi := LoadSourceIPCache(multiPath, []string{"host", "vpn"}, 2)
	if err := multi.Put("host", "2001:db8::1"); err != nil {
		t.Fatal(err)
	}
	if err := multi.Put("vpn", "2001:db8::2"); err != nil {
		t.Fatal(err)
	}
	again := LoadSourceIPCache(multiPath, []string{"vpn"}, 2)
	if again.Get("host") != "2001:db8::1" || again.Get("vpn") != "2001:db8::2" || !again.Multi {
		t.Fatalf("multi cache = %+v", again)
	}
}
