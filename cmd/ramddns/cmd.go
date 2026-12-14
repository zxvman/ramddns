package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"ramddns/internal/config"
	"ramddns/internal/log"
	"ramddns/internal/platform/ifaddr"
	"ramddns/internal/provider/cloudflare"
	"ramddns/internal/provider/factory"
)

var (
	version   = "dev"
	commit    = ""
	buildDate = ""
)

func printVersion() {
	fmt.Printf("ramddns %s\n", version)
	if commit != "" {
		fmt.Printf("commit: %s\n", commit)
	}
	if buildDate != "" {
		fmt.Printf("built: %s\n", buildDate)
	}
}

var rootCmd = &cobra.Command{
	Use:   "ramddns",
	Short: "轻量级 DDNS 客户端 - 支持多域名多服务商",
}

var runCmd = &cobra.Command{
	Use:   "run",
	Short: "运行 DDNS 更新",
	Run: func(cmd *cobra.Command, args []string) {
		configPath, _ := cmd.Flags().GetString("config")
		dirPath, _ := cmd.Flags().GetString("dir")
		ignoreCache, _ := cmd.Flags().GetBool("ignore")
		timeout, _ := cmd.Flags().GetInt("timeout")
		netnsFlag, _ := cmd.Flags().GetString("netns")
		sourceFlag, _ := cmd.Flags().GetString("source")

		if configPath == "" {
			if dirPath == "" {
				fmt.Fprintln(os.Stderr, "缺少配置文件参数：--config，或请通过--dir 指定工作目录以在其中查找 config.json")
				os.Exit(1)
			}
			configPath = filepath.Join(dirPath, "config.json")
			if _, err := os.Stat(configPath); os.IsNotExist(err) {
				fmt.Fprintf(os.Stderr, "配置文件未找到：%s\n", configPath)
				os.Exit(1)
			}
		}

		if err := log.Init(); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to initialize logging: %v\n", err)
			os.Exit(1)
		}

		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
		defer cancel()

		sigChan := make(chan os.Signal, 1)
		signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
		go func() {
			<-sigChan
			log.Info("Received shutdown signal, exiting...")
			cancel()
		}()

		cfg, absConfigFile := config.ReadConfig(configPath, false)
		if cfg == nil {
			fmt.Fprintln(os.Stderr, "Failed to load configuration")
			os.Exit(1)
		}
		origCount := len(cfg.Sources)
		if err := config.ApplyRunFilter(cfg, netnsFlag, sourceFlag); err != nil {
			log.Error("Invalid config", "err", err)
			os.Exit(1)
		}

		log.Info("ramddns starting", "records", len(cfg.Records), "sources", len(cfg.Sources))
		if ignoreCache {
			log.Info("Ignoring cache (--ignore), forcing DDNS update")
		}

		cacheFilePath := config.GetCacheFilePath(absConfigFile, dirPath)
		ipCache := config.LoadSourceIPCache(cacheFilePath, config.SourceIDs(cfg.Sources), origCount)
		refreshCache := config.LoadRefreshCache(config.GetRefreshCacheFilePath(cacheFilePath))

		exitCode := 0
		sourceOK := 0
		sourceFail := 0
		for _, src := range cfg.Sources {
			code := runSource(ctx, cfg, src, cacheFilePath, &ipCache, refreshCache, ignoreCache)
			if code == 0 {
				sourceOK++
				continue
			}
			sourceFail++
			if exitCode == 0 {
				exitCode = code
			}
		}
		if len(cfg.Sources) > 1 {
			if sourceFail == 0 {
				log.Success("Done: sources finished", "ok", sourceOK, "failed", sourceFail)
			} else {
				log.Error("Done: sources finished", "ok", sourceOK, "failed", sourceFail)
			}
		}
		if exitCode != 0 {
			os.Exit(exitCode)
		}
	},
}

