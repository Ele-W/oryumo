# Oryumo 品牌资源

采用已确认的蓝紫色「互联端口」图形。Web 和桌面端共用 `apps/web/src/components/OryumoLogo.vue`，分别用于登录页和导航侧栏；文字以原稿蒙版呈现并跟随系统主题切换颜色。

| 文件 | 用途 |
| --- | --- |
| [oryumo-logo.png](assets/oryumo-logo.png) | 完整透明底原稿，用于项目介绍与对外展示 |
| [oryumo-mark.png](assets/oryumo-mark.png) | 方形图形，供界面与后续桌面打包复用 |
| [oryumo-wordmark.png](assets/oryumo-wordmark.png) | 从原稿分离的字标，供主题适配使用 |
| [oryumo.ico](assets/oryumo.ico) | 包含 16、24、32、48、64、128、256 像素的透明图标 |

原始精修文件与提示词位于 [设计目录](../../docs/design/oryumo-brand/refined-v2/精修说明与提示词.md)。在 Windows 上运行 `powershell -File scripts/export-brand-assets.ps1` 可重新导出；脚本只做透明留白裁切、图文拆分与格式转换，不重绘标志。资源已纳入项目，其他平台直接使用，无需执行导出脚本。
