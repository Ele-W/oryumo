fn main() {
    let style = match std::env::var("CARGO_CFG_TARGET_OS").as_deref() {
        Ok("macos") => "cupertino",
        _ => "fluent",
    };
    slint_build::compile_with_config(
        "ui/connect.slint",
        slint_build::CompilerConfiguration::new().with_style(style.into()),
    )
    .expect("编译 Oryumo Connect 原生界面失败");
}
