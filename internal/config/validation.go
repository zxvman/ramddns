package config

import (
	"errors"
	"fmt"
	"net/url"
	"runtime"
	"strings"

	"ramddns/internal/platform/ifaddr"
)

// validateConfig validates the configuration structure and required fields.
func validateConfig(cfg *Config) error {
	if len(cfg.Records) == 0 {
		return fmt.Errorf("at least one domain must be configured")
	}
	if len(cfg.Sources) == 0 {
		return fmt.Errorf("apply must not be empty")
	}

	seen := make(map[string]int, len(cfg.Sources))
	for i := range cfg.Sources {
		src := &cfg.Sources[i]
		where := ""
		if cfg.ExplicitSources {
			where = fmt.Sprintf("sources[%d]: ", i)
		}
		if err := validateIPSource(src); err != nil {
			return fmt.Errorf("%s%w", where, err)
		}
		if src.ID == "" {
			return fmt.Errorf("%sid is required", where)
		}
		if !sourceIDOK(src.ID) {
			return fmt.Errorf("%sinvalid id %q", where, src.ID)
		}
		if prev, ok := seen[src.ID]; ok {
			return fmt.Errorf("%sduplicate id %q (already sources[%d])", where, src.ID, prev)
		}
		seen[src.ID] = i
	}

	if err := validateProxy(cfg.Proxy); err != nil {
		return fmt.Errorf("invalid proxy: %w", err)
	}

	used := make(map[string]int, len(cfg.Sources))
	multi := len(cfg.Sources) > 1
	for i := range cfg.Records {
		record := &cfg.Records[i]
		if record.Source == "" {
			if multi {
				return fmt.Errorf("record[%d]: source is required when multiple sources are configured", i)
			}
			record.Source = cfg.Sources[0].ID
		}
		if _, ok := seen[record.Source]; !ok {
			return fmt.Errorf("record[%d]: unknown source %q", i, record.Source)
		}
		used[record.Source]++
		if err := validateRecord(record, i, cfg.Proxy); err != nil {
			return err
		}
	}
	for _, src := range cfg.Sources {
		if used[src.ID] == 0 {
			return fmt.Errorf("address source %q is not used by any domain", src.ID)
		}
	}

	return nil
}

func validateIPSource(ipSource *IPSource) error {
	return validateIPSourceForOS(runtime.GOOS, ipSource)
}

func validateIPSourceForOS(goos string, ipSource *IPSource) error {
	if ipSource.NetNS != "" {
		if goos != "linux" {
			return errors.New("netns is only supported on Linux")
		}
		if strings.TrimSpace(ipSource.Interface) == "" {
			return errors.New("interface is required when netns is set")
		}
		if _, err := ifaddr.ResolveNetNSPath(ipSource.NetNS); err != nil {
			return err
		}
	}
	hasInterface := ipSource.Interface != ""
	hasURLs := len(ipSource.FallbackURLs) > 0
	if !hasInterface && !hasURLs {
		return fmt.Errorf("either 'interface' or urls must be configured")
	}
	return nil
}

func validateProxy(proxyURL string) error {
	if proxyURL == "" {
		return nil
	}
	u, err := url.Parse(proxyURL)
	if err != nil || u.Scheme == "" {
		return fmt.Errorf("proxy must include scheme (e.g., 'socks5://', 'http://')")
	}
	scheme := strings.ToLower(u.Scheme)
	if !isValidProxyScheme(scheme) {
		return fmt.Errorf("unsupported proxy scheme '%s'", scheme)
	}
	return nil
}

func isValidProxyScheme(scheme string) bool {
	valid := map[string]bool{
		"http": true, "https": true,
		"socks5": true, "socks5h": true,
	}
	return valid[scheme]
}

func validateRecord(record *RecordConfig, index int, globalProxy string) error {
	if record.Provider == "" {
		return fmt.Errorf("record[%d]: provider is required", index)
	}
	if record.Zone == "" {
		return fmt.Errorf("record[%d]: zone is required", index)
	}
	if record.Name == "" {
		return fmt.Errorf("record[%d]: name is required", index)
	}

	if record.UseProxy && globalProxy == "" {
		return fmt.Errorf("record[%d]: use_proxy is true but no global proxy configured", index)
	}

	switch record.Provider {
	case "cloudflare":
		return validateCloudflareRecord(record, index)
	case "aliyun":
		return validateAliyunRecord(record, index)
	default:
		return fmt.Errorf("record[%d]: unsupported provider '%s'", index, record.Provider)
	}
}

func validateCloudflareRecord(record *RecordConfig, index int) error {
	if record.APIToken == "" {
		return fmt.Errorf("record[%d]: api_token is required for Cloudflare", index)
	}
	return nil
}

func validateAliyunRecord(record *RecordConfig, index int) error {
	if record.AccessKeyID == "" {
		return fmt.Errorf("record[%d]: access_key_id is required for Aliyun", index)
	}
	if record.AccessKeySecret == "" {
		return fmt.Errorf("record[%d]: access_key_secret is required for Aliyun", index)
	}
	return nil
}
