# 首版验收记录

本文汇总当前架构重构后的验证证据、适用范围与待完成项。

## 已确认的待修复缺陷

当前无已知待修复缺陷。此前记录的“服务端收到未知控制请求未返回错误”已在 [server.go](../internal/server/server.go) 修复并由 `TestControlRequestTimesOutAndUnknownMessageReturnsError` 回归验证。

## HTTPS 站点（2026-12-02）

Windows amd64、Go 1.26.0、Nginx 1.31.10 下运行 `go test ./... -count=1 -timeout=5m` 与 `go vet ./...` 通过。浏览器验收使用当前源码构建的服务端、客户端与 Chromium，两个 Playwright 用例均通过。

- [Nginx 与 ACME](../internal/server/site_gateway_test.go) 在回环高端口运行文档示例和本机 Pebble CA。普通域名进入原 Nginx HTTPS 站点，apps 域名通过 SNI 透传，HTTP-01 经 Nginx 完成验证。核对来源 IP、首次签发、提前触发续期后证书序列号变化、CA 离线后旧证书仍可用，以及重建监听后从磁盘恢复证书。
- [站点转发](../internal/server/sites_test.go) 使用两台独立客户端连接同一内网目标，核对 Host、转发头、来源白名单、设备离线 503、切换到不可达目标后返回 502，以及端口占用冲突。[流式测试](../internal/server/site_stream_test.go) 核对 SSE 首事件即时到达、5 MiB 上传下载校验、WebSocket 双向消息、停用后的连接释放和历史流量。
- [数据库迁移](../internal/store/store_test.go) 验证已有端口隧道在升级后保留，删除设备同步清理站点。[面板验收](../web/e2e/admin.spec.ts) 覆盖入口配置、设备 TCP 端口选择、保存停用站点、编辑与删除；检查了桌面站点表格和 390px 窄屏表单。

