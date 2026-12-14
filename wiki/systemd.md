# systemd 部署

不使用 systemd 时可参考 [cron 定时运行](cron.md)。

## 宿主机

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

## vpn namespace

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

日志在 stdout。systemd 下用 `journalctl -u ramddns.service` 查看。

[返回文档目录](catalog.md)
