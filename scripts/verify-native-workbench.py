#!/usr/bin/env python3
"""用隔离数据库、真实服务和真实 Agent 验证 Rust 桥接；可保持现场供原生窗口检查。"""

import argparse
import http.cookiejar
import http.server
import json
import os
import secrets
import socket
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


def port() -> int:
    """申请临时回环端口，不读取或修改开发机已有服务的配置。"""
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        return listener.getsockname()[1]


def public_pool() -> int:
    """公开端口使用非系统临时端口段，并同时检查连续端口，减少并行验证的端口竞争。"""
    for _ in range(50):
        first = 30000 + secrets.randbelow(10000)
        listeners = []
        try:
            for offset in range(3):
                listener = socket.socket()
                listeners.append(listener)
                listener.bind(("127.0.0.1", first + offset))
            return first
        except OSError:
            pass
        finally:
            for listener in listeners:
                listener.close()
    raise RuntimeError("无法为隔离验证分配公开端口")


class Target(http.server.BaseHTTPRequestHandler):
    """提供可验证的实际目标响应，不用模拟隧道状态代替真实转发。"""

    def do_GET(self):
        payload = b"oryumo-native-real-target"
        self.send_response(200)
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)

    def log_message(self, *_):
        pass


class Bridge:
    """只通过继承管道调用窗口同款桥接，设备密钥不会进入进程命令行或日志。"""

    def __init__(self, binary: Path, state: Path, output: Path):
        self.log = output.open("w", encoding="utf-8")
        self.process = subprocess.Popen([str(binary), "-desktop-bridge", "-state-dir", str(state)], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=self.log, text=True, encoding="utf-8", creationflags=subprocess.CREATE_NO_WINDOW if os.name == "nt" else 0)

    def call(self, operation: str, **arguments):
        packet = json.dumps({"operation": operation, **arguments}, ensure_ascii=False)
        self.process.stdin.write(packet + "\n")
        self.process.stdin.flush()
        response = json.loads(self.process.stdout.readline())
        if response.get("error"):
            raise RuntimeError(response["error"])
        return response.get("value")

    def close(self):
        self.process.stdin.close()
        self.process.wait(timeout=15)
        self.log.close()


def wait(description, check):
    """依据真实状态等候异步连接或应用回执，超时后提供固定描述而不打印凭据。"""
    deadline = time.monotonic() + 15
    while time.monotonic() < deadline:
        if check():
            return
        time.sleep(0.1)
    raise RuntimeError("等待超时：" + description)


