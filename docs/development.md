# 开发与部署

本文说明开发、运行、验证和发行操作。历史验证结果与环境限制统一见 [验收记录](verification.md)。所有命令在仓库根目录执行。

## 开发

Go 版本要求见 [go.mod](../go.mod)，前端依赖见 [web/package.json](../web/package.json) 与 [锁文件](../web/pnpm-lock.yaml)。Node 与 pnpm 版本沿用 [CI 配置](../.github/workflows/ci.yml)。程序发布版本以 `web/package.json` 为唯一来源，普通 `go build` 显示 `dev`；发行工具读取该版本并注入版本、提交和发行公钥。

源码构建命令见 [README 从源码开始](../README.md#从源码开始)。前端构建产物输出到 `internal/webui/dist`，构建服务端前必须先生成该目录；生成产物不提交。

执行 `go run ./cmd/tunnelquay-server -listen 127.0.0.1:7000` 查看管理端。开发前端可执行 `pnpm --dir web dev`，API 代理到本机 7000 端口。

## 前台运行

服务端与客户端启动命令见 [README 从源码开始](../README.md#从源码开始)，完整参数与默认值见 [服务端入口](../cmd/tunnelquay-server/main.go) 与 [客户端入口](../cmd/tunnelquay-client/main.go)（或执行 `-h`）。忘记管理密码时可执行 `./bin/tunnelquay-server -data-dir data/server -reset-password` 生成新临时密码。客户端可通过 `-service install -connect 'tq://...'` 安装并启动系统常驻服务（Linux `systemd`、macOS `launchd`、Windows 计划任务），或通过 `-service uninstall` 卸载；服务端同样支持 `-service install -listen :7000 -data-dir /opt/tunnelquay/data` 与 `-service uninstall`（Linux 需 root，数据目录转为绝对路径写入服务配置）；多客户端实例需通过 `-data-dir` 指定各自的身份目录。进程收到中断或 SIGTERM 后清理退出。开放接入和业务映射端口由用户自行配置防火墙。

Web 反向代理转发 HTTP 到服务端监听端口，保留 Host，并在 HTTPS 入口设置 `X-Forwarded-Proto: https` 与 `X-Forwarded-For`（或 `X-Real-IP`）。客户端直连公网 IP 或域名和接入端口，不经过 HTTP 反向代理。未保存客户端接入地址时，默认由当前请求主机名与服务端监听端口推导；若经反向代理访问且浏览器域名不能直接用于客户端 TCP 接入，需在设置中保存客户端直连的 `主机:端口`。

备份时先停止服务端，再复制完整数据目录（包含 SQLite、`identity.json`、发行包缓存与启用站点后生成的 `acme/`）。`acme/` 保存站点证书、私钥和 ACME 账户，服务端身份文件丢失会使现有接入凭据失效。恢复时使用同一目录。客户端升级和重启保留完整身份目录（包含 `device-key.pem` 私钥）。备份需按私钥保护。

## 发布 HTTPS 站点

首次启用前备份服务端数据目录和 Nginx 配置。新版会自动迁移数据库；如需回到旧二进制，请同时恢复升级前的数据库备份。

1. 将 `*.apps.example.com` 的 A 记录指向公网 Nginx。发布 AAAA 时，确认该 IPv6 地址的 TCP 80 和 443 也能到达同一入口。以下示例域名均需替换为自己的域名。
2. 在 TunnelQuay 的“设置 → HTTPS 站点入口”填写 `apps.example.com`，保存本机 HTTPS 和 HTTP 验证端口。后缀留空时入口停用。两个入口都绑定在服务端的 `127.0.0.1`，Nginx 需能访问同一网络命名空间的回环地址。
3. 将 [Nginx 配置示例](examples/nginx-sites.conf) 合并到现有配置。确认 Nginx 具备 `stream`、`stream_ssl_preread` 和 `http_realip` 模块。公网 TCP 443 统一由 `stream` 监听，所有原有 HTTPS 虚拟主机改为本机共享的 `listen 127.0.0.1:9443 ssl proxy_protocol`，保留各自的域名、证书、权限和 `location` 规则。在这些虚拟主机共同生效的范围内配置 `set_real_ip_from 127.0.0.1` 与 `real_ip_header proxy_protocol`。使用 IPv6 时在公网入口补上相应的 IPv6 监听。
4. 在公网 HTTP 80 上，apps 子域名的 `/.well-known/acme-challenge/` 应保留 Host 和路径，代理到本机 HTTP 验证端口。把跳转 HTTPS 的 `return` 放在普通 `location /` 中，避免覆盖验证路径。保留其他域名原有的 HTTP、续期和跳转规则。执行 `nginx -t` 通过后按现有部署方式重载，先访问一个已有站点，检查证书、响应和来源 IP。
5. 进入“站点 → 新建站点”，填写前缀 `nas`，选设备和内网 HTTP 端口，也可手动填目标。保存后等证书状态变为“有效”，打开 `https://nas.apps.example.com`。在设备列表、站点列表和连接历史中分别检查设备状态、证书状态和来源。已有端口隧道可与新站点并行验收，确认登录、跳转、上传等实际业务正常后再释放原公网端口。

证书申请失败时，先核对域名解析、公网 80 和验证路径转发；站点页会显示 CA 返回的错误与重试时间。已建立 HTTPS 连接后返回 503 时检查设备状态，返回 502 时检查设备到内网 HTTP 服务的地址和端口。迁移入口端口时，先清空后缀保存，然后以原后缀和新端口重新启用，并同步调整 Nginx 上游。站点配置和磁盘证书会保留。

本地复验可执行 `go test ./internal/server -run TestSite -count=1`。设置环境变量 `TUNNELQUAY_TEST_NGINX` 为支持上述模块的 Nginx 可执行文件绝对路径时，`TestSiteACMELifecycle` 还会在临时目录启动 Nginx，用回环高端口验证文档样例的两个分支及 HTTP-01。测试使用本机 Pebble CA。

## 身份与撤销

设备密钥认证、身份撤销、离线设备清理与登记凭据重置的契约见 [信任边界](design.md#信任边界)。

私钥丢失或损坏时，使用新的客户端数据目录登记新身份，并在设备页撤销原身份；损坏私钥不会被程序覆盖。Unix 私钥文件按 0600 创建，Windows 应使用用户私有目录并保护目录 ACL。

## 行为验证

设备端口发现通过已认证的管理接口按需触发，能力与边界见 [设备端口发现](design.md#设备端口发现)。macOS 采集使用系统 `lsof`，需要该命令位于客户端运行环境的 PATH；普通用户可见端口范围受系统权限限制。无需为使用端口选择提升客户端权限，未显示的目标可手动填写；进程名称读取不到时不影响端点选择。

先完成前端构建，再执行 `go test ./... -timeout=5m` 与 `go vet ./...`。非 `-short` 测试会额外运行代表性负载（`TestRepresentativeLoad`）与实际客户端替换、退出、重启升级验证（`TestActualClientReplacementExitAndRestart`）。系统在发送阶段以 `EMSGSIZE` 拒绝 65507 字节 UDP 报文时，最大数据报子用例明确跳过，8192 字节用例仍执行。全部验证覆盖范围与平台记录见 [验收记录](verification.md)。

竞争检测需支持 CGO 的本机工具链；CI 命令为 `go test -race ./internal/... -short -timeout=3m`，`-short` 会跳过代表性负载与实际升级。

浏览器检查先构建两个程序到 `bin/`（Windows 使用 `.exe`），再执行 `pnpm --dir web exec playwright test`。测试自行启动临时服务端、客户端和本地 TCP/UDP 目标，检查管理操作与真实转发。截图与失败跟踪位于 `web/test-results`，不提交。测试结束删除隔离数据。

慢链路回归默认跳过，也未接入 CI。在支持网络命名空间的 Linux 上，准备 `unshare`、`ip`、`tc`，完成前端构建后，以有权创建网络命名空间和配置 netem 的用户执行：

```sh
bash scripts/test-slow-link.sh transfer
bash scripts/test-slow-link.sh recovery
```

[脚本](../scripts/test-slow-link.sh) 在隔离网络命名空间中设置延迟、抖动、丢包和带宽限制。`transfer` 注入短时完全丢包，检查双向内容校验、传输期间管理操作与接入连续性；`recovery` 注入持续断网，检查旧连接中断、同身份恢复、尊重离线停用和重新启用后的新连接。数据量可由 `TUNNELQUAY_SLOW_BYTES` 调整，参数及默认值见脚本与 [测试](../internal/server/slow_test.go)。隔离回归不能替代公网复验。

## 客户端升级

在设备页打开“客户端升级”，选择设备。面板会自动查询官方可用版本；直接选择目标版本并发起升级时，若服务端尚未缓存对应平台的发行包，会自动从官方 Release 下载并验证签名后下发。也可展开“发行包”手动预下载，或导入对应的 `release-manifest.json`、`release-manifest.sig` 与客户端归档。缓存通过签名验证后才成为升级候选。

升级成功后客户端退出码为 0。使用 `-service install` 安装的常驻服务（或配置 `Restart=always` 的外部守护）会自动拉起新版进程；前台运行需手动再次执行原接入命令。新版启动失败需人工替换程序，保留身份目录。

发行工具将公钥注入构建变量 `github.com/Sanjeever/tunnelquay/internal/update.PublicKey`，配置来源见下节。普通开发构建没有该公钥，会拒绝远程升级验证。Windows 运行中的旧文件可能保留为隐藏的 `.tunnelquay-client.exe.old`，确认新版可用且旧进程退出后可人工清理。

缓存容量达到上限时，在“客户端升级 → 发行包”中清理不再使用的版本；有进行中升级任务引用的版本拒绝清理。容量与包大小限制见 [资源边界](design.md#资源边界)。

## 版本与发行

`node scripts/version.mjs print` 读取唯一版本来源。`node scripts/version.mjs check` 校验版本及中文日志，附加标签参数如 `v0.99.0` 时校验一致性。升级版本前先编写对应 `docs/releases/<version>.md`，然后执行 `node scripts/version.mjs bump patch`，也可指定 `minor`、`major` 或完整 SemVer。缺少日志时不修改版本文件。

完成前端构建后执行 `go run ./scripts/release -test-key -output bin/validation-release`，构建 [发行工具](../scripts/release/main.go) 中的平台矩阵，输出各平台客户端与服务端归档、清单、签名、校验文件与测试公钥标记。输出目录必须为空。执行 `node scripts/publish.mjs --check-test bin/validation-release` 校验测试附件。测试私钥只在构建进程内存中存在；这些附件不得作为正式发行包。

正式发行使用受保护的 GitHub Environment `release`，配置以下材料后，才可由获得授权的 `vX.Y.Z` 标签触发：

| 配置 | 含义 |
| --- | --- |
| Environment Secret `TUNNELQUAY_SIGNING_KEY` | Base64 编码的 64 字节 Ed25519 私钥，采用 Go Ed25519 私钥格式（32 字节种子加 32 字节公钥） |
| Environment Variable `TUNNELQUAY_PUBLIC_KEY` | 对应的 Base64 编码 32 字节公钥，构建时注入服务端和客户端 |

密钥由维护者离线生成并保存。私钥缺失、格式无效或与公钥不匹配时构建失败。[标签发布工作流](../.github/workflows/release.yml) 先核对标签、日志、主分支归属和同版本尚未公开，再从源码构建前端、运行测试、生成全部归档并签名。Windows 使用 ZIP，Linux/macOS 使用 TAR.GZ；附件包括 `checksums.txt`、`release-manifest.json` 和 `release-manifest.sig`。上传完整草稿并核对附件后才公开；已公开版本不覆盖。预发布版本标记为 Prerelease，不进入默认稳定升级候选。

原生测试与交叉构建矩阵以 [CI 配置](../.github/workflows/ci.yml) 为准；已执行范围与外部环境待办见 [验收记录](verification.md)。推送、标签、正式签名配置与公开 Release 按 [仓库授权约定](../AGENTS.md#git-与发布) 执行。
