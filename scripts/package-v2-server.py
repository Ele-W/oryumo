#!/usr/bin/env python3
"""构建配套服务端包，只收集程序、已构建网页和公开说明，不读取运行数据或证书。"""

import argparse
import json
import os
import shutil
import subprocess
import tarfile
import tempfile
import tomllib
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
V2 = ROOT / "v2"


def linux_permissions(member: tarfile.TarInfo) -> tarfile.TarInfo:
    """显式写入 Linux 权限，Windows 交叉打包也能解压后直接执行服务端。"""
    member.mode = 0o755 if member.name == "oryumo-v2" else 0o644
    return member


def package(target: str, output: Path) -> Path:
    """在明确的输出目录内创建临时发布目录，并按固定白名单生成单个平台的压缩包。"""
    output = output.resolve()
    output.mkdir(parents=True, exist_ok=True)
    version = tomllib.loads((ROOT / "apps/desktop-native/Cargo.toml").read_text(encoding="utf-8"))["package"]["version"]
    web = (ROOT / "apps/web/dist").resolve()
    if not (web / "index.html").is_file():
        raise SystemExit("请先在 apps/web 执行 npm ci 和 npm run build")
    extension = ".zip" if target == "windows" else ".tar.gz"
    archive = output / f"OryumoServer-{target}-x86_64{extension}"
    # 临时目录固定创建在已经解析的输出目录中，清理范围由临时目录对象自身管理。
    with tempfile.TemporaryDirectory(prefix="oryumo-server-", dir=output) as temporary:
        payload = Path(temporary)
        binary = payload / ("oryumo-v2.exe" if target == "windows" else "oryumo-v2")
        environment = {**os.environ, "GOOS": target, "GOARCH": "amd64", "CGO_ENABLED": "0"}
        environment.pop("GOROOT", None)
        subprocess.run(["go", "build", "-trimpath", "-ldflags=-s -w", "-o", str(binary), "./cmd/oryumo-v2"], cwd=V2, env=environment, check=True)
        # 网页只能来自编译目录本身，拒绝通过符号链接把工作区其他内容带入发布包。
        for source in web.rglob("*"):
            if source.is_symlink() or web not in source.resolve().parents:
                raise SystemExit("网页编译目录存在越界链接，打包已停止")
            if source.is_file():
                destination = payload / "web" / source.relative_to(web)
                destination.parent.mkdir(parents=True, exist_ok=True)
                shutil.copy2(source, destination)
        shutil.copy2(ROOT / "COPYING", payload / "COPYING")
        (payload / "server-release.json").write_text(json.dumps({"version": version, "platform": target, "arch": "amd64"}, ensure_ascii=False, indent=2), encoding="utf-8")
        command = r".\oryumo-v2.exe" if target == "windows" else "./oryumo-v2"
        readme = f"""Oryumo 配套服务端 {version}

在解压目录打开终端，首次创建账户：
{command} -create-user admin -db data/oryumo-v2.db
按提示输入至少 8 个字符的密码，无默认账户密码。
{command} -init-admin admin -db data/oryumo-v2.db
已有账号直接执行第二条即可保留其密码与资源。管理员登录 Web「用户管理」开通客户端用户。

同机验证：
{command} -listen 127.0.0.1:8090 -origin http://127.0.0.1:8090 -agent-listen 127.0.0.1:8025 -web-dir web
浏览器登录管理页面创建设备，点击“导出客户端配置”。
在客户端点击“导入配置并连接”，选择文件即可自动接入，无需手填地址或密钥。
配置有效期 10 分钟，只能使用一次；过期后在服务端重新生成并导出。

远程使用：
网页只用 HTTP 时：已有桌面 HTTPS 主入口的部署指定 -web-http-only、-web-http-listen 与 -web-http-origin。网页登录、改密和用户管理均使用该 HTTP 来源，桌面与 Agent 加密通道沿用原地址。
非回环 Agent 通道须配置 -agent-cert 与 -agent-key，客户端继续验证 TLS 证书。
HTTPS 可由反向代理提供，或者通过 -web-cert 和 -web-key 启用独立 HTTPS 管理入口。
公开 Agent 域名或映射端口与默认推导不同，通过 -agent-public-address 主机:端口 指定。
自签名证书会自动随配置导出；私有 CA 通过 -client-ca 公开根证书.pem 随附，禁止提供私钥。
HTTP 不加密管理和设备登记请求，客户端仍验证 Agent TLS 证书。
隧道工作台和诊断需要客户端与服务端同步升级。

运行数据库、证书私钥和设备凭据均不包含在本压缩包中。
替换正在运行的服务前请保留原程序与完整数据备份，沿用原监听、来源和证书配置。
"""
        (payload / "使用说明.txt").write_text(readme, encoding="utf-8")
        files = sorted(path for path in payload.rglob("*") if path.is_file())
        if target == "windows":
            with zipfile.ZipFile(archive, "w", zipfile.ZIP_DEFLATED) as container:
                for source in files:
                    container.write(source, source.relative_to(payload).as_posix())
        else:
            with tarfile.open(archive, "w:gz") as container:
                for source in files:
                    container.add(source, arcname=source.relative_to(payload).as_posix(), recursive=False, filter=linux_permissions)
    return archive


def main() -> None:
    """命令行只接受明确的平台枚举，防止把任意构建参数当作服务端发布配置。"""
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--target", choices=["windows", "linux"], required=True)
    parser.add_argument("--output", type=Path, default=V2 / "bin" / "server-release")
    arguments = parser.parse_args()
    print(package(arguments.target, arguments.output))


if __name__ == "__main__":
    main()
