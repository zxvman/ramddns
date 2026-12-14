package config

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"ramddns/internal/log"
)

var sourceIDRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

// IPSource specifies how to obtain one IPv6 address.
type IPSource struct {
	ID           string
	NetNS        string
	Interface    string
	FallbackURLs []string
}

// RecordConfig is one DNS record after the config file has been flattened.
// Name is the RR label; "@" is the zone apex. Type is always AAAA.
type RecordConfig struct {
	Provider string
	Zone     string
	Name     string
	Source   string
	TTL      int
	Proxied  bool
	UseProxy bool

	APIToken string
	ZoneID   string

	AccessKeyID     string
	AccessKeySecret string
}

// Config is the runtime configuration.
type Config struct {
	Sources         []IPSource
	ExplicitSources bool
	Proxy           string
	Records         []RecordConfig
}

type fileConfig struct {
	General *fileGeneral           `json:"general"`
	Service map[string]fileService `json:"service"`
	Apply   []fileApply            `json:"apply"`
}

type fileGeneral struct {
	Proxy string   `json:"proxy"`
	URLs  []string `json:"urls"`
}

type fileService struct {
	Provider        string `json:"provider"`
	Token           string `json:"token"`
	ZoneID          string `json:"zone_id"`
	TTL             int    `json:"ttl"`
	Proxied         bool   `json:"proxied"`
	UseProxy        bool   `json:"use_proxy"`
	AccessKeyID     string `json:"access_key_id"`
	AccessKeySecret string `json:"access_key_secret"`
}

type fileApply struct {
	Interface string     `json:"interface"`
	NetNS     string     `json:"netns"`
	Service   string     `json:"service"`
	Domain    DomainList `json:"domain"`
}

// DomainList is a single FQDN or a list of FQDNs.
type DomainList []string

func (d *DomainList) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		s = strings.TrimSpace(s)
		if s == "" {
			return fmt.Errorf("domain must not be empty")
		}
		*d = DomainList{s}
		return nil
	}
	var arr []string
	if err := json.Unmarshal(b, &arr); err != nil {
		return fmt.Errorf("domain must be a string or an array of strings")
	}
	if len(arr) == 0 {
		return fmt.Errorf("domain must not be empty")
	}
	out := make(DomainList, 0, len(arr))
	for _, item := range arr {
		item = strings.TrimSpace(item)
		if item == "" {
			return fmt.Errorf("domain must not be empty")
		}
		out = append(out, item)
	}
	*d = out
	return nil
}

type serviceDef struct {
	Alias           string
	Provider        string
	Token           string
	ZoneID          string
	TTL             int
	Proxied         bool
	UseProxy        bool
	AccessKeyID     string
	AccessKeySecret string
}

type applyItem struct {
	Interface    string
	NetNS        string
	ServiceAlias string
	Domains      []string
}

// ReadConfig reads and validates config from a JSON file.
// quiet is accepted for call-site compatibility and is unused.
func ReadConfig(path string, quiet bool) (*Config, string) {
	_ = quiet

	configFile, err := filepath.Abs(path)
	if err != nil {
		log.Error("Failed to resolve config path", "err", err)
		return nil, ""
	}

	data, err := os.ReadFile(configFile)
	if err != nil {
		log.Error("Failed to read config file", "err", err)
		return nil, ""
	}

	cfg, err := parseConfig(data)
	if err != nil {
		log.Error("Invalid config", "err", err)
		return nil, ""
	}
	return cfg, configFile
}

