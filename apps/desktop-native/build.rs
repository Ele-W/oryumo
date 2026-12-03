fn main() {
    slint_build::compile_with_config(
        "ui/connect.slint",
        slint_build::CompilerConfiguration::new().with_style("fluent-dark".into()),
    )
    .expect("compile Oryumo Connect interface");
}
