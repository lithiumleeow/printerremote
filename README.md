# 印桥 · PrintBridge 1.0

在电脑 A 选一个 PDF，交给电脑 B 已经安装好的打印机。两台电脑可以在不同网络，也可以互相共享。两端只需要能访问自己的 HTTPS 中转服务器，电脑和打印机无需开放公网端口。

**[下载印桥 1.0 完整包](https://github.com/lithiumleeow/printerremote/releases/download/v1.0.0/PrintBridge-1.0.zip)** · [版本说明与 SHA-256 校验文件](https://github.com/lithiumleeow/printerremote/releases/tag/v1.0.0) · [MIT 许可证](LICENSE)

完整包包含 Windows、macOS、Linux 的 amd64 和 arm64 客户端、Docker 中转服务和单页测试 PDF。三平台都可以通过本机网页发送 PDF，macOS 和 Linux 还可以接入系统打印菜单。

从 GitHub 下载源码或克隆仓库后，需要先在项目根目录运行 `sh build.sh`。生成的客户端位于 `dist/`，中转程序位于 `deploy/bin/`。构建环境详见下文第五节。

## 一、部署中转服务

准备一台有公网地址的 Linux 主机（x86-64 或 ARM64），安装 Docker Engine、Docker Compose v2、OpenSSL，准备指向这台机器的域名。确保 TCP 80 和 443 空闲并允许入站。如果有 AAAA 记录，IPv6 也须可达。

解压发布包，把整个 deploy 目录（含隐藏文件、bin 和 empty）复制到服务器。在该目录执行以下命令，把域名换成自己的。

```sh
sh setup.sh print.example.com
docker compose ps
curl -fsS https://print.example.com/healthz
```

脚本创建私密的 .env，生成 256 位随机访问令牌并启动两个容器。中转使用预编译程序构建，Caddy 自动签发和续期证书。第一次需要从 Docker Hub 拉取 Caddy，签证书可能需要几分钟。检查结果应为 ok。保存终端显示的地址和令牌，勿公开截图。再次运行脚本会沿用原配置。

**已有 HTTPS 反向代理** 可省去 Caddy。在全新 deploy 目录执行以下命令，反向代理转发整个专用域名到同一主机 127.0.0.1:18632，保留 Authorization 请求头，上传限制至少 36 MiB，超时至少 180 秒。若代理也在容器内，应接入同一 Docker 网络，使用 http://relay:8080 作为上游。

```sh
umask 077
openssl rand -hex 32 | sed 's/^/RELAY_TOKEN=/' > .env
docker compose up -d --build relay
cat .env
```

不要覆盖已有 .env。中转的明文端口仅映射到服务器回环地址，勿直接公开。没有域名时，也可在两台电脑上分别用 SSH 转发到该端口，保持隧道运行，在客户端填写 http://127.0.0.1:18632 。

```sh
ssh -NT -L 127.0.0.1:18632:127.0.0.1:18632 user@your-server
```

## 二、启动两台电脑

选择对应系统和处理器的客户端目录。大多数 Intel 和 AMD 电脑选 amd64，苹果 M 系列和 Windows on Arm 选 arm64。两个客户端功能完全相同，各自首次启动会生成独立设备标识。

- **Windows 10/11** 双击 PrintBridge.exe。打印端使用系统自带的 Windows PowerShell 5.1、Windows.Data.Pdf 和打印驱动，需在交互式登录会话中运行。受企业脚本管控的机器可能需要管理员审核。
- **macOS** 在终端进入解压目录，执行 `chmod +x PrintBridge && ./PrintBridge`。可双击同目录 Start.command。构建未做 Apple 公证或 Windows 代码签名，请先核对来源及校验值，遵守系统和单位的软件信任要求。
- **Linux** 在终端运行 `chmod +x PrintBridge && ./PrintBridge`。接收打印或使用系统打印菜单需要 CUPS。Debian / Ubuntu 可安装 `sudo apt install cups cups-client cups-filters` 并启动 CUPS。纯网页发送端无需打印驱动。

程序自动打开 **http://127.0.0.1:18630/** 。可关闭网页，须保留程序运行。关闭终端、注销或休眠会中断接收。可用 `-no-browser` 在登录后后台启动，`-no-ipp` 关闭 IPP；按 Ctrl+C 退出。Windows 可用 Win+R 打开 shell:startup，放入指向 PrintBridge.exe 的快捷方式，目标末尾加空格和 -no-browser，运行方式选最小化。

1. 在连接打印机的 **电脑 B** 上先用系统打印测试页，确认驱动能正常出纸。打开印桥，填写 HTTPS 地址、访问令牌，点“随机生成”创建独立文件密钥。**保存前复制密钥**，通过可信渠道交给 A。设置易辨认的设备名，勾选要共享的实体打印机，保存。不要共享另一个转发队列、传真机或弹窗要求另存为的虚拟打印机。
2. 在 **电脑 A** 输入同一地址、访问令牌和文件密钥，设备名另取。只发送无需勾选本机打印机。等待几秒，选择 B 的打印机，拖入附带的 Test-Page.pdf，先发一份并在 B 处确认出纸。
3. 要反向打印，在 A 的设置中也勾选本机打印机。停止共享时取消勾选并保存，同时取消未处理的任务，防止日后重新共享时被领取。

## 三、日常打印

- 三平台网页均支持 PDF，每次一个文件，最多 25 MiB、1–99 份。请使用不需要密码的普通 PDF。Word、Excel 和图片先导出为 PDF。Windows 可使用“Microsoft Print to PDF”生成文件。纸张、单双面、颜色等以接收端的驱动默认值为准，需指定页面请先导出目标页。
- **macOS / Linux 的系统打印窗口** 可通过本机 IPP 接入。选择远端打印机，展开“在系统打印窗口中使用此打印机”，复制添加命令，核对后在发送端终端执行一次。之后在应用中按 ⌘P 或 Ctrl+P 选择 PrintBridge_ 开头的队列。要求 CUPS 支持 IPP Everywhere 和 PDF 输出，Linux 需有 pdftopdf 等过滤器。保持发送端程序运行。移除时执行 `sudo lpadmin -x 队列名`。Windows 版使用印桥网页发送，未提供 Windows 虚拟打印机驱动。
- 设备约每 12 秒报到，超过 45 秒未报到会显示离线。打印端每约 3 秒取件。曾共享的电脑离线时，任务可在中转排队 24 小时，等待期间能取消。离线超过 7 天的闲置设备会从列表移除。
- “已提交”代表目标系统打印队列接受了任务。IPP 本地任务完成仅代表已交给中转。纸张、缺墨和卡纸情况看接收端。接收端取件后不自动重印，30 分钟未收到结果会显示“待核实”。网络超时、失败或程序中途退出时，先检查两端队列和实际出纸，再决定是否重发。

## 四、安全和运维

- 一套服务面向一个互相信任的小组。持令牌者可查看设备和任务信息、领取和取消任务，持有令牌与文件密钥者可发起打印。请勿用于公开多租户服务。只共享可信 PDF，及时更新系统和打印驱动。
- 文件在发送端使用 AES-256-GCM 加密，接收端验证并解密。文件密钥不发到中转。设备名、打印机名、文件名、份数、状态和错误等元数据中转可见，敏感文件请先改名。服务器上不要保存文件密钥。系统打印缓存和 Windows 临时文件可能包含明文。
- 本机网页和 IPP 仅监听 127.0.0.1，分别使用 18630 和 18631 端口。仅在可信个人电脑运行，同机其他程序或用户可能访问本地服务。配置文件含令牌和密钥，勿同步或复制到其他电脑。Windows 在 %AppData%\PrintBridge，macOS 在 ~/Library/Application Support/PrintBridge，Linux 在 $XDG_CONFIG_HOME/PrintBridge 或 ~/.config/PrintBridge。
- 服务器队列保存在 Docker 的 queue 命名卷，最多 500 个活动任务，共 1 GiB。终态清除文件，历史保留最多 7 天、最近 2000 条，按分钟清理。重新部署请沿用同一目录和卷，一个卷只运行一个中转实例。不要使用 `docker compose down -v`，该操作会删除数据卷。
- 查看日志用 `docker compose logs --tail 100`，重启用 `docker compose restart`。更新发布包时保留 .env 和数据卷，执行 `docker compose up -d --build`。令牌泄漏时修改 .env 并用该命令重建容器，所有客户端同步更改令牌。更换密钥前请处理完旧任务。
- 无法连接时检查域名解析、证书、服务器 80/443 和两端时钟。401 说明令牌不匹配，413 检查反代上传大小。看不到打印机时在共享端点“重新检测”，确认打印队列已安装并勾选。Windows 验证 PowerShell 和打印后台处理服务，Linux / macOS 用 `lpstat -p -v` 检查。系统虚拟队列无法提交时先用网页测试 PDF。

## 五、源码构建和验证

项目只使用 Go 标准库，要求 Go 1.25 或更高版本。源码包先执行 `sh build.sh relay` 生成 deploy/bin 再部署。执行 `sh build.sh` 生成所有平台客户端和中转，`go test ./...` 与 `go vet ./...` 验证。测试环境能监听本机回环端口时可执行 `go test -race ./...`。源码与发布包分开提供。

此版本已在隔离 Linux 环境用两个独立客户端、Docker 中转、Caddy 本地 HTTPS 和 CUPS 虚拟队列测试。未在用户的公网域名、实体打印机、Windows 或 macOS 实机验证。首次使用请先打印所附的单页测试文件。

## 开源许可

项目采用 [MIT 许可证](LICENSE)。发行包附带 [Go 运行时及标准库许可](licenses/Go.txt)。从源码构建后，可运行 `python3 release.py` 生成包含客户端和中转服务的发布包。