def main():
    """所有程序和数据都使用显式测试路径；保持模式只用于独立原生窗口验证。"""
    # 命令行自行固定 UTF-8，英文 Windows 下单独运行也能输出中文报告。
    for stream in (sys.stdout, sys.stderr):
        if hasattr(stream, "reconfigure"):
            stream.reconfigure(encoding="utf-8")
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--agent", type=Path, required=True)
    parser.add_argument("--server", type=Path)
    parser.add_argument("--keep-running", action="store_true")
    parser.add_argument("--open-ui", type=Path)
    arguments = parser.parse_args()
    output = ROOT / ".verification" / ("native-workbench-" + time.strftime("%Y%m%d-%H%M%S"))
    output.mkdir(parents=True, exist_ok=False)
    state = output / "OryumoConnect-native-workbench"
    binary = arguments.server
    if binary is None:
        binary = output / ("oryumo-v2.exe" if os.name == "nt" else "oryumo-v2")
        subprocess.run(["go", "build", "-o", str(binary), "./cmd/oryumo-v2"], cwd=ROOT / "v2", check=True)
    binary = binary.resolve()
    agent = arguments.agent.resolve()
    target = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Target)
    threading.Thread(target=target.serve_forever, daemon=True).start()
    target_address = f"127.0.0.1:{target.server_port}"
    processes, logs = [], []
    bridge, ui = None, None
    checks = []
    try:
        servers = []
        for index in range(2):
            directory = output / f"server-{index}"
            directory.mkdir()
            database = directory / "test.db"
            environment = {**os.environ, "ORYUMO_INITIAL_PASSWORD": secrets.token_urlsafe(24)}
            subprocess.run([str(binary), "-db", str(database), "-create-user", "native-check"], env=environment, stdout=subprocess.DEVNULL, check=True)
            management, channel, http_port, public_port = port(), port(), port(), public_pool()
            origin = f"http://127.0.0.1:{management}"
            log = (directory / "server.log").open("w", encoding="utf-8")
            logs.append(log)
            process = subprocess.Popen([str(binary), "-db", str(database), "-listen", f"127.0.0.1:{management}", "-origin", origin, "-agent-listen", f"127.0.0.1:{channel}", "-public-host", "127.0.0.1", "-public-ip", "127.0.0.1", "-port-min", str(public_port), "-port-max", str(public_port + 2), "-domain-suffix", "example.test", "-http-listen", f"127.0.0.1:{http_port}", "-http-public-port", str(http_port)], stdout=log, stderr=log, creationflags=subprocess.CREATE_NO_WINDOW if os.name == "nt" else 0)
            processes.append(process)
            jar = http.cookiejar.CookieJar()
            opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))

            def request(method, path, body=None, origin=origin, opener=opener, jar=jar):
                payload = None if body is None else json.dumps(body).encode()
                headers = {"Content-Type": "application/json"}
                csrf = next((cookie.value for cookie in jar if cookie.name == "oryumo_v2_csrf"), None)
                if csrf:
                    headers["X-CSRF-Token"] = csrf
                request = urllib.request.Request(origin + "/api/v2" + path, data=payload, method=method, headers=headers)
                with opener.open(request, timeout=5) as response:
                    return json.load(response) if response.status != 204 else None

            def ready(origin=origin):
                try:
                    with urllib.request.urlopen(origin + "/healthz", timeout=1) as response:
                        return response.status == 200
                except (OSError, urllib.error.URLError):
                    return False

            wait("独立服务端启动", ready)
            request("POST", "/auth/login", {"username": "native-check", "password": environment["ORYUMO_INITIAL_PASSWORD"]})
            device = request("POST", "/devices", {"name": f"本机验证设备 {index + 1}", "platform": {"darwin": "macos", "win32": "windows"}.get(sys.platform, sys.platform)})
            servers.append({"request": request, "device": device, "profile": {"server": origin, "bridge": f"127.0.0.1:{channel}", "ca": "", "insecure_loopback": True}, "public_port": public_port, "http_port": http_port})

        bridge = Bridge(agent, state, output / "bridge.log")
        records = []
        # 在真实窗口桥接接口中先保存两台待接入服务器，再逐台导入配置，验证复用原条目。
        pending = [bridge.call("create_server", profile=value["profile"]) for value in servers]
        assert len({item["id"] for item in pending}) == 2, "保存两台服务器应返回独立标识"
        for index, value in enumerate(servers):
            # 使用服务端实际生成的文件接入，覆盖原生窗口调用的同一个导入操作。
            config = value["device"]["client_config"]
            assert config["profile"] == value["profile"], "服务端导出的公开连接参数不正确"
            filename = output / f"接入配置-{index + 1}.oryumo.json"
            filename.write_text(json.dumps(config, ensure_ascii=False), encoding="utf-8")
            record = bridge.call("import_config", argument=str(filename))
            assert record["id"] == pending[index]["id"], "导入配置应接入对应的已保存服务器"
            # 只输出桥接层面向用户的错误，区分登记失败、密钥环上锁与 IPC 超时。
            assert not record.get("error"), f"导入配置未完成接入：{record.get('error')}"
            assert "enrollment_code" not in json.dumps(record), "导入结果泄漏一次性凭据"
            records.append(record)
        checks.append("服务端导出配置文件，客户端直接导入两台服务器并完成真实登记")
        try:
            bridge.call("import_config", argument=str(output / "接入配置-1.oryumo.json"))
            raise AssertionError("重复导入覆盖了已接入的设备")
        except RuntimeError:
            pass
        wait("两个真实 Agent 同时在线", lambda: sum(item["status"]["connected"] for item in bridge.call("servers")) == 2)
        checks.append("两个独立服务器和真实 Agent 同时在线")
        for index, value in enumerate(servers):
            for kind in (["tcp", "http", "failed"] if index == 0 else ["tcp"]):
                protocol = "http" if kind == "http" else "tcp"
                value["request"]("POST", "/tunnels", {"device_id": value["device"]["device"]["id"], "name": {"tcp": "本机网页 TCP", "http": "站点 HTTP", "failed": "待排查服务"}[kind], "protocol": protocol, "target": f"127.0.0.1:{port()}" if kind == "failed" else target_address, "public_port": 0 if protocol == "http" else value["public_port"] + (1 if kind == "failed" else 0), "subdomain": "native-check" if protocol == "http" else "", "enabled": True})

        def applied():
            workspace = bridge.call("workspace", server_id=records[0]["id"])
            return len(workspace["items"]) == 3 and sum(item["state"] == "running" for item in workspace["items"]) == 2 and any(item["state"] == "apply_failed" for item in workspace["items"])

        wait("真实配置应用和失败回执", applied)
        workspace = bridge.call("workspace", server_id=records[0]["id"])
        assert workspace["device_id"] != bridge.call("workspace", server_id=records[1]["id"])["device_id"]
        with urllib.request.urlopen(f"http://127.0.0.1:{servers[0]['public_port']}/probe", timeout=5) as response:
            assert response.read() == b"oryumo-native-real-target"
        http_tunnel = next(item for item in workspace["items"] if item["protocol"] == "http")
        request = urllib.request.Request(f"http://127.0.0.1:{servers[0]['http_port']}/probe", headers={"Host": urllib.parse.urlsplit(http_tunnel["access_url"]).netloc})
        with urllib.request.urlopen(request, timeout=5) as response:
            assert response.read() == b"oryumo-native-real-target"
        checks.append("TCP 和 HTTP 经过真实 Agent 访问目标，工作台读取真实失败回执")
        report = bridge.call("diagnose", server_id=records[0]["id"], argument="")
        assert any(item["status"] == "failed" and item.get("tunnel_id") for item in report["items"])
        bridge.call("server_action", server_id=records[0]["id"], argument="pause")
        states = bridge.call("servers")
        assert not states[0]["status"]["connected"] and states[1]["status"]["connected"]
        try:
            bridge.call("open_tunnel", server_id=records[0]["id"], argument=http_tunnel["id"], kind="web")
            raise AssertionError("暂停时仍允许启动连接")
        except RuntimeError:
            pass
        bridge.call("server_action", server_id=records[0]["id"], argument="start")
        wait("暂停项恢复", lambda: bridge.call("servers")[0]["status"]["connected"])
        checks.append("诊断发现真实目标故障，单台暂停与恢复不影响另一台，暂停时阻止快捷连接")
        bridge.call("save_appearance", appearance={"mode": "dark", "accent": ""})
        assert bridge.call("appearance")["mode"] == "dark"
        result = {"passed": True, "checks": checks, "state_dir": str(state), "agent": str(agent), "servers": [value["profile"]["server"] for value in servers]}
        (output / "result.json").write_text(json.dumps(result, ensure_ascii=False, indent=2), encoding="utf-8")
        if arguments.open_ui:
            ui = subprocess.Popen([str(arguments.open_ui.resolve()), "--state-dir", str(state)])
        print(json.dumps(result, ensure_ascii=False), flush=True)
        if arguments.keep_running:
            print("独立验证现场已保留，输入任意一行后停止本次验证进程。", flush=True)
            sys.stdin.readline()
    finally:
        if ui is not None and ui.poll() is None:
            ui.terminate()
            ui.wait(timeout=10)
        if bridge is not None:
            try:
                bridge.call("stop_all", confirm=True)
            finally:
                bridge.close()
        for process in processes:
            process.terminate()
            process.wait(timeout=10)
        for log in logs:
            log.close()
        target.shutdown()
        target.server_close()


if __name__ == "__main__":
    main()
