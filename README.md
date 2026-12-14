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

### 系统监控

- CPU / 内存 / Swap / 磁盘 / 网络实时图表（ECharts，已本地化无 CDN 依赖）
- 负载、进程数、运行时长、主机信息、时区切换
- 进程列表：CPU/内存排序、名称过滤、发送 TERM/KILL/STOP/CONT 等信号
- systemd 服务管理：列表、启动/停止/重启/重载/启用/禁用、安装/移除 unit

### 项目管理

一站式运行 Web 应用，支持 7 种类型：

| 类型 | 说明 |
|---|---|
| HTML | 静态站点，自动生成自包含 nginx 配置 |
| Python | requirements.txt / pyproject.toml 自动装依赖 |
| Node.js | npm/pnpm/yarn 按 lockfile 自动选择包管理器 |
| Go | go.mod 依赖预下载 |
| Java | Maven/Gradle 构建工具依赖解析 |
| 反向代理 | 转发到任意上游，无需本地进程 |
| 自定义 | 任意启动命令 |

配套能力：

- **多版本运行时 SDK**：Node.js / Python / Go / JDK / nginx 可在面板内下载安装多个版本，项目按版本绑定
- **进程守护**：启停/重启、pid 文件、崩溃自愈、日志查看
- **网站反代**：自动生成 nginx 站点配置（含 MIME 类型、自定义指令注入）
- **SSL/HTTPS**：基于 acme.sh 的证书申请/续期（自动安装）、证书文件管理、过期提醒、自动续期 cron
- **WAF 防护**：IP 黑白名单、地区国家码封锁（禁止/仅允许两种模式）、自定义 nginx 指令、拦截动作（403/503/444）、超阈值自动封禁、封禁记录与解封
- **访问统计**：PV/UV、Top 页面、Top IP、Top UA，GeoIP 地域分布
- **项目备份**：手动/定时打包备份，列表、下载、删除

### Docker 管理

- Docker 一键安装（脚本源）、镜像加速器配置
- 容器/镜像/网络/卷管理：列表、启停、日志、搜索、拉取
- Docker Compose：文件浏览/编辑、服务列表、启停/重建/更新、日志

### 数据库管理

- MySQL / PostgreSQL / MongoDB / Redis 连接凭据管理
- 数据库服务启停（systemd）、MySQL 在线查询、导入导出（mysqldump）
- 定时备份（cron 任务可挂数据库备份）

### 定时任务

cron 表达式任务：周期/一次性、自定义 shell 命令、执行历史、手动触发；内置数据库备份任务类型。

### 软件商店

- 常用软件目录（nginx、数据库、运行时等），按发行版映射 apt/dnf/yum/apk 包名
- 安装/卸载/版本切换、安装日志、已装版本探测
- 软件源/镜像切换：apt source、yum/dnf repo、apk 仓库、Docker 镜像加速器

### 安全防护

- **防火墙**：ufw（Debian/Ubuntu）/ firewalld（RHEL 系）端口放行管理
- **fail2ban**：状态查看、jail 启停、IP 解封、jail.local 可视化编辑
- **SSH 加固**：sshd_config 白名单项在线修改（改前备份 + `sshd -t` 校验 + 失败自动回滚）、登录日志、端口连通性检测
- **全局 WAF**：IP 黑白名单、地区国家码规则、自定义 nginx 指令、封禁时长/拦截动作
- **认证**：bcrypt 密码、JWT 会话、登录验证码、**失败限流持久化到 SQLite**（重启不失效）、会话互踢
- **审计日志**：关键操作留痕，执行历史可查

### 文件管理

目录浏览、上传/下载、在线编辑、压缩/解压（tar/7z/zip）、复制/移动/重命名、权限修改（chmod）、回收站（恢复/彻底删除）、分享链接（token 访问，免登录）

### 其他

- Web 终端：PTY 真实 shell，自实现 VT100 模拟器（ANSI 颜色/光标/滚屏）
- 一次性命令执行：stdout/stderr 分离、超时控制、历史记录
- 系统更新：版本检查、一键升级
- 文件沙箱：`os.Root`（Go 1.24+）内核级防路径逃逸，symlink 穿越被拦截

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