func runSource(ctx context.Context, cfg *config.Config, src config.IPSource, cacheFilePath string, ipCache *config.SourceIPCache, refreshCache *config.RefreshCache, ignoreCache bool) int {
	recs := config.RecordsForSource(cfg, src.ID)
	if len(recs) == 0 {
		log.Error("no records for source", "source", src.ID)
		return 1
	}

	currentIP, err := getCurrentIP(ctx, src)
	if err != nil {
		var probeErr *ifaddr.ProbeError
		if errors.As(err, &probeErr) && probeErr.Code > 1 {
			return probeErr.Code
		}
		log.Error("Failed to get current IP", "source", src.ID, "err", err)
		return 1
	}
	log.Info("Current IPv6 address", "source", src.ID, "ip", currentIP)

	lastIP := ipCache.Get(src.ID)
	now := time.Now().Unix()
	lastSuccess, hasLastSuccess := refreshCache.Get(src.ID)
	if config.ShouldSkipUpdate(ignoreCache, lastIP, currentIP, lastSuccess, hasLastSuccess, now) {
		log.Success("Done: IPv6 is unchanged, DNS update skipped", "source", src.ID, "ip", currentIP)
		return 0
	}
	if !ignoreCache && lastIP != "" && lastIP == currentIP {
		elapsed := "never"
		if hasLastSuccess && now >= lastSuccess {
			elapsed = formatElapsed(now - lastSuccess)
		}
		log.Info("Force refresh due, bypassing cache", "source", src.ID, "elapsed", elapsed, "interval", "6h")
	} else if !ignoreCache && lastIP != "" {
		log.Info("IP changed", "source", src.ID, "from", lastIP, "to", currentIP)
	}

	successCount, failCount := updateRecords(ctx, cfg, recs, currentIP, cacheFilePath)
	if failCount == 0 {
		log.Success("Done: records updated", "source", src.ID, "updated", successCount, "failed", failCount)
	} else {
		log.Error("Done: records updated", "source", src.ID, "updated", successCount, "failed", failCount)
	}
	if !ignoreCache && failCount == 0 && successCount > 0 {
		if err := ipCache.Put(src.ID, currentIP); err != nil {
			log.Warning("Failed to write IP to cache", "err", err)
		}
		if err := refreshCache.Put(src.ID, time.Now().Unix()); err != nil {
			log.Warning("Failed to write refresh cache", "err", err)
		}
	}
	if failCount > 0 {
		return 1
	}
	return 0
}

func formatElapsed(seconds int64) string {
	if seconds < 0 {
		seconds = 0
	}
	hours := seconds / 3600
	minutes := (seconds % 3600) / 60
	if hours > 0 {
		return fmt.Sprintf("%dh%dm", hours, minutes)
	}
	if minutes > 0 {
		return fmt.Sprintf("%dm", minutes)
	}
	return fmt.Sprintf("%ds", seconds)
}

// getCurrentIP gets the current IPv6 address.
// A configured netns is probed only inside the re-exec child. Failure does
// not fall back to the host interfaces or the host HTTP APIs.
func getCurrentIP(ctx context.Context, src config.IPSource) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if src.NetNS != "" {
		result, err := ifaddr.ProbeNetNS(ctx, src.NetNS, src.Interface, src.FallbackURLs)
		if err != nil {
			return "", err
		}
		return result.IP, nil
	}

	var infos []ifaddr.IPv6Info
	var err error

	if src.Interface != "" {
		infos, err = ifaddr.GetAvailableIPv6(src.Interface)
		if err != nil {
			log.Info("Interface failed", "interface", src.Interface, "err", err)
			log.Info("Trying fallback API...")
			infos, err = ifaddr.GetIPv6FromAPIs(ctx, src.FallbackURLs, false)
			if err != nil {
				return "", err
			}
		}
	} else {
		infos, err = ifaddr.GetIPv6FromAPIs(ctx, src.FallbackURLs, false)
		if err != nil {
			return "", err
		}
	}

	return ifaddr.SelectBestIPv6(infos)
}

// updateRecords updates the given DNS records in parallel.
func updateRecords(ctx context.Context, cfg *config.Config, recs []config.RecordConfig, currentIP string, cacheFilePath string) (int, int) {
	var wg sync.WaitGroup
	results := make([]updateResult, len(recs))
	var mu sync.Mutex

	for i, record := range recs {
		wg.Add(1)
		go func(idx int, rec config.RecordConfig) {
			defer wg.Done()
			result := updateSingleRecord(ctx, cfg, &rec, currentIP, cacheFilePath)
			mu.Lock()
			results[idx] = result
			mu.Unlock()
		}(i, record)
	}

	wg.Wait()

	successCount, failCount := 0, 0
	for _, result := range results {
		if result.success {
			successCount++
		} else {
			failCount++
		}
	}
	return successCount, failCount
}

type updateResult struct {
	success bool
	err     error
	record  string
}

