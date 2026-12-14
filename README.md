# ramddns

[![License](https://img.shields.io/badge/license-BSD--3--Clause-blue.svg)](LICENSE)
[![Go Version](https://img.shields.io/badge/go-1.23+-00ADD8?logo=go)](https://golang.org)

用 Go 写的 IPv6 DDNS 客户端。从网卡或 HTTP 接口取出当前 IPv6，更新 Cloudflare 和阿里云的 AAAA 记录。配置和 gekddns 相同。

只支持 Linux 和 FreeBSD。两个平台的网卡读取都不使用 CGo。Linux 用 `vishvananda/netlink`，FreeBSD 14+ 用与 `ifconfig` 相同的 netlink 路径。

## 构建

```bash
./build.sh
./build/ramddns version
```

交叉编译 FreeBSD：

```bash
GOOS=freebsd GOARCH=amd64 go build -o build/ramddns ./cmd/ramddns
```

## 配置

```bash
cp config.example.json config.json
```

配置分三块：`general`、`service`、`apply`。不用的服务商别名整段删掉。记录类型固定是 AAAA。日志打到 stdout，由 systemd 或 cron 收。

```json
{
  "general": {
    "proxy": "",
    "urls": [
      "https://ipv6.icanhazip.com",
      "https://6.ipw.cn"
    ]
  },
  "service": {
    "cf": {
      "provider": "cloudflare",
      "token": "Cloudflare API Token",
      "zone_id": "",
      "ttl": 180,
      "proxied": false,
      "use_proxy": false
    },
    "ali": {
      "provider": "aliyun",
      "access_key_id": "AccessKey ID",
      "access_key_secret": "AccessKey Secret",
      "ttl": 600,
      "use_proxy": false
    }
  },
  "apply": [
    {
      "interface": "vtnet0",
      "service": "cf",
      "domain": ["www.example.com", "home.example.com"]
    },
    {
      "interface": "vtnet0",
      "service": "ali",
      "domain": "www.example.cn"
    }
  ]
}
```

| 字段 | 含义 |
|------|------|
| `general.proxy` | 可选。DNS API 代理，支持 `http`、`https`、`socks5`、`socks5h` |
| `general.urls` | 可选。网卡获取失败时按顺序尝试的 HTTP 地址。这些请求不走代理，也没有真实的地址生命周期 |
| `service.<别名>.provider` | `cloudflare` 或 `aliyun` |
| `token` | Cloudflare API Token，需要 `Zone:DNS:Edit` |
| `access_key_id` / `access_key_secret` | 阿里云密钥，需要 `AliyunDNSFullAccess` |
| `zone_id` | 仅 Cloudflare。留空则查询后写入 `cache.zoneid.json`，不回写配置文件 |
| `ttl` | 可选。Cloudflare 缺省 180，阿里云缺省 600 |
| `proxied` | 仅 Cloudflare，是否开启橙云，默认 false |
| `use_proxy` | 为 true 时，这个服务商的 API 请求走 `general.proxy` |
| `apply[].netns` | 可选。Linux 网络命名空间的名字或 `/run/netns/` 下的绝对路径。省略则在宿主机探测。非空时 `interface` 必填。FreeBSD 不支持 |
| `apply[].interface` | 网卡名。Linux 上例如 `eth0`，FreeBSD 上例如 `vtnet0`。和 `urls` 至少写一个。设了 `netns` 时必填 |
| `apply[].service` | 指向 `service` 的别名。只有一个服务商时可以省略 |
| `apply[].domain` | FQDN：字符串，或字符串数组。`example.com` 是根域名，`www.example.com` 的主机记录是 `www` |

TTL、橙云、zone、`use_proxy` 写在 `service` 里。要换一套参数就再写一个别名。`domain` 只放名字。同一 `(netns, interface)` 出现在多条 `apply` 里时只探测一次 IPv6。同一 FQDN 可以分别写到 Cloudflare 和阿里云。

`example.com.cn` 这种多段公共后缀的根域名，和它下面的主机无法从名字本身区分开。根域名请写成只有两段的名字，或者把主机写在最左边，例如 `www.example.com.cn`。

选出地址时丢掉链路本地、ULA、环回和已弃用地址。剩下的全局单播里，取 preferred lifetime 最长的。生命周期用内核原始的 pltime/vltime，和 `ifconfig` 不加 `-L` 时一致。`0xffffffff` 视为永久。

IP 没变且距该源上次完整成功更新不足 6 小时则跳过更新，最后一行级别是 SUCCESS，`msg` 是 `Done: IPv6 is unchanged, DNS update skipped`，并带 `source`、`ip` 字段。为了让外网调试时 DNS 记录也能定期刷新，每个地址源固定每 6 小时（每天约 4 次）自动忽略缓存，强制执行一次更新，无需配置。上次完整成功更新的 UTC 时间戳保存在同目录的 `cache.refresh.json`（JSON 对象，按 source id 记录，权限 0600）。该源全部记录更新成功时才会写 `cache.lastip` 和 `cache.refresh.json`，`msg` 是 `Done: records updated`（到期强制刷新时还会先记一条 `Force refresh due, bypassing cache` 的 INFO）；有记录失败则不写任何缓存，下次运行继续重试。`--ignore` 不写缓存，也不重置刷新计时。多个源时再打一行 `Done: sources finished`。单源时 `cache.lastip` 仍是裸 IP；多个源时写成 `{"host":"...","vpn":"..."}`。`-d` 可以改目录。旧的「时间 IP」多行缓存仍能读出最后一条。

## 运行

```bash
./build/ramddns run -c config.json
./build/ramddns run -c /etc/ramddns/config.json -d /etc/ramddns
```

| 参数 | 简写 | 默认 | 说明 |
|------|------|------|------|
| `--config` | `-c` | 无 | 配置文件 |
| `--dir` | `-d` | 配置文件所在目录 | 缓存目录 |
| `--ignore` | `-i` | false | 忽略缓存，强制更新，并且不写缓存 |
| `--timeout` | `-t` | 300 | 超时（秒） |
| `--netns` | 无 | 配置文件里的 `netns` | 只有一个地址源时覆盖配置；多个地址源时只跑这个 netns |
| `--source` | 无 | 全部源 | 只跑这个地址源。宿主机源是 `host` |

`version` 打印版本。

## netns

程序在宿主机里更新 DNS。网卡地址和 HTTP 回显只在指定的 netns 里取。服务商 API 仍走宿主机网络。

`setns` 只作用于调用它的线程。ramddns 会重新执行自己，子进程进入 netns 后再读网卡、再访问 `urls`。探测失败不会改用宿主机的地址，否则会把宿主机 IP 写进域名。

子进程在发 HTTP 之前，会在自己的挂载命名空间里把 `/etc/netns/<name>/resolv.conf` 或 `/usr/local/etc/resolv.conf` 绑定到 `/etc/resolv.conf`。名字写成绝对路径时，`<name>` 取路径的最后一段。`unshare` 同样只作用于当前线程，所以 HTTP 客户端还会直接向这份文件里的 nameserver 发起查询，而不是宿主机的 `127.0.0.53`。

需要 root，或者 `CAP_SYS_ADMIN`。不要给二进制加 setuid。

| 退出码 | 含义 |
|--------|------|
| 0 | 成功 |
| 10 | netns 不存在，或名字不合法 |
| 11 | 没有权限进入 netns |
| 12 | netns 里没有可用的全局 IPv6，HTTP 兜底也失败 |
| 13 | 网卡不存在，HTTP 兜底也失败 |
| 14 | 子进程输出无法解析，或子进程被超时杀掉 |

这些失败都不写 `cache.lastip` 和 `cache.refresh.json`，也不更新 DNS。

```bash
./build/ramddns run -c /etc/ramddns/vpn.json --netns vpn
```

`/etc/ramddns/vpn.json` 里写一条 `apply`，带 `"netns": "vpn"` 和 `"interface": "vpn-mv"` 即可。命令行的 `--netns` 在单源文件里覆盖配置。

一份配置同时更新宿主机和 vpn 时写两条 `apply`。某个地址源失败只跳过它的记录，其它源继续。

### systemd（netns）

`/etc/systemd/system/ramddns-vpn.service`：

```ini
[Unit]
Description=ramddns for vpn netns
After=vpn.target
Wants=vpn.target

[Service]
Type=oneshot
User=root
ExecStart=/usr/local/bin/ramddns run -c /etc/ramddns/vpn.json --netns vpn

[Install]
WantedBy=multi-user.target
```

`/etc/systemd/system/ramddns-vpn.timer`：

```ini
[Unit]
Description=Run ramddns in the vpn netns
Requires=ramddns-vpn.service

[Timer]
OnBootSec=2min
OnUnitActiveSec=5min
Persistent=true
Unit=ramddns-vpn.service

[Install]
WantedBy=timers.target
```

## systemd

`/etc/systemd/system/ramddns.service`：

```ini
[Unit]
Description=ramddns DDNS Client
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
ExecStart=/usr/local/bin/ramddns run -c /etc/ramddns/config.json -d /etc/ramddns

[Install]
WantedBy=multi-user.target
```

`/etc/systemd/system/ramddns.timer`：

```ini
[Unit]
Description=Run ramddns every 10 minutes
Requires=ramddns.service

[Timer]
OnBootSec=5min
OnUnitActiveSec=10min
Unit=ramddns.service

[Install]
WantedBy=timers.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now ramddns.timer
```

日志在 stdout。systemd 下用 `journalctl -u ramddns.service` 查看。

## 许可

BSD-3-Clause。见 [LICENSE](LICENSE)。

依赖：[Cobra](https://github.com/spf13/cobra)、[netlink](https://github.com/vishvananda/netlink)、[netns](https://github.com/vishvananda/netns)。
