use serde::{Deserialize, de::DeserializeOwned};
use serde_json::{Value, json};
use std::ffi::OsStr;
use std::io::{BufRead, BufReader, Read, Write};
use std::path::Path;
use std::process::{Child, ChildStdin, ChildStdout, Command, Stdio};

const MAX_RESPONSE: u64 = 8 * 1024 * 1024;

pub enum Failure {
    Connection,
    SignedOut,
    Message(String),
}

impl Failure {
    pub fn message(&self) -> &str {
        match self {
            Self::Connection => "无法连接桌面后台，请检查安装包中的 Agent",
            Self::SignedOut => "登录已失效，请重新登录",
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

#[derive(Deserialize)]
struct HttpResponse {
    status: u16,
    body: String,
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
            command.creation_flags(0x08000000); // CREATE_NO_WINDOW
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

    pub fn api<T: DeserializeOwned>(
        &mut self,
        method: &str,
        path: &str,
        body: Option<Value>,
    ) -> Result<T, Failure> {
        let mut request = json!({"operation":"request", "method":method, "path":path});
        if let Some(body) = body {
            request["body"] = body;
        }
        self.http(request, false)
    }

    pub fn http<T: DeserializeOwned>(
        &mut self,
        request: Value,
        signing_in: bool,
    ) -> Result<T, Failure> {
        let response: HttpResponse = self.call(request)?;
        if response.status == 401 && !signing_in {
            return Err(Failure::SignedOut);
        }
        if !(200..300).contains(&response.status) {
            let message = serde_json::from_str::<Value>(&response.body)
                .ok()
                .and_then(|body| body["error"]["message"].as_str().map(str::to_owned))
                .unwrap_or_else(|| format!("服务器请求失败（HTTP {}）", response.status));
            return Err(Failure::Message(message));
        }
        serde_json::from_str(&response.body)
            .map_err(|_| Failure::Message("服务器返回了无效响应".into()))
    }
}

impl Drop for Bridge {
    fn drop(&mut self) {
        // EOF discards only the window's session. The detached service keeps running.
        drop(self.input.take());
        drop(self.output.take());
        let _ = self.child.wait();
    }
}