func updateSingleRecord(ctx context.Context, cfg *config.Config, record *config.RecordConfig, currentIP string, cacheFilePath string) updateResult {
	result := updateResult{record: config.RecordFQDN(record)}

	select {
	case <-ctx.Done():
		result.err = ctx.Err()
		return result
	default:
	}

	log.Info("Processing record", "record", result.record, "provider", record.Provider)

	provider, err := factory.GetProvider(cfg, record)
	if err != nil {
		log.Error("Failed to create provider", "record", result.record, "err", err)
		result.err = err
		return result
	}

	if record.Provider == "cloudflare" {
		if err := setupCloudflareRecord(ctx, provider, record, cacheFilePath); err != nil {
			result.err = err
			return result
		}
	}

	ttl := config.GetRecordTTL(record)
	extra := buildExtraConfig(record)

	success, err := provider.UpsertRecord(ctx, record.Zone, record.Name, currentIP, ttl, extra)
	if err != nil {
		log.Error("Failed to update record", "record", result.record, "err", err)
		result.err = err
		return result
	}

	if success {
		log.Success("Record updated successfully", "record", result.record)
		result.success = true
	} else {
		log.Error("Record update returned false", "record", result.record)
		result.success = false
	}
	return result
}

func setupCloudflareRecord(ctx context.Context, provider any, record *config.RecordConfig, cacheFilePath string) error {
	cfProvider, ok := provider.(*cloudflare.CloudflareProvider)
	if !ok {
		return fmt.Errorf("failed to cast provider to CloudflareProvider")
	}

	cacheZoneIDPath := filepath.Join(filepath.Dir(cacheFilePath), "cache.zoneid.json")
	zoneID := record.ZoneID

	if zoneID == "" {
		if cached := config.ReadZoneIDCache(cacheZoneIDPath); cached != nil {
			zoneID = cached[record.Zone]
			record.ZoneID = zoneID
		}
	}

	if zoneID == "" {
		log.Info("Zone ID not configured, fetching", "zone", record.Zone)
		var err error
		zoneID, err = cfProvider.GetZoneID(ctx, record.Zone)
		if err != nil {
			log.Error("Failed to fetch Zone ID", "err", err)
			return fmt.Errorf("failed to get Zone ID: %w", err)
		}
		record.ZoneID = zoneID
		log.Info("Zone ID fetched", "zone_id", zoneID)

		if err := config.UpdateZoneIDCache(cacheZoneIDPath, record.Zone, zoneID); err != nil {
			log.Warning("Failed to save Zone ID cache", "err", err)
		}
	}

	return nil
}

func buildExtraConfig(record *config.RecordConfig) map[string]interface{} {
	extra := make(map[string]interface{})
	if record.Provider == "cloudflare" {
		extra["proxied"] = record.Proxied
		extra["zoneID"] = record.ZoneID
	}
	return extra
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "显示版本信息",
	Run: func(cmd *cobra.Command, args []string) {
		printVersion()
	},
}

// probeCmd is the re-exec child. It must not call log.Init: stdout is JSON only.
var probeCmd = &cobra.Command{
	Use:    "__probe",
	Hidden: true,
	Run: func(cmd *cobra.Command, args []string) {
		ns, _ := cmd.Flags().GetString("netns")
		iface, _ := cmd.Flags().GetString("iface")
		rawURLs, _ := cmd.Flags().GetString("fallback-urls")
		os.Exit(ifaddr.RunProbe(ns, iface, ifaddr.SplitList(rawURLs)))
	},
}

func Execute() {
	runCmd.Flags().StringP("config", "c", "", "配置文件路径 (JSON 格式)")
	runCmd.Flags().StringP("dir", "d", "", "工作目录（用于存放缓存）")
	runCmd.Flags().BoolP("ignore", "i", false, "忽略缓存，强制更新且不写入缓存")
	runCmd.Flags().IntP("timeout", "t", 300, "超时时间（秒），默认 300 秒")
	runCmd.Flags().String("netns", "", "Linux 网络命名空间。只有一个地址源时覆盖配置；多个地址源时只跑这个 netns")
	runCmd.Flags().String("source", "", "只跑这个地址源。多源时用来选择宿主机源（host）")

	probeCmd.Flags().String("netns", "", "network namespace name or /run/netns path")
	probeCmd.Flags().String("iface", "", "interface name")
	probeCmd.Flags().String("fallback-urls", "", "comma-separated fallback URLs")

	rootCmd.AddCommand(runCmd)
	rootCmd.AddCommand(versionCmd)
	rootCmd.AddCommand(probeCmd)
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "命令执行失败：%v\n", err)
		os.Exit(1)
	}
}