func parseConfig(data []byte) (*Config, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()

	var file fileConfig
	if err := dec.Decode(&file); err != nil {
		return nil, fmt.Errorf("配置文件 JSON 格式错误：%w", err)
	}
	if dec.More() {
		return nil, fmt.Errorf("配置文件 JSON 格式错误：extra data after JSON value")
	}

	cfg := &Config{}
	var urls []string
	if file.General != nil {
		cfg.Proxy = strings.TrimSpace(file.General.Proxy)
		copied, err := copyURLs(file.General.URLs, "general")
		if err != nil {
			return nil, err
		}
		urls = copied
	}

	services, err := parseServices(file.Service)
	if err != nil {
		return nil, err
	}
	applies, err := parseApplies(file.Apply, services)
	if err != nil {
		return nil, err
	}
	if err := flattenApply(cfg, services, applies, urls); err != nil {
		return nil, err
	}
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func copyURLs(raw []string, where string) ([]string, error) {
	var urls []string
	for _, item := range raw {
		url := strings.TrimSpace(item)
		if url == "" {
			return nil, fmt.Errorf("%s: urls entries must be non-empty strings", where)
		}
		urls = append(urls, url)
	}
	return urls, nil
}

func parseServices(raw map[string]fileService) ([]serviceDef, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("service must be a non-empty object")
	}
	out := make([]serviceDef, 0, len(raw))
	seen := map[string]struct{}{}
	for alias, body := range raw {
		alias = strings.TrimSpace(alias)
		where := fmt.Sprintf("service.%s", alias)
		if alias == "" || !sourceIDOK(alias) {
			return nil, fmt.Errorf("%s: invalid service name", where)
		}
		if _, ok := seen[alias]; ok {
			return nil, fmt.Errorf("%s: duplicate service name", where)
		}
		svc, err := parseService(alias, body, where)
		if err != nil {
			return nil, err
		}
		seen[alias] = struct{}{}
		out = append(out, svc)
	}
	return out, nil
}

func parseService(alias string, body fileService, where string) (serviceDef, error) {
	provider := strings.ToLower(strings.TrimSpace(body.Provider))
	if provider == "" {
		return serviceDef{}, fmt.Errorf("%s: provider is required", where)
	}
	if provider != "cloudflare" && provider != "aliyun" {
		return serviceDef{}, fmt.Errorf("%s: unsupported provider %q", where, body.Provider)
	}
	if body.TTL < 0 {
		return serviceDef{}, fmt.Errorf("%s: ttl must not be negative", where)
	}
	svc := serviceDef{
		Alias:    alias,
		Provider: provider,
		TTL:      body.TTL,
		UseProxy: body.UseProxy,
	}
	if provider == "cloudflare" {
		if strings.TrimSpace(body.AccessKeyID) != "" || strings.TrimSpace(body.AccessKeySecret) != "" {
			return serviceDef{}, fmt.Errorf("%s: access_key_id/access_key_secret are not valid for cloudflare", where)
		}
		svc.Token = strings.TrimSpace(body.Token)
		if svc.Token == "" {
			return serviceDef{}, fmt.Errorf("%s: token is required", where)
		}
		svc.ZoneID = strings.TrimSpace(body.ZoneID)
		svc.Proxied = body.Proxied
	} else {
		if strings.TrimSpace(body.Token) != "" || strings.TrimSpace(body.ZoneID) != "" || body.Proxied {
			return serviceDef{}, fmt.Errorf("%s: token/zone_id/proxied are not valid for aliyun", where)
		}
		svc.AccessKeyID = strings.TrimSpace(body.AccessKeyID)
		svc.AccessKeySecret = strings.TrimSpace(body.AccessKeySecret)
		if svc.AccessKeyID == "" {
			return serviceDef{}, fmt.Errorf("%s: access_key_id is required", where)
		}
		if svc.AccessKeySecret == "" {
			return serviceDef{}, fmt.Errorf("%s: access_key_secret is required", where)
		}
	}
	return svc, nil
}

