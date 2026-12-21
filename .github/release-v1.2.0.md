## Windows 托盘版 · 沿用原有配置

**已安装 1.1** 请下载 `PrintBridge-Update-1.2.0.zip`，支持 x64 和 ARM64。新用户下载 `PrintBridge-Windows-1.2.0.zip` 完整包。

1. 等当前任务结束，关闭旧版印桥的黑色窗口。
2. 将升级包中的 `clients` 文件夹复制到原来有 `Start.cmd` 的目录，合并文件夹并替换同名文件。
3. 用原来的 Windows 用户双击原来的 `Start.cmd`。两台电脑可以分别升级。

沿用原有中转地址、令牌、文件密钥、打印机绑定、登录自启与本机任务。自定义配置目录的用户保留原启动参数。无需更新 Docker 或重新添加打印机。

单击任务栏通知区域的绿色打印机打开设置，右键切换登录自启或退出。图标可能在上箭头里。可关闭浏览器，退出托盘程序会暂停收发。双击批处理启动时可能短暂闪窗，也可直接启动对应架构的 PrintBridge.exe。

Windows 程序未签名。已检查两种架构的 GUI 构建和压缩包，尚未在 Windows 桌面实测托盘操作与旧版升级。

[说明](https://github.com/lithiumleeow/printerremote/blob/v1.2.0/README.md) · [MIT 许可证](https://github.com/lithiumleeow/printerremote/blob/v1.2.0/LICENSE)
