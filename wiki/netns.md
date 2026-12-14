# 网络命名空间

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

systemd 部署示例见 [systemd 部署](systemd.md)。

[返回文档目录](catalog.md)