func parseApplies(raw []fileApply, services []serviceDef) ([]applyItem, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("apply must be a non-empty array")
	}
	byAlias := make(map[string]serviceDef, len(services))
	for _, svc := range services {
		byAlias[svc.Alias] = svc
	}
	used := map[string]int{}
	out := make([]applyItem, 0, len(raw))
	for i, body := range raw {
		where := fmt.Sprintf("apply[%d]", i)
		alias := strings.TrimSpace(body.Service)
		if alias == "" {
			if len(services) != 1 {
				return nil, fmt.Errorf("%s: service is required when multiple services are configured", where)
			}
			alias = services[0].Alias
		}
		if _, ok := byAlias[alias]; !ok {
			return nil, fmt.Errorf("%s: unknown service %q", where, alias)
		}
		if len(body.Domain) == 0 {
			return nil, fmt.Errorf("%s: domain is required", where)
		}
		used[alias]++
		out = append(out, applyItem{
			Interface:    strings.TrimSpace(body.Interface),
			NetNS:        strings.TrimSpace(body.NetNS),
			ServiceAlias: alias,
			Domains:      append([]string(nil), body.Domain...),
		})
	}
	for _, svc := range services {
		if used[svc.Alias] == 0 {
			return nil, fmt.Errorf("service %q is not used by any apply", svc.Alias)
		}
	}
	return out, nil
}

func flattenApply(cfg *Config, services []serviceDef, applies []applyItem, urls []string) error {
	byAlias := make(map[string]*serviceDef, len(services))
	for i := range services {
		byAlias[services[i].Alias] = &services[i]
	}

	type key struct{ netns, iface string }
	indexOf := map[key]int{}
	var groups []IPSource
	hostGroups := 0
	for _, item := range applies {
		k := key{item.NetNS, item.Interface}
		if _, ok := indexOf[k]; ok {
			continue
		}
		if item.NetNS == "" {
			hostGroups++
		}
		indexOf[k] = len(groups)
		groups = append(groups, IPSource{
			NetNS:        item.NetNS,
			Interface:    item.Interface,
			FallbackURLs: append([]string(nil), urls...),
		})
	}

	usedIDs := map[string]struct{}{}
	for i := range groups {
		src := &groups[i]
		if src.NetNS == "" && hostGroups > 1 && src.Interface != "" {
			src.ID = src.Interface
		} else {
			src.ID = defaultSourceID(*src)
		}
		if _, ok := usedIDs[src.ID]; ok {
			return fmt.Errorf("duplicate address source id %q", src.ID)
		}
		usedIDs[src.ID] = struct{}{}
	}

	cfg.ExplicitSources = len(groups) > 1
	cfg.Sources = groups

	for i, item := range applies {
		src := groups[indexOf[key{item.NetNS, item.Interface}]]
		svc := byAlias[item.ServiceAlias]
		for j, fqdn := range item.Domains {
			where := fmt.Sprintf("apply[%d].domain[%d]", i, j)
			rr, zone, err := splitFQDN(fqdn)
			if err != nil {
				return fmt.Errorf("%s: %w", where, err)
			}
			cfg.Records = append(cfg.Records, RecordConfig{
				Provider:        svc.Provider,
				Zone:            zone,
				Name:            rr,
				Source:          src.ID,
				TTL:             svc.TTL,
				Proxied:         svc.Proxied,
				UseProxy:        svc.UseProxy,
				APIToken:        svc.Token,
				ZoneID:          svc.ZoneID,
				AccessKeyID:     svc.AccessKeyID,
				AccessKeySecret: svc.AccessKeySecret,
			})
		}
	}
	return nil
}

func defaultSourceID(src IPSource) string {
	if src.ID != "" {
		return src.ID
	}
	if src.NetNS == "" {
		return "host"
	}
	if strings.Contains(src.NetNS, "/") {
		return filepath.Base(src.NetNS)
	}
	return src.NetNS
}

// ApplyNetNSOverride replaces the configured netns when name is non-empty.
// An empty name keeps the file value. Multi-source files treat it as a filter.
func ApplyNetNSOverride(cfg *Config, name string) error {
	return ApplyRunFilter(cfg, name, "")
}

