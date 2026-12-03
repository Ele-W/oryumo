#!/usr/bin/env python3
"""从实际发行包验证窗口启动、版本、自启登记以及独立 Agent 的双服务器连接。"""
import json
import platform
import subprocess
import sys
import tempfile
import time
from pathlib import Path
import os

ROOT = Path(__file__).resolve().parents[3]


def verify_login(agent, state):
    """在本次测试目录对应的自启项中写入并回读两种模式，结束时移除该项。"""
    with subprocess.Popen([agent, "-desktop-bridge", "-state-dir", state], stdin=subprocess.PIPE,
                          stdout=subprocess.PIPE, text=True, encoding="utf-8") as bridge:
        def call(operation, **fields):
            bridge.stdin.write(json.dumps({"operation": operation, **fields}) + "\n")
            bridge.stdin.flush()
            reply = json.loads(bridge.stdout.readline())
            if reply.get("error"):
                raise RuntimeError(reply["error"])
            return reply["value"]

        try:
            version = call("boot")["version"]
            for mode in ("background", "window"):
                call("save_startup", enabled=True, mode=mode)
                saved = call("startup")
                assert saved["enabled"] and saved["mode"] == mode and not saved.get("needs_update")
            return version
        finally:
            try:
                call("save_startup", enabled=False, mode="background")
            finally:
                bridge.stdin.close()


def main():
    """保留 ZIP 内的执行权限，启动真实窗口并检查后台就绪后写入的版本号。"""
    archive = Path(sys.argv[1]).resolve()
    with tempfile.TemporaryDirectory(prefix="oryumo-verify-") as directory:
        base = Path(directory)
        subprocess.run(["unzip", "-q", archive, "-d", base], check=True)
        install = base / "Oryumo Connect.app/Contents/MacOS" if platform.system() == "Darwin" else base
        client, agent = install / "oryumo-connect", install / "oryumo-agent"
        state, ready = base / "OryumoConnect-test", base / "ready"
        version = verify_login(agent, state)
        # 用实际发行归档执行解包、架构校验、安装与回退，并检查原位置仍然可启动。
        subprocess.run(["go", "-C", ROOT / "v2", "test", "./internal/desktopupdate", "-run",
                        "^TestPortableReleaseRoundTrip$", "-count=1", "-v"], check=True,
                       env={**os.environ, "ORYUMO_TEST_PACKAGE": str(archive), "ORYUMO_TEST_VERSION": version})
        with subprocess.Popen([client, "--state-dir", state, "--update-ready", ready]) as window:
            try:
                for _ in range(300):
                    if ready.exists() or window.poll() is not None:
                        break
                    time.sleep(0.1)
                assert ready.read_text() == version, "窗口未完成启动或版本不符"
            finally:
                if window.poll() is None:
                    window.terminate()
        subprocess.run([sys.executable, ROOT / "scripts/verify-native-workbench.py", "--agent", agent], check=True)


if __name__ == "__main__":
    main()
