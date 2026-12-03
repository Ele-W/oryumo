fn main() {
    slint_build::compile_with_config(
        "ui/connect.slint",
        slint_build::CompilerConfiguration::new().with_style("fluent".into()),
    )
    .expect("编译 Oryumo Connect 原生界面失败");
}
