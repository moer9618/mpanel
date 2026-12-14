# Panel — 轻量级 Linux 服务器管理面板

Go 后端 + 原生 HTML/CSS/JS 前端（无框架、无构建步骤），单二进制部署，适配主流 Linux 发行版：Debian/Ubuntu（apt）、Rocky/AlmaLinux/CentOS/Fedora（dnf/yum）、Alpine（apk）。

![登录界面](docs/login.png)

![仪表盘](docs/dashboard.png)

> **项目状态**：本项目处于早期开发阶段，功能迭代较快，可能存在未发现的缺陷。
> 建议先在测试环境充分验证，确认稳定后再部署到生产环境；
> 生产使用请务必提前做好数据备份。
>
> **开发说明**：本项目主要由 AI 编程助手 Devin（Cognition AI）在
> SWE-2 Flash 模型下辅助开发，人类开发者负责需求确认、关键决策与测试验证。
>
> **Project status**: This project is in early development with rapid
> iteration and may contain undiscovered bugs. Please evaluate it in a
> non-production environment first, and back up your data before
> deploying to production.
>
> **Development note**: This project was primarily developed with the
> assistance of Devin (Cognition AI) powered by the SWE-2 Flash model;
> human developers were responsible for requirements, key decisions,
> and testing.

## 功能

- **系统监控**：CPU/内存/磁盘/网络实时图表、进程管理、systemd 服务管理
- **项目托管**：HTML / Python / Node.js / Go / Java / 反向代理 / 自定义，
  多版本 SDK、进程守护、nginx 站点、SSL（acme.sh）、WAF、访问统计、备份
- **Docker**：一键安装、容器/镜像/网络/卷管理、Compose 编排
- **数据库**：MySQL / PostgreSQL / MongoDB / Redis，在线查询、导入导出、定时备份
- **定时任务**：cron 表达式、自定义命令、执行历史、数据库备份
- **软件商店**：按发行版映射 apt/dnf/yum/apk，安装/卸载/版本切换、镜像源切换
- **安全防护**：防火墙（ufw/firewalld）、fail2ban、SSH 加固、全局 WAF、
  登录限流（持久化）、审计日志
- **文件管理**：上传/下载、在线编辑、压缩解压、回收站、分享链接
- **其他**：Web 终端（PTY + VT100 模拟器）、命令执行、系统更新、一键升级

## 安装

### 一键脚本

```bash
wget -O install.sh https://api.roun.cn/panel/install.sh && sudo bash install.sh
```

自动检测包管理器：Debian/Ubuntu → apt，Rocky/AlmaLinux/Fedora → dnf，CentOS 7 → yum，Alpine → apk。安装 systemd 服务并生成随机管理员密码。

自定义二进制地址 / GitHub Release 安装：

```bash
PANEL_BIN_URL=https://example.com/panel-linux-amd64 bash install.sh
PANEL_REPO=owner/name PANEL_TAG=v1.0.0 bash install.sh
```

### 手动部署

需要 **Go 1.24+**，仅支持 Linux。

前端唯一的外部依赖是 ECharts（已本地化，无 CDN 依赖）。如缺少 `web/vendor/echarts.min.js`：

```bash
curl -L -o web/vendor/echarts.min.js "https://cdn.jsdelivr.net/npm/echarts@5.5.1/dist/echarts.min.js"
```

```bash
go mod tidy
go build -o panel .
./panel                      # 默认 127.0.0.1:8080
./panel -addr 0.0.0.0:8080   # 监听所有网卡（建议配合反向代理/防火墙）
./panel -file-root /var/www  # 指定文件管理根目录
./panel -mode dev            # 开发模式（或写入配置文件）
```

### 配置文件

位于 `~/.config/panel/config.json`（权限 600）：

```json
{
  "listen": "127.0.0.1:8080",
  "file_root": "/home/youruser",
  "sec_path": "自定义安全路径前缀",
  "sec_err_code": 404,
  "mode": "prod",
  "db_path": "~/.config/panel/panel.db",
  "lang": "zh"
}
```

- `"mode": "dev"` —— 首次启动自动创建 `admin / admin`，便于开发调试
- `"mode": "prod"`（默认）—— 首次启动生成随机管理员密码并打印一次
- `sec_path`：秘密入口路径前缀（首次部署自动随机生成，存数据库）。设置后所有请求必须带 `/<sec_path>/` 前缀才能访问面板，未授权访问返回 `sec_err_code` 伪装状态码——相当于给面板套了一层"隐身门"，防扫描器探测

数据（用户、JWT 密钥、项目、定时任务、审计日志、登录限流状态等）存储在 SQLite `panel.db`（GORM + glebarez/sqlite 纯 Go 驱动，无 CGO）。

### systemd 部署示例

```ini
[Unit]
Description=Server Panel
After=network.target

[Service]
ExecStart=/usr/local/bin/panel -addr 127.0.0.1:8080
Restart=always
User=root

[Install]
WantedBy=multi-user.target
```

## 开发

```bash
go build ./...          # 构建
go vet ./...            # 静态检查
gofmt -l internal/      # 格式检查（应无输出）
go test ./internal/...  # 单元测试（16 个包全覆盖）
node --check web/js/*.js # 前端语法检查
```

## 技术要点

- 路由：Go `http.ServeMux` 方法模式；前端通过 `go:embed` 打包进二进制
- 系统指标：`gopsutil/v4`（跨发行版读取 /proc、/sys）
- 进程 CPU%：双采样 `/proc/[pid]/stat` 时间差分；项目进程靠 `PANEL_PROJECT` 环境变量标识
- 数据库：SQLite（glebarez/sqlite 纯 Go），GORM ORM
- 终端：`creack/pty` + `coder/websocket`，前端 `term.js` 为约 400 行 VT100 子集模拟器
- 文件沙箱：`os.Root` + `openat2`/`RESOLVE_BENEATH` 内核级防逃逸；词法检查兜底
- nginx 配置：程序化生成（站点/WAF/反代/SSL），改前备份、`nginx -t` 校验、失败回滚
- SSH 配置：同上策略（备份 + `sshd -t` + 自动回滚，防锁死）
- 包管理：apt/dnf/yum/apk 四后端统一抽象，`sh -c` 命令构造有注入防护
- WAF/GeoIP：纯 Go 规则引擎；GeoIP 使用 db-ip.com 免费国家库（CSV → nginx geo 格式 + IP 段二分查找）
