## 在 Windows 应用中直接打印

下载 **PrintBridge-Windows-1.1.0.zip** 并完整解压。已有 v1.0 Docker 中转可继续使用。请在两台电脑退出旧客户端，再双击新版 `Start.cmd`。

1. 在连接打印机的电脑上勾选共享的实体打印机。
2. 在发送端选中目标，点击 **添加到 Windows**，按系统提示授权。需要 Microsoft Print to PDF。
3. 在 Word、照片或浏览器里按 **Ctrl+P**，选择名称以“印桥”开头的打印机。可关闭网页，保留客户端运行。

新版增加本机加密待发队列、断线重试和可选的登录自启，并修复 Windows 接收端 PDF 渲染问题。每个任务生成的 PDF 上限为 25 MiB。完整包只含 Windows x64 和 ARM64 客户端，另附 Linux Docker 中转、中文说明和测试页。

已在 Windows Server 2022 上用两个客户端、TLS 中转和 Windows 系统打印队列测试文字及图形输出。尚未验证 Office 实机、两台独立 Windows 10/11 电脑跨公网打印及实体出纸。Windows 程序未签名。

[配置与部署说明](https://github.com/lithiumleeow/printerremote/blob/v1.1.0/README.md) · [MIT 许可证](https://github.com/lithiumleeow/printerremote/blob/v1.1.0/LICENSE)
