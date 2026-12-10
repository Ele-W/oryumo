#!/usr/bin/env python3
"""Turn an existing Oryumo desktop release ZIP into a native installer."""

import argparse
import codecs
import hashlib
import json
import os
import platform
import plistlib
import re
import shutil
import stat
import subprocess
import tempfile
import threading
import time
import zipfile
from pathlib import Path, PurePosixPath

ROOT = Path(__file__).resolve().parents[3]
SCRIPTS = Path(__file__).resolve().parent
DIST = ROOT / "v2" / "bin" / "desktop-native"
APP_NAME = "Oryumo Connect"
APP_BUNDLE = f"{APP_NAME}.app"
WINDOWS_FILES = {"oryumo-connect.exe", "oryumo-agent.exe", "desktop-release.json", "COPYING"}
VERSION = r"(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})"
MAX_ZIP_BYTES = 150 << 20


def run(*args, **kwargs):
    return subprocess.run(args, check=True, **kwargs)


def sha256(path):
    digest = hashlib.sha256()
    with path.open("rb") as file:
        for chunk in iter(lambda: file.read(1 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest()


def platform_assets():
    system, machine = platform.system(), platform.machine().lower()
    if system == "Darwin" and machine in {"arm64", "aarch64", "x86_64"}:
        # 磁盘映像和更新包使用相同架构，避免 Intel 和 Apple 芯片混装。
        arch = "x86_64" if machine == "x86_64" else "aarch64"
        return f"OryumoConnect-macos-{arch}.zip", f"OryumoConnect-macos-{arch}.dmg"
    if system == "Windows" and machine in {"amd64", "x86_64"}:
        return "OryumoConnect-windows-x86_64.zip", "OryumoConnect-windows-x86_64-setup.exe"
    raise ValueError("Use a macOS Apple Silicon or Windows x64 build host.")


def download_release(tag, archive, repository):
    if not re.fullmatch(f"desktop-v{VERSION}", tag):
        raise ValueError("Expected a desktop-vX.Y.Z tag.")
    release = json.loads(run(
        "gh", "api", f"repos/{repository}/releases/tags/{tag}", capture_output=True
    ).stdout)
    if release.get("tag_name") != tag or release.get("draft"):
        raise ValueError("Expected an existing published desktop release.")
    candidates = [item for item in release["assets"] if item["name"] == archive.name]
    if len(candidates) != 1:
        raise ValueError(f"Release does not contain {archive.name}.")
    asset = candidates[0]
    if asset.get("state") != "uploaded" or not 0 < asset.get("size", 0) <= MAX_ZIP_BYTES:
        raise ValueError("Published desktop archive is incomplete or too large.")
    run("gh", "release", "download", "--repo", repository, "--pattern", archive.name,
        "--dir", archive.parent, tag)
    if archive.stat().st_size != asset["size"] or f"sha256:{sha256(archive)}" != asset.get("digest"):
        raise ValueError("Published archive failed its SHA-256 check.")
    return tag.removeprefix("desktop-v")


def inspect_archive(archive, mac, expected_version):
    if archive.stat().st_size > MAX_ZIP_BYTES:
        raise ValueError("Desktop archive is too large.")
    with zipfile.ZipFile(archive) as zip_file:
        members = zip_file.infolist()
        if len(members) > 512 or sum(item.file_size for item in members) > 2 * MAX_ZIP_BYTES:
            raise ValueError("Expanded desktop archive is too large.")
        names = set()
        for item in members:
            name = item.filename.removesuffix("/")
            components = name.split("/")
            kind = stat.S_IFMT(item.external_attr >> 16)
            if (
                any(component in {"", ".", ".."} for component in components)
                or "\\" in name or ":" in name or name.casefold() in names
                or kind not in {0, stat.S_IFREG, stat.S_IFDIR}
            ):
                raise ValueError(f"Unsafe archive entry {name!r}.")
            if mac:
                if PurePosixPath(name).parts[0] != APP_BUNDLE:
                    raise ValueError(f"Unexpected macOS archive entry {name!r}.")
            elif name not in WINDOWS_FILES or item.is_dir():
                raise ValueError(f"Unexpected Windows archive entry {name!r}.")
            names.add(name.casefold())
        manifest = "desktop-release.json"
        if mac:
            manifest = f"{APP_BUNDLE}/Contents/Resources/{manifest}"
        elif names != {name.casefold() for name in WINDOWS_FILES}:
            raise ValueError("Windows archive is missing required files.")
        if zip_file.getinfo(manifest).file_size > 4096:
            raise ValueError("Desktop manifest is too large.")
        data = json.loads(zip_file.read(manifest))
    version = data.get("version")
    if (
        not isinstance(version, str) or not re.fullmatch(VERSION, version)
        or data.get("format") != 1 or data.get("platform") != archive.name
        or (expected_version and version != expected_version)
    ):
        raise ValueError("Desktop manifest does not match this platform or release.")
    return data


def verify_mac_bundle(bundle, version):
    contents = bundle / "Contents"
    metadata = plistlib.loads((contents / "Info.plist").read_bytes())
    if metadata.get("CFBundleIdentifier") != "com.oryumo.connect" or metadata.get("CFBundleShortVersionString") != version:
        raise ValueError("macOS app does not match the desktop release.")
    for executable in ("oryumo-connect", "oryumo-agent"):
        path = contents / "MacOS" / executable
        architectures = run("lipo", "-archs", path, capture_output=True, text=True).stdout.strip()
        if architectures != platform.machine().lower() or not os.access(path, os.X_OK):
            raise ValueError(f"Invalid macOS executable {executable}.")
    run("codesign", "--verify", "--deep", "--strict", bundle)


def build_macos(archive, work, output, manifest):
    payload = work / "volume"
    payload.mkdir()
    run("ditto", "-x", "-k", archive, payload)
    verify_mac_bundle(payload / APP_BUNDLE, manifest["version"])
    (payload / "Applications").symlink_to("/Applications")
    run("hdiutil", "create", "-srcfolder", payload, "-volname",
        f"{APP_NAME} {manifest['version']}", "-format", "UDZO", output)
    run("hdiutil", "verify", output)
    mount = work / "mounted"
    mount.mkdir()
    run("hdiutil", "attach", "-readonly", "-nobrowse", "-mountpoint", mount, output)
    try:
        verify_mac_bundle(mount / APP_BUNDLE, manifest["version"])
        if (mount / "Applications").readlink() != Path("/Applications"):
            raise ValueError("Disk image is missing its Applications shortcut.")
    finally:
        run("hdiutil", "detach", mount)


def inno_compiler():
    in_path = shutil.which("ISCC.exe")
    if in_path:
        return Path(in_path)
    for variable in ("ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"):
        root = os.environ.get(variable)
        if root:
            for directory in ("Inno Setup 6", "Programs/Inno Setup 6"):
                candidate = Path(root) / directory / "ISCC.exe"
                if candidate.is_file():
                    return candidate
    raise FileNotFoundError("Inno Setup 6 is required to build the Windows installer.")


def check_locked_upgrade(setup, installed, switches, language, payload):
    """在临时安装中锁住第二个文件，验证安装器在写入第一个文件前就停止，释放后可原地重试。"""
    client = installed / "oryumo-connect.exe"
    agent = installed / "oryumo-agent.exe"
    # 只改验收副本，通过不同的摘要判断安装器是否已提前覆盖客户端。
    with client.open("ab") as executable:
        executable.write(b"Oryumo installer regression test")
    before = {name: sha256(installed / name) for name in WINDOWS_FILES}
    arguments = [setup, "/SP-", *switches, "/NOICONS", f"/LANG={language}", f"/DIR={installed}"]
    # Windows 的普通文件读取句柄不共享删除权限，与仍被占用的后台文件有相同的替换限制。
    with agent.open("rb"):
        blocked = subprocess.run(arguments, timeout=90)
    if blocked.returncode != 7 or any(sha256(installed / name) != value for name, value in before.items()):
        raise ValueError("后台文件被占用时，安装器应在复制任何文件之前停止。")
    # 模拟进程已退出但扫描句柄尚未释放，安装器应等待短暂占用结束后自行继续。
    held = agent.open("rb")
    release = threading.Timer(4, held.close)
    release.start()
    try:
        run(*arguments, timeout=90)
    finally:
        release.cancel()
        release.join()
        held.close()
    if any(sha256(installed / name) != sha256(payload / name) for name in WINDOWS_FILES):
        raise ValueError("解除占用后，重试安装没有完整替换程序文件。")


def wait_windows_agent(executable, state, process):
    """通过真实桥接的存在性查询确认隔离后台已就绪，不接触用户现有的数据目录。"""
    deadline = time.monotonic() + 10
    while time.monotonic() < deadline:
        if process.poll() is not None:
            raise ValueError("安装器回归验收使用的隔离后台提前退出。")
        boot = run(executable, "-desktop-bridge", "-state-dir", state,
                   input='{"operation":"boot"}\n', text=True, encoding="utf-8",
                   capture_output=True, timeout=15,
                   creationflags=subprocess.CREATE_NO_WINDOW)
        if json.loads(boot.stdout).get("value", {}).get("background_available"):
            return
        time.sleep(0.05)
    raise ValueError("安装器回归验收使用的隔离后台未就绪。")


def check_running_upgrade(setup, installed, switches, language, payload, work):
    """验证自动结束目标目录进程、禁止结束参数、其他安装隔离及配置保留。"""
    agent = installed / "oryumo-agent.exe"
    client = installed / "oryumo-connect.exe"
    other = work / "other-install"
    other.mkdir()
    shutil.copy2(agent, other / agent.name)
    # 用同一个无窗口后台模拟残留客户端，覆盖任务管理器里看不到窗口的客户端进程。
    shutil.copy2(agent, client)
    specifications = [(agent, "target-one"), (agent, "target-two"),
                      (client, "target-client"), (other / agent.name, "other-install")]
    processes = []
    markers = []
    try:
        for executable, name in specifications:
            state = work / f"OryumoConnect-{name}"
            process = subprocess.Popen(
                [executable, "-desktop-service", "-desktop-paused", "-state-dir", state],
                stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                creationflags=subprocess.CREATE_NO_WINDOW)
            processes.append(process)
            wait_windows_agent(executable, state, process)
            # 哨兵文件模拟用户配置，自动停止不能变成重置或清理用户数据。
            marker = state / "installer-keep.txt"
            marker.write_text(name, encoding="utf-8")
            markers.append((marker, name))
        before = {name: sha256(installed / name) for name in WINDOWS_FILES}
        arguments = [setup, "/SP-", *switches, "/NOICONS", f"/LANG={language}", f"/DIR={installed}"]
        blocked = subprocess.run([*arguments, "/NOCLOSEAPPLICATIONS"], timeout=90)
        if (blocked.returncode != 7 or any(process.poll() is not None for process in processes)
                or any(sha256(installed / name) != value for name, value in before.items())):
            raise ValueError("禁止关闭应用时，安装器应保留所有进程和原始文件。")
        run(*arguments, f"/LOG={work / 'running-upgrade.log'}", timeout=90)
        for process in processes[:-1]:
            process.wait(timeout=5)
        if processes[-1].poll() is not None:
            raise ValueError("覆盖安装误停了其他目录中的同名 Agent。")
        wait_windows_agent(specifications[-1][0], work / "OryumoConnect-other-install", processes[-1])
        if any(sha256(installed / name) != sha256(payload / name) for name in WINDOWS_FILES):
            raise ValueError("自动停止对应进程后，安装器没有完整替换所有程序文件。")
        if any(marker.read_text(encoding="utf-8") != value for marker, value in markers):
            raise ValueError("覆盖安装修改了隔离数据目录中的用户文件。")
    finally:
        # 仅回收本函数直接创建的进程，不按名称查杀，也不访问已有安装。
        for process in processes:
            if process.poll() is None:
                process.kill()
            process.wait(timeout=10)
    print("自动停止目标进程、禁止关闭参数、其他安装隔离及用户配置保留验证通过。")


def smoke_windows(setup, payload, work, version, language):
    """在独立目录验证指定语言、安装载荷和卸载后的用户文件。"""
    installed = work / "installed"
    settings = work / "setup.inf"
    switches = ["/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART"]
    run(setup, "/SP-", *switches, "/NOICONS", f"/DIR={installed}",
        f"/LANG={language}", f"/SAVEINF={settings}", timeout=90)
    uninstaller = installed / "unins000.exe"
    try:
        # 从安装器实际保存的选择检查语言，避免指定语言缺失时英文回退掩盖错误。
        raw_settings = settings.read_bytes()
        encoding = "utf-16" if raw_settings.startswith((codecs.BOM_UTF16_LE, codecs.BOM_UTF16_BE)) else "mbcs"
        if f"Lang={language}" not in raw_settings.decode(encoding).splitlines():
            raise ValueError(f"安装向导没有使用指定语言 {language}。")
        for name in WINDOWS_FILES:
            if sha256(installed / name) != sha256(payload / name):
                raise ValueError(f"Installer did not preserve {name}.")
        state = work / "OryumoConnect-installer-test"
        boot = run(installed / "oryumo-agent.exe", "-desktop-bridge", "-state-dir", state,
                   input='{"operation":"boot"}\n', text=True, encoding="utf-8",
                   capture_output=True, timeout=20)
        if json.loads(boot.stdout)["value"]["version"] != version:
            raise ValueError("Installed Agent did not report the expected version.")
        (installed / "user.txt").write_text("keep", encoding="utf-8")
        if language == "chinesesimplified":
            # 占用处理与语言无关，用中文安装流程覆盖一次即可。
            check_locked_upgrade(setup, installed, switches, language, payload)
            check_running_upgrade(setup, installed, switches, language, payload, work)
    finally:
        run(uninstaller, *switches, timeout=90)
    deadline = time.monotonic() + 10
    while uninstaller.exists() and time.monotonic() < deadline:
        time.sleep(0.1)
    if uninstaller.exists() or any((installed / name).exists() for name in WINDOWS_FILES):
        raise ValueError("Uninstaller left installed program files.")
    if (installed / "user.txt").read_text(encoding="utf-8") != "keep":
        raise ValueError("Uninstaller removed a user file.")
    print(f"Windows 安装、Agent 启动及卸载验证通过（{language}）。")


def build_windows(archive, work, output, manifest, test_install):
    payload = work / "payload"
    payload.mkdir()
    with zipfile.ZipFile(archive) as zip_file:
        zip_file.extractall(payload)
    run(inno_compiler(), f"/DVersion={manifest['version']}", f"/DPayloadDir={payload}",
        f"/DAppIcon={ROOT / 'packages/branding/assets/oryumo.ico'}",
        f"/DOutputDir={output.parent}", f"/DOutputName={output.stem}",
        SCRIPTS / "OryumoConnect.iss")
    if test_install:
        # 两种语言使用同一个正式安装包，分别验证，保留文件的检查互不干扰。
        for language in ("english", "chinesesimplified"):
            language_work = work / language
            language_work.mkdir()
            smoke_windows(output, payload, language_work, manifest["version"], language)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument("--zip", type=Path, help="Use a previously built desktop archive.")
    source.add_argument("--release-tag", help="Use the checked ZIP from an existing GitHub release.")
    parser.add_argument("--output-dir", type=Path, default=DIST)
    parser.add_argument("--test-install", action="store_true", help="Exercise install and uninstall on a Windows CI runner.")
    args = parser.parse_args()

    archive_name, installer_name = platform_assets()
    mac = installer_name.endswith(".dmg")
    if args.test_install and (mac or os.environ.get("GITHUB_ACTIONS") != "true"):
        parser.error("--test-install is reserved for disposable Windows GitHub Actions runners.")
    destination = args.output_dir.resolve()
    destination.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="installer-", dir=destination) as tmp:
        work = Path(tmp)
        version = None
        if args.release_tag:
            archive = work / archive_name
            version = download_release(args.release_tag, archive, os.environ.get("GITHUB_REPOSITORY", "Ele-W/oryumo"))
        else:
            archive = args.zip.resolve()
            if archive.name != archive_name:
                parser.error(f"Expected {archive_name} on this platform.")
        metadata = inspect_archive(archive, mac, version)
        result = work / installer_name
        if mac:
            build_macos(archive, work, result, metadata)
        else:
            build_windows(archive, work, result, metadata, args.test_install)
        result.replace(destination / installer_name)
    print(destination / installer_name)


if __name__ == "__main__":
    main()
