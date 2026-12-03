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
    value.protocol = "http".into();
    value.access_url = "http://app.example:28002".into();
    assert_eq!(value.address(), "http://app.example:28002");
    value.access_url.clear();
    assert_eq!(value.address(), "edge.example:28010");
}
