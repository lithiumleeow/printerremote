## 下载与使用

下载 **PrintBridge-1.0.zip**，解压后即可使用。完整包提供 Windows、macOS、Linux 的 amd64 和 arm64 客户端、Docker 中转服务、中文说明和单页测试 PDF。

1. 准备好 Docker、域名和服务器，进入 `deploy` 目录，执行 `sh setup.sh 你的域名`。
2. 在两台电脑启动对应的客户端，填入同一个 HTTPS 地址、访问令牌和独立的文件密钥。文件密钥在客户端生成，请单独保管。
3. 在连接打印机的电脑上勾选共享设备，在另一台电脑选择它，发送 `Test-Page.pdf` 验证。

[完整部署指南](https://github.com/lithiumleeow/printerremote/blob/v1.0.0/README.md) · [MIT 许可证](https://github.com/lithiumleeow/printerremote/blob/v1.0.0/LICENSE)

## 功能和验证范围

- 支持加密传输 PDF、离线排队 24 小时、取消等待中的任务和查看打印回执。
- 三平台均可用本机网页发送 PDF。macOS 和 Linux 还可通过 CUPS / IPP 接入系统打印菜单。Windows 未提供虚拟打印机驱动。
- 已在 Linux 上用 Docker、Caddy 本机 HTTPS、两个独立客户端和 CUPS 虚拟打印队列验证。未验证真实公网链路、实体出纸及 Windows 和 macOS 实机。客户端未做 Windows 代码签名或 Apple 公证。
- `PrintBridge-source.zip` 含源码与构建脚本。可用 `SHA256SUMS.txt` 核对两个 ZIP 文件。
