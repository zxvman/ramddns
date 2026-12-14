# 构建

```bash
./build.sh
./build/ramddns version
```

交叉编译 FreeBSD：

```bash
GOOS=freebsd GOARCH=amd64 go build -o build/ramddns ./cmd/ramddns
```

[返回文档目录](catalog.md)