// ApplyRunFilter applies --netns and --source. Empty values are ignored.
func ApplyRunFilter(cfg *Config, netns, source string) error {
	if cfg == nil {
		return nil
	}
	netns = strings.TrimSpace(netns)
	source = strings.TrimSpace(source)
	if netns == "" && source == "" {
		return nil
	}

	if !cfg.ExplicitSources {
		if source != "" && (len(cfg.Sources) != 1 || cfg.Sources[0].ID != source) {
			id := ""
			if len(cfg.Sources) == 1 {
				id = cfg.Sources[0].ID
			}
			return fmt.Errorf("source %q does not match configured source %q", source, id)
		}
		if netns == "" {
			return nil
		}
		if len(cfg.Sources) != 1 {
			return fmt.Errorf("no source to override")
		}
		next := cfg.Sources[0]
		next.NetNS = netns
		if err := validateIPSource(&next); err != nil {
			return err
		}
		cfg.Sources[0] = next
		return nil
	}

	matched := slices.DeleteFunc(slices.Clone(cfg.Sources), func(src IPSource) bool {
		if source != "" && src.ID != source {
			return true
		}
		return netns != "" && src.NetNS != netns
	})
	if len(matched) == 0 {
		return fmt.Errorf("no source matched netns=%q source=%q", netns, source)
	}
	if netns != "" && source == "" && len(matched) != 1 {
		return fmt.Errorf("netns %q matches %d sources", netns, len(matched))
	}
	cfg.Sources = matched
	return nil
}

// splitFQDN turns a DNS name into an RR label and a zone.
// Two labels are the zone apex. Three or more labels use the leftmost label
// as the RR. A multi-label public suffix such as example.com.cn cannot be
// distinguished from a host under that suffix.
func splitFQDN(raw string) (string, string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "", "", fmt.Errorf("name is empty")
	}
	if strings.ContainsAny(s, " \t") {
		return "", "", fmt.Errorf("name must not contain whitespace")
	}
	s = strings.TrimRight(s, ".")
	if s == "" {
		return "", "", fmt.Errorf("name is empty")
	}

	labels := strings.Split(s, ".")
	if len(labels) < 2 {
		return "", "", fmt.Errorf("name must contain at least two labels, for example example.com")
	}
	for _, label := range labels {
		if label == "" {
			return "", "", fmt.Errorf("name has an empty label")
		}
	}
	if len(labels) == 2 {
		return "@", s, nil
	}
	return labels[0], strings.Join(labels[1:], "."), nil
}

// RecordFQDN is the name shown to the user. Apex records are the zone itself.
func RecordFQDN(record *RecordConfig) string {
	if record.Name == "@" {
		return record.Zone
	}
	return record.Name + "." + record.Zone
}

// RecordsForSource returns records assigned to id.
func RecordsForSource(cfg *Config, id string) []RecordConfig {
	if cfg == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(cfg.Records), func(rec RecordConfig) bool {
		return rec.Source != id
	})
}

// SourceIDs returns the id of each source, in order.
func SourceIDs(sources []IPSource) []string {
	ids := make([]string, len(sources))
	for i, src := range sources {
		ids[i] = src.ID
	}
	return ids
}

func sourceIDOK(id string) bool {
	return sourceIDRe.MatchString(id) && !strings.Contains(id, "..")
}

// GetCacheFilePath returns the path for storing the last IP.
func GetCacheFilePath(configFile string, workDir string) string {
	if workDir != "" {
		if err := os.MkdirAll(workDir, 0755); err != nil {
			log.Error("Failed to create work dir; falling back to the config directory", "dir", workDir, "err", err)
			return filepath.Join(filepath.Dir(configFile), "cache.lastip")
		}
		return filepath.Join(workDir, "cache.lastip")
	}
	return filepath.Join(filepath.Dir(configFile), "cache.lastip")
}

// GetRecordProxy returns the proxy URL for a specific record.
func GetRecordProxy(cfg *Config, record *RecordConfig) string {
	if !record.UseProxy {
		return ""
	}
	return cfg.Proxy
}

