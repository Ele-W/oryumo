#!/usr/bin/env python3
"""在当前系统构建可独立分发并用于在线更新的客户端。"""

import json
import os
import platform
import plistlib
import shutil
import subprocess
import tempfile
from pathlib import Path

APP = Path(__file__).resolve().parents[1]
ROOT = APP.parents[1]
V2 = ROOT / "v2"
OUTPUT = V2 / "bin" / "desktop-native"
APP_NAME = "Oryumo Connect"
DESKTOP_VERSION_SYMBOL = "github.com/Ele-W/oryumo/v2/internal/desktopupdate.Version"


def run(*args, cwd=None, env=None):
    subprocess.run(args, cwd=cwd, env=env, check=True)


def make_icon(destination):
    source = ROOT / "packages" / "branding" / "assets" / "oryumo-mark.png"
    iconset = destination.parent / "Oryumo.iconset"
    iconset.mkdir()
    for size in (16, 32, 128, 256):
        for scale, suffix in ((1, ""), (2, "@2x")):
            pixels = str(size * scale)
            run("sips", "-z", pixels, pixels, source,
                "--out", iconset / f"icon_{size}x{size}{suffix}.png")
    shutil.copyfile(source, iconset / "icon_512x512.png")
    run("iconutil", "-c", "icns", iconset, "-o", destination)
    shutil.rmtree(iconset)


def make_manifest(path, version, platform_asset):
    path.write_text(json.dumps({"version": version, "platform": platform_asset, "format": 1}),
                    encoding="utf-8")


def write_licenses(destination):
    """客户端同时分发产品和内嵌 Lucide 图标的许可文本。"""
    license_files = [ROOT / "COPYING", ROOT / "docs/design/oryumo-v2/vendor/LICENSE.lucide"]
    destination.write_bytes(b"\n\n".join(path.read_bytes() for path in license_files))


def build_agent(destination, version, env):
    run("go", "build", "-trimpath", f"-ldflags=-s -w -X {DESKTOP_VERSION_SYMBOL}={version}",
        "-o", destination, "./cmd/oryumo-agent", cwd=V2, env=env)


def mac_bundle(stage, client, env, version, platform_asset):
    bundle = stage / f"{APP_NAME}.app"
    contents = bundle / "Contents"
    executables = contents / "MacOS"
    resources = contents / "Resources"
    executables.mkdir(parents=True)
    resources.mkdir()
    shutil.copy2(client, executables / client.name)
    agent = executables / "oryumo-agent"
    build_agent(agent, version, {**env, "CGO_ENABLED": "1"})
    metadata = {
        "CFBundleDevelopmentRegion": "zh_CN",
        "CFBundleDisplayName": APP_NAME,
        "CFBundleExecutable": client.name,
        "CFBundleIconFile": "Oryumo.icns",
        "CFBundleIdentifier": "com.oryumo.connect",
        "CFBundleInfoDictionaryVersion": "6.0",
        "CFBundleName": APP_NAME,
        "CFBundlePackageType": "APPL",
        "CFBundleShortVersionString": version,
        "CFBundleVersion": version,
        "NSHighResolutionCapable": True,
    }
    with (contents / "Info.plist").open("wb") as info:
        plistlib.dump(metadata, info)
    make_icon(resources / "Oryumo.icns")
    make_manifest(resources / "desktop-release.json", version, platform_asset)
    write_licenses(resources / "COPYING")
    run("codesign", "--force", "--sign", "-", "--identifier", "com.oryumo.connect.agent", agent)
    run("codesign", "--force", "--sign", "-", bundle)
    run("codesign", "--verify", "--deep", "--strict", bundle)
    return bundle


def portable_bundle(stage, client, env, version, platform_asset):
    """Windows 和 Linux 共享平铺目录，更新程序只替换清单中的发行文件。"""
    suffix = client.suffix
    shutil.copy2(client, stage / client.name)
    write_licenses(stage / "COPYING")
    make_manifest(stage / "desktop-release.json", version, platform_asset)
    build_agent(stage / ("oryumo-agent" + suffix), version, {**env, "CGO_ENABLED": "0"})
    # 发布前检查实际 PE 依赖，确保普通 Windows 用户无需另装 C++ 运行库。
    if suffix == ".exe":
        run("go", "run", APP / "scripts" / "verify_windows.go", stage / "oryumo-connect.exe", stage / "oryumo-agent.exe", env=env)
    return stage


def main():
    system = platform.system()
    if system not in {"Darwin", "Windows", "Linux"}:
        raise SystemExit("请在 Windows、macOS 或 Linux 上运行。")
    env = os.environ.copy()
    # Let the selected Go executable locate its matching standard library.
    env.pop("GOROOT", None)
    package = json.loads(subprocess.check_output(
        ["cargo", "metadata", "--no-deps", "--format-version", "1"], cwd=APP
    ))
    version = package["packages"][0]["version"]
    release_tag = env.get("GITHUB_REF_NAME", "")
    if env.get("GITHUB_REF_TYPE") == "tag" and release_tag != f"desktop-v{version}":
        raise SystemExit(f"Expected desktop-v{version}, got {release_tag}.")
    # Build the host package even if the user's cargo config defaults to another target.
    target = next(line.split()[1] for line in subprocess.check_output(
        ["rustc", "-vV"], text=True
    ).splitlines() if line.startswith("host: "))
    # Windows 静态链接 C 运行库，保持 ZIP 和当前用户级安装器可独立运行。
    if system == "Windows":
        if "CARGO_ENCODED_RUSTFLAGS" in env:
            env["CARGO_ENCODED_RUSTFLAGS"] += "\x1f-C\x1ftarget-feature=+crt-static"
        else:
            env["RUSTFLAGS"] = (env.get("RUSTFLAGS", "") + " -C target-feature=+crt-static").strip()
    run("cargo", "build", "--release", "--locked", "--target", target, cwd=APP, env=env)
    suffix = ".exe" if system == "Windows" else ""
    client = Path(package["target_directory"]) / target / "release" / ("oryumo-connect" + suffix)
    arch = target.split("-")[0]
    platform_asset = f"OryumoConnect-{'macos' if system == 'Darwin' else system.lower()}-{arch}.zip"
    output = OUTPUT / platform_asset
    env["GOARCH"] = {"x86_64": "amd64", "aarch64": "arm64"}[arch]
    env["GOOS"] = system.lower()
    OUTPUT.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=OUTPUT) as tmp:
        stage = Path(tmp)
        if system == "Darwin":
            bundle = mac_bundle(stage, client, env, version, platform_asset)
            archive = Path(shutil.make_archive(str(stage / "package"), "zip", stage, bundle.name))
        else:
            payload = stage / APP_NAME
            payload.mkdir()
            portable_bundle(payload, client, env, version, platform_asset)
            archive = Path(shutil.make_archive(str(stage / "package"), "zip", payload))
        archive.replace(output)
    print(output)


if __name__ == "__main__":
    main()
