# 安装与构建

## 从源码构建传统版本

```sh
git clone https://github.com/Ele-W/oryumo.git
cd oryumo
go build -o oryumo ./cmd/oryumo
go build -o oryumo-client ./cmd/oryumo-client
```

Windows 输出文件名增加 `.exe`。配置文件及 `web` 目录须放在程序可读取的位置。V2 的工具链、Web 和桌面构建步骤见 [V2 启动说明](../v2/README.md)。

## 发行包

已发布版本可在 [GitHub Releases](https://github.com/Ele-W/oryumo/releases) 查看。服务端、客户端与 SDK 分开打包；仓库尚未发布版本时请从源码构建。

## Docker 本地构建

```sh
docker build -f Dockerfile.oryumo -t oryumo:local .
docker build -f Dockerfile.oryumo-client -t oryumo-client:local .
```

运行时按自己的配置挂载 `/conf` 并开放所需端口。自动发布镜像需要仓库维护者配置对应的 Docker Hub 凭据。
