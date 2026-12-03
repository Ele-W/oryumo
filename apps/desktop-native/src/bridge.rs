use serde::{Deserialize, de::DeserializeOwned};
use serde_json::Value;
use std::ffi::OsStr;
use std::io::{BufRead, BufReader, Read, Write};
use std::path::Path;
use std::process::{Child, ChildStdin, ChildStdout, Command, Stdio};

const MAX_RESPONSE: u64 = 8 * 1024 * 1024;

pub enum Failure {
    Connection,
    Message(String),
}

impl Failure {
    pub fn message(&self) -> &str {
        match self {
            Self::Connection => "无法连接桌面后台，请检查安装包中的 Agent",
            Self::Message(message) => message,
        }
    }
}

pub struct Bridge {
    child: Child,
    input: Option<ChildStdin>,
    output: Option<BufReader<ChildStdout>>,
}

#[derive(Deserialize)]
struct Envelope {
    value: Option<Value>,
    error: Option<String>,
}

impl Bridge {
    pub fn launch(agent: &Path, state_dir: Option<&OsStr>) -> Result<Self, Failure> {
        let mut command = Command::new(agent);
        command.arg("-desktop-bridge");
        if let Some(dir) = state_dir {
            command.arg("-state-dir").arg(dir);
        }
        #[cfg(windows)]
        {
            use std::os::windows::process::CommandExt;
            command.creation_flags(0x08000000); // 桥接进程不创建控制台窗口。
        }
        let mut child = command
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::null())
            .spawn()
            .map_err(|_| Failure::Connection)?;
        let input = child.stdin.take().unwrap();
        let output = BufReader::new(child.stdout.take().unwrap());
        Ok(Self {
            child,
            input: Some(input),
            output: Some(output),
        })
    }

    pub fn call<T: DeserializeOwned>(&mut self, request: Value) -> Result<T, Failure> {
        let input = self.input.as_mut().ok_or(Failure::Connection)?;
        let mut packet = serde_json::to_vec(&request).map_err(|_| Failure::Connection)?;
        if packet.len() >= 128 * 1024 {
            return Err(Failure::Message("桌面请求过大，请检查证书大小".into()));
        }
        packet.push(b'\n');
        input.write_all(&packet).map_err(|_| Failure::Connection)?;
        let mut line = Vec::new();
        self.output
            .as_mut()
            .ok_or(Failure::Connection)?
            .by_ref()
            .take(MAX_RESPONSE + 1)
            .read_until(b'\n', &mut line)
            .map_err(|_| Failure::Connection)?;
        if line.last() != Some(&b'\n') || line.len() as u64 > MAX_RESPONSE {
            return Err(Failure::Connection);
        }
        let response: Envelope = serde_json::from_slice(&line).map_err(|_| Failure::Connection)?;
        if let Some(error) = response.error {
            return Err(Failure::Message(error));
        }
        serde_json::from_value(response.value.unwrap_or(Value::Null))
            .map_err(|_| Failure::Message("桌面后台返回了无效响应".into()))
    }
}

impl Drop for Bridge {
    fn drop(&mut self) {
        // 管道关闭只结束窗口桥接，独立 Agent 保持各服务器连接。
        drop(self.input.take());
        drop(self.output.take());
        let _ = self.child.wait();
    }
}
