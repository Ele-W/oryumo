use crate::state::Tunnel;
use serde_json::json;

/// 使用接近服务端真实响应的配置，验证保存版本与应用版本之间的行为边界。
fn tunnel() -> Tunnel {
    serde_json::from_value(json!({"id":"a".repeat(64),"device_id":"b".repeat(64),"name":"设备网页","protocol":"tcp","target":"127.0.0.1:3000","public_endpoint":"edge.example:28010","access_url":"edge.example:28010","enabled":true,"version":3,"applied_version":3,"state":"running"})).unwrap()
}

#[test]
fn stale_version_cannot_open_connection() {
    let mut value = tunnel();
    assert!(value.ready(true));
    value.applied_version = 2;
    assert!(!value.ready(true));
    assert_eq!(value.state_label(true), "待生效");
}

#[test]
fn paused_and_disconnected_tunnels_are_not_ready() {
    let mut value = tunnel();
    assert!(!value.ready(false));
    assert_eq!(value.state_label(false), "等待设备");
    value.enabled = false;
    assert!(!value.ready(true));
    assert_eq!(value.state_label(true), "已暂停");
}

#[test]
fn public_address_uses_server_result() {
    let mut value = tunnel();
    // 设备监听 3000，客户端必须展示服务器分配的 28010，不能混用目标端口。
    assert_eq!(value.connection_port(), Some(28010));
    value.protocol = "http".into();
    value.access_url = "http://app.example:28002".into();
    assert_eq!(value.address(), "http://app.example:28002");
    assert_eq!(value.connection_port(), Some(28002));
    // 网页未显式写端口时，连接工具使用协议默认端口；路径中的冒号不影响结果。
    value.access_url = "https://app.example/path:3000?q=1".into();
    assert_eq!(value.connection_port(), Some(443));
    value.access_url = "http://[2001:db8::1]/".into();
    assert_eq!(value.connection_port(), Some(80));
    value.access_url = "https://[2001:db8::1]:28443/".into();
    assert_eq!(value.connection_port(), Some(28443));
    value.access_url.clear();
    assert_eq!(value.address(), "edge.example:28010");
    assert_eq!(value.connection_port(), Some(28010));
    // 私密入口尚未创建时没有固定端口，缺失或无效入口同样不能显示设备侧端口。
    value.private = true;
    assert_eq!(value.connection_port(), None);
    value.private = false;
    value.public_endpoint.clear();
    assert_eq!(value.connection_port(), None);
    value.public_endpoint = "edge.example:0".into();
    assert_eq!(value.connection_port(), None);
}
