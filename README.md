# ramddns

[![License](https://img.shields.io/badge/license-BSD--3--Clause-blue.svg)](LICENSE)
[![Go Version](https://img.shields.io/badge/go-1.23+-00ADD8?logo=go)](https://golang.org)

用 Go 写的 IPv6 DDNS 客户端。从网卡或 HTTP 接口取出当前 IPv6，更新 Cloudflare 和阿里云的 AAAA 记录。配置和 gekddns 相同。

只支持 Linux 和 FreeBSD。两个平台的网卡读取都不使用 CGo。Linux 用 `vishvananda/netlink`，FreeBSD 14+ 用与 `ifconfig` 相同的 netlink 路径。

## 快速开始

```bash
./build.sh
./build/ramddns version

cp config.example.json config.json
./build/ramddns run -c config.json
```

## 文档

完整用法见 [wiki 文档目录](wiki/catalog.md)：

- [构建](wiki/build.md)
- [配置](wiki/configuration.md)
- [运行、参数与缓存](wiki/usage.md)
- [网络命名空间（netns）](wiki/netns.md)
- [systemd 部署](wiki/systemd.md)
- [cron 定时运行](wiki/cron.md)

## 许可

BSD-3-Clause。见 [LICENSE](LICENSE)。

依赖：[Cobra](https://github.com/spf13/cobra)、[netlink](https://github.com/vishvananda/netlink)、[netns](https://github.com/vishvananda/netns)。