// GetRecordTTL returns the effective TTL for a record.
func GetRecordTTL(record *RecordConfig) int {
	if record.TTL > 0 {
		return record.TTL
	}
	if record.Provider == "cloudflare" {
		return 180
	}
	return 600
}

// CacheFileData holds the last IP read from the cache file.
type CacheFileData struct {
	LastIP string
}

// ParseCacheFile reads the cache file. The last non-empty line wins.
// A line with a space is an old "RFC3339 ip" history entry; the IP is the second field.
// A line without a space is the IP itself. A JSON object is ignored here.
func ParseCacheFile(path string) CacheFileData {
	var data CacheFileData

	content, err := os.ReadFile(path)
	if err != nil {
		return data
	}
	trim := bytes.TrimSpace(content)
	if len(trim) > 0 && trim[0] == '{' {
		return data
	}

	scanner := bufio.NewScanner(strings.NewReader(string(content)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		ip := line
		if space := strings.IndexByte(line, ' '); space >= 0 {
			ip = strings.TrimSpace(line[space+1:])
		}
		if ip != "" {
			data.LastIP = ip
		}
	}
	return data
}

// ReadLastIP reads the last IP from a single-source cache file.
func ReadLastIP(path string) string {
	return ParseCacheFile(path).LastIP
}

// WriteLastIP overwrites the cache with a single IP line.
func WriteLastIP(path string, ip string) error {
	return os.WriteFile(path, []byte(ip+"\n"), 0600)
}

// SourceIPCache stores last IPs keyed by source id.
type SourceIPCache struct {
	Path  string
	Multi bool
	IPs   map[string]string
}

// LoadSourceIPCache reads cache.lastip as a bare IP or a JSON object.
// origCount is the number of sources in the file before --source/--netns filtering.
func LoadSourceIPCache(path string, sourceIDs []string, origCount int) SourceIPCache {
	c := SourceIPCache{Path: path, Multi: origCount > 1, IPs: map[string]string{}}
	content, err := os.ReadFile(path)
	if err != nil {
		return c
	}
	trim := bytes.TrimSpace(content)
	if len(trim) > 0 && trim[0] == '{' {
		var obj map[string]string
		if json.Unmarshal(trim, &obj) == nil && obj != nil {
			c.IPs = obj
			c.Multi = true
		}
		return c
	}
	bare := ParseCacheFile(path).LastIP
	if bare != "" && origCount == 1 && len(sourceIDs) == 1 {
		c.IPs[sourceIDs[0]] = bare
	}
	return c
}

// Get returns the last IP for a source id.
func (c *SourceIPCache) Get(id string) string {
	if c == nil || c.IPs == nil {
		return ""
	}
	return c.IPs[id]
}

// Put writes one source's IP. Other keys in a multi-source cache are kept.
func (c *SourceIPCache) Put(id, ip string) error {
	if c.IPs == nil {
		c.IPs = map[string]string{}
	}
	c.IPs[id] = ip
	if c.Multi {
		out, err := json.Marshal(c.IPs)
		if err != nil {
			return err
		}
		return os.WriteFile(c.Path, append(out, '\n'), 0600)
	}
	return WriteLastIP(c.Path, ip)
}

// UpdateZoneIDCache saves a Cloudflare Zone ID to a local cache file.
func UpdateZoneIDCache(path string, zone string, zoneID string) error {
	zoneIDs := make(map[string]string)
	data, err := os.ReadFile(path)
	if err == nil {
		_ = json.Unmarshal(data, &zoneIDs)
	}
	zoneIDs[zone] = zoneID

	out, err := json.MarshalIndent(zoneIDs, "", "    ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, out, 0600)
}

// ReadZoneIDCache reads a Zone ID cache file.
func ReadZoneIDCache(path string) map[string]string {
	zoneIDs := make(map[string]string)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	if err := json.Unmarshal(data, &zoneIDs); err != nil {
		return nil
	}
	return zoneIDs
}
