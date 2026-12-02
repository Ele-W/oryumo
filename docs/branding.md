# nexio 命名与配置迁移

## 程序和模块

| 用途 | 当前名称 |
| --- | --- |
| 项目与仓库 | `nexio` / `https://github.com/Ele-W/nexio` |
| 根 Go 模块 | `github.com/Ele-W/nexio` |
| V2 Go 模块 | `github.com/Ele-W/nexio/v2` |
| 传统服务端与客户端 | `nexio` / `nexio-client` |
| V2 管理面、后台、桌面窗口 | `nexio-v2` / `nexio-agent` / `nexio-desktop` |
| 传统配置 | `conf/nexio.conf` / `conf/nexio-client.conf` |
| 桌面独立数据目录 | 当前用户应用数据目录下的 `NexioConnect` |

## 现有安装

更名不会自动重命名现有系统服务或搬移用户数据。升级前停止对应的旧版进程并备份配置及数据库，再按新名称安装系统服务；仅更换可执行文件不能替代系统服务注册。

传统版本的安装目录为 Windows 的 `C:\Program Files\nexio` 或其他系统的 `/etc/nexio`；日志为 `nexio.log` 和 `nexio-client.log`。将已有配置复制到新的配置文件名，再核对目录、启动命令与权限。

V2 默认数据库为 `data/nexio-v2.db`；继续使用已有数据库时，显式传入 `-db` 和原数据库完整路径。数据库内容与 schema 不因更名自动修改。复制 SQLite 数据目录前应正常停止服务并保留 WAL 等关联文件。Agent 凭据文件格式保持不变，可用 `-credentials` 指定原有凭据文件。

桌面数据目录必须以 `NexioConnect` 开头。Windows 设备凭据通过当前系统用户的 DPAPI 加密，迁移须保留同一系统用户，并在关闭窗口和后台后复制完整数据目录。

## 接口与环境变量

V2 会话 Cookie 为 `nexio_v2_session`、`nexio_v2_csrf`，账户校验请求头为 `X-NEXIO-Account`。更名后浏览器需要重新登录；自建客户端须同步更新 Cookie 和请求头。

- `NEXIO_INITIAL_PASSWORD`：自动化创建初始账户时传入密码。
- `NEXIO_ENROLLMENT_CODE`：Agent 的一次性登记码。
- `NEXIO_CLIENT_SERVER_ADDR`、`NEXIO_CLIENT_SERVER_VKEY`：传统客户端环境配置。
- `NEXIO_V2_BINARY`、`NEXIO_WEB_BROWSER`、`NEXIO_PROTOTYPE_BROWSER`：验证脚本的程序或浏览器路径。
- `NEXIO_DESKTOP_AGENT_TEST_BINARY`：桌面集成测试使用的独立后台程序路径。

连接复用包已迁入 `lib/mux`。其协议实现保持原有行为，新增回环测试验证内部包两端的建连、分帧与数据往返；该验证不代表外部设备或第三方版本的兼容性验收。

## 发行边界

发行脚本和 Docker 构建使用当前程序名；自动更新仅从当前 GitHub 仓库读取版本和下载文件。尚未发布的版本或镜像不会因为文档更名而自动存在。群晖专用安装器依赖外部项目，当前仓库不再提供该外部打包任务。