公网 DNS、生产 Let’s Encrypt 签发、生产 Nginx 切换以及 Linux、macOS 原生站点运行尚待部署环境验证。迁移步骤见 [发布 HTTPS 站点](development.md#发布-https-站点)。

## 设备端口发现接口（2026-11-09）

Windows amd64、Go 1.26.0 执行 `go test ./internal/... -short -count=1 -timeout=3m` 通过。新增测试覆盖真实 IPv4、IPv6 TCP/UDP 端点与自身进程名称，通配地址转换、端点去重、已连接套接字过滤、IPv6 作用域保留、最大结果控制帧、旧客户端能力兼容，以及经认证 API 和真实控制连接完成发现。API 验证包括未登录拒绝、设备不存在、离线、能力缺失与重复请求限制。Linux、macOS 尚未执行本次功能的原生运行验证。

## 架构简化与无状态客户端重构验收（2026-11-07）

正式发版前完成核心架构收敛：
1. 传输层统一为 TLS 1.3 + Yamux 的 TCP 多路复用连接，移除 QUIC 依赖（`github.com/quic-go/quic-go`）、UDP 分片重组缓存及按隧道切换承载模式（`udp_mode`）。
2. 数据库版本与通信协议版本统一归零为 `1`，移除未发布阶段的旧设备身份迁移接口、存储迁移及界面入口。
3. 剥离客户端保存的隧道配置状态、配置代次（`revision`）与 `prepare`/`snapshot`/`stop` 同步流程。客户端收敛为无状态连接器与拨号执行器（`dial` 原语），隧道状态统一由服务端管理。
4. 完善客户端 CLI 与管理端闭环：支持单一接入串（`-connect 'tq://<credential>@<host>:<port>'`）、环境变量（`TUNNELQUAY_CONNECT` / `TUNNELQUAY_CREDENTIAL`）、系统常驻服务管理（`-service install/uninstall`）与服务端 `-reset-password` 管理密码重置；支持服务端分发已验证客户端程序与一键安装脚本、接入地址自动推导填充、离线/已撤销设备删除与关联隧道清理、共享登记凭据重置、设备上线与保存时自动探测目标连通性（`POST /api/tunnels/{id}/probe`）、隧道克隆与常用服务快捷预设、反向代理客户端 IP 识别以及按隧道配置来源 IP / CIDR 白名单过滤（`allow_cidrs`）。

验证环境与结果：
- **macOS arm64（Go 1.26.0）**：执行 `go test ./... -count=1`、`go vet ./...`、`pnpm --dir web build` 与 `pnpm --dir web exec playwright test --headed` 全部通过。覆盖 Ed25519 设备密钥认证、拒绝冒领与重放、身份撤销、离线/已撤销设备删除、共享登记凭据重置（新设备旧凭据被拒、已绑定设备不受影响）、管理密码重置（旧会话与旧密码失效、新临时密码强制改密）、单一接入连接串解析与格式化、跨平台常驻服务安装与卸载（`systemd` / `launchd` / `schtasks`）、服务端客户端程序分发与一键安装脚本、TCP 双向流与半关闭、UDP 多来源 8192 字节回包、配置切换与端口冲突保留原配置、设备上线自动探测与手动目标探测、反向代理客户端 IP 识别、来源 IP / CIDR 白名单放行与拦截、未知控制请求返回 `unsupported_message`、代表性负载、一键升级自动拉取官方发行包及单进程升级实际文件替换与重启版本确认，以及真实 Chromium 桌面与 390px 窄屏界面验收。
- **Linux amd64（tyk1，139.180.203.137）**：交叉编译 `client.test` 与 `server.test` 上传至隔离目录原生执行通过，包含三个来源的 8192 字节与 65507 字节最大 UDP 数据报回包验证，测试结束后清理全部临时文件与监听。

## 功能与证据

| 验收范围 | 结果与证据 |
| --- | --- |
| 双程序与前端嵌入 | 前端从源码构建，服务端嵌入管理页面；客户端依赖查询不含 SQLite 或 `internal/webui` |
| 单端口与接入信任 | TCP 端口上 HTTP/TLS 分流；单一接入连接串（`tq://<credential>@<host>:<port>`）、环境变量解析、`-service install/uninstall` 常驻管理及服务端分发客户端与一键安装脚本；共享登记凭据重置、服务端证书公钥指纹、Ed25519 设备密钥挑战签名与能力校验；重复在线与已撤销身份明确拒绝 |
| 设备与 RTT | 独立密钥身份持久化、断线重连、离线/已撤销设备删除与关联隧道清理；真实连接测量心跳 RTT，离线清空实时值 |
| TCP 数据路径 | 无状态 `dial` 原语建立逻辑流，支持双向传输、半关闭、并发连接、修改目标保留已有连接、启停和删除清理 |
| UDP 数据路径 | 基于 Yamux 逻辑流与 2 字节长度前缀完成三个来源 8192 字节及 Linux 下 65507 字节最大数据报回包；会话空闲清理；修改目标后旧来源保持原会话，新来源拨号新目标 |
| 配置、探测与白名单 | 手动/自动端口持久化、八路并发分配无重复、组合协议绑定失败释放资源、同端口切换协议、更新占用端口拒绝修改并保留原监听；设备上线与保存后自动探测目标连通性，支持来源 IP / CIDR 白名单过滤 |
| 服务端恢复 | 重启保留身份、管理员与端口；设备重连自动恢复已启用隧道监听、异步探测目标并尊重停用状态 |
| 登录与 API | 临时密码、首次强制改密、`-reset-password` 管理密码重置、哈希保存、按客户端 IP 登录限流（单一来源超限不影响其他来源）、会话退出、跨来源写入拒绝、反向代理客户端 IP 识别；API 错误不回退为 SPA |
| 1.0.0 前加固 | 接入握手严格校验 ALPN `tunnelquay/1`（无 ALPN 的 TLS 探测被立即关闭）；服务端 `-service install/uninstall`（systemd / launchd / schtasks 命令与配置内容）；`DELETE /api/connections/{id}` 主动断开并写入历史；`DELETE /api/releases/{version}` 清理缓存并在进行中任务引用时返回 409 |
| 管理页面 | 实际 Chromium 检查登录、改密、深浅主题切换、设置（自动填充接入地址与重置凭据，自定义确认弹窗）、设备重命名/单引号接入命令/一键安装脚本/Windows PowerShell 命令/系统服务命令/systemd 配置/撤销/删除、隧道创建（快捷预设、克隆与一键填入当前 IP）/编辑/启停/主动探测、隧道与连接右侧详情抽屉、当前/历史筛选与重置、升级入口；桌面与 390px 窄屏检查无横向溢出与脚本错误 |
| 历史与统计 | 来源、当时目标、名称快照、流量与起止信息；分页和筛选在数据库执行；删除隧道后历史保留；清理超过 7 天的结束记录，恢复时标记异常中断记录 |
| 升级成功 | 支持发起升级时自动拉取并缓存官方发行包；构建真实的前后两个测试客户端，签名清单、压缩包和二进制校验后实际替换运行中文件，退出码 0；人工重新启动后恢复原身份，服务端核对实际版本确认完成；重复任务不再次安装 |
| 升级失败 | 签名错误、平台不匹配、损坏归档拒绝；文件流提前结束和包内容损坏时，任务失败且原进程继续运行 |
| 发布工具 | 正确版本和中文日志校验；错误标签、缺少日志的 bump、缺少私钥的正式构建均拒绝；ZIP/TAR 内容与执行权限测试通过；独立验证 Ed25519 签名和全部附件校验值 |

测试入口为 `internal/server/*_test.go`、`internal/client/identity_test.go`、`internal/store/store_test.go`、`internal/protocol/protocol_test.go`、`internal/transport/identity_test.go`、`internal/update/package_test.go`、`scripts/release/main_test.go` 和 `web/e2e/admin.spec.ts`。

## 构建与平台范围

| 系统 / 架构 | 客户端构建 | 服务端构建 | 原生运行 |
| --- | --- | --- | --- |
| macOS arm64 | 通过 | 通过 | 全量单元与集成测试、负载、实际替换升级、Playwright 浏览器验收通过 |
| Linux amd64 | 通过 | 通过 | tyk1 原生运行客户端与服务端测试套件（含 65507 字节最大 UDP 报文回包）通过 |
| Windows amd64 | 通过 | 通过 | 重构前已验证，待 CI 或 Windows 环境复跑 |
| Linux / macOS / Windows 其他架构 | 通过 | 通过 | 交叉编译通过 |

## 代表性负载

`TestRepresentativeLoad` 在同一测试进程中运行服务端、5 个客户端、20 条 TCP 隧道与 20 路并发连接，单连接发送约 4 MiB 并接收等量回包，合计约 160 MiB，随后执行 100 次新连接首字节延迟采样，并验证删除隧道后活动连接与 goroutine 回收至基线范围。资源上限与队列策略见 [设计文档](design.md#资源边界)。

## 仍待外部环境或授权完成

- 维护者离线生成并配置正式签名材料，步骤见 [版本与发行](development.md#版本与发行)。
- 获得推送和发布授权后，将提交推送到远端 `main` 分支，验证三系统 GitHub Actions 原生测试矩阵，并从 `v1.0.0` 标签执行正式 Release 工作流。
