fn main() {
    slint_build::compile_with_config(
        // 正式包只编译个人工作台，偏好设置与连接维护均为其内部面板。
        "ui/personal/workspace.slint",
        slint_build::CompilerConfiguration::new().with_style("cupertino".into()),
    )
    .expect("编译 Oryumo Connect 原生界面失败");
}
