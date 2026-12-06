# CVM OpenAI 服务

这个 Go 服务承接 DoraRead 网关的 OpenAI 请求，使用 Responses API 生成流式回答。静态构建适用于没有 Node.js 运行时的 Linux 服务器。DeepSeek 继续由已有的双 API 网关处理。

支持文字、图片、PDF、音频转写、独立 Skill 指令、严格 JSON Schema 和思考强度。接口沿用原桥接服务的 `GET /health`、`GET /api/models`、`POST /api/chat`；回答以 `delta`、`done`、`error` SSE 事件返回。OpenAI 的思考摘要以 `reasoning` 事件返回。请求上限为 20 MiB，最多 8 个附件，并发上限为 2。音频转写在进程内缓存最近 32 项，重启后清除。

已有网关只接受 JSON 时，可配置 `dispatchListen` 和 `gatewayURL` 启用兼容入口。普通 JSON 请求和模型目录转发到已有网关，保留其默认模型与提供方元信息；OpenAI 的 multipart 附件请求直接交给本服务处理。当前部署使用应用入口 `127.0.0.1:18789`、已有网关 `127.0.0.1:18791` 和 OpenAI 服务 `127.0.0.1:18790`。DeepSeek 的附件能力仍由已有网关决定。

## 构建与验证

从仓库根目录执行：

```bash
go -C integrations/openai-cvm-service test -race ./...
go -C integrations/openai-cvm-service vet ./...
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go -C integrations/openai-cvm-service build -trimpath -o ../../deploy/doraread-openai .
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go -C integrations/openai-cvm-service build -trimpath -o ../../deploy/doraread-proxy-refresh ./cmd/refresh-proxy
```

二进制、密钥、实际订阅地址和节点配置属于部署资料，不应提交到 Git。

## 部署 OpenAI 服务

先确认服务器可以通过已授权的网络出口访问 `https://api.openai.com`。代理配置只应用于 OpenAI 服务，DeepSeek 保持原来的出口。

1. 将二进制安装到 `/opt/doraread/bin/doraread-openai`，权限设为 `0755`。
2. 将 OpenAI API Key 写入 `/var/lib/doraread/openai-api-key`，所有者设为 `doraread:doraread`，权限设为 `0600`。
3. 参考仓库中的 `deploy/openai-service.example.json` 创建 `/var/lib/doraread/openai-service.json`，所有者设为 `doraread:doraread`，权限设为 `0600`。需要代理时，增加 `proxyURL`，例如 `socks5h://127.0.0.1:17890`。支持 HTTP、HTTPS 和 SOCKS5 代理；上游 API 仍使用 HTTPS 并校验证书。
4. 将 `deploy/doraread-openai.service` 安装到 `/etc/systemd/system/`，执行 `systemctl daemon-reload`，再执行 `systemctl enable --now doraread-openai`。
5. 检查本机回环地址 `http://127.0.0.1:18790/health`，并用合成问题验证一次 `/api/chat`。
6. 备份已有网关的私有配置，把其中的 `openaiBridgeURL` 指向 `http://127.0.0.1:18790`。需要兼容入口时，将已有网关的 `listen` 改为 `127.0.0.1:18791`，并在 OpenAI 服务配置中设置 `dispatchListen` 为 `127.0.0.1:18789`、`gatewayURL` 为 `http://127.0.0.1:18791`。随后重启网关和 OpenAI 服务，保持应用原有的网关入口。保留 `deepseekKey`、`deepseekBaseURL` 和默认模型设置。
7. 分别验证 OpenAI 和 DeepSeek。验证通过后，停用 Mac 上旧的 AI 桥接，再验证一次 OpenAI，确认请求已完全由 CVM 处理。

服务启动时会尝试读取 OpenAI 模型目录，目录不可读时保留配置中的模型。`/health` 反映进程状态和当前请求数，不保证上游 API 可用。上游错误不会输出密钥或上传内容。

## 订阅更新与节点切换

需要订阅代理时，使用官方 [Mihomo](https://github.com/MetaCubeX/mihomo/releases) 二进制，并核对官方发布页的 SHA256。将节点配置放在 `/var/lib/doraread/ai-proxy/config.yaml`，目录权限设为 `0700`，配置权限设为 `0600`，所有者均为 `doraread:doraread`。订阅仅用来导入符合筛选条件的节点；订阅中的监听端口、规则、DNS、控制器和其他全局配置不会覆盖本地配置。

本地 Mihomo 配置需要满足以下条件：

- 代理端口使用 `127.0.0.1:17890`，关闭局域网访问和 TUN。
- 控制器使用 `127.0.0.1:19091`，设置私有随机 `secret`。
- 出站规则使用 `MATCH,DORAREAD-OPENAI`，首次启动前填入订阅中的可用节点。
- 使用 `deploy/doraread-ai-proxy.service` 启动代理，并确认 OpenAI 出口可用。

参考 `deploy/proxy-subscription.example.json` 创建 `/var/lib/doraread/ai-proxy/subscription.json`，填入实际订阅地址。该文件包含凭据，权限必须为 `0600`。节点名称由 `nodePattern` 筛选；当前刷新工具支持 VMess、VLESS、Hysteria2、Shadowsocks、Trojan 和 TUIC 节点。订阅必须返回含 `proxies` 的 Clash YAML，可通过 `clash.meta` User-Agent 请求。

将刷新二进制安装到 `/opt/doraread/bin/doraread-proxy-refresh`，再安装仓库中的刷新 service 和 timer：

```bash
systemctl daemon-reload
systemctl start doraread-proxy-refresh.service
systemctl enable --now doraread-proxy-refresh.timer
systemctl list-timers doraread-proxy-refresh.timer
```

定时器每天按服务器时区的 04:00 执行；当前部署的服务器时区为 `Asia/Shanghai`，对应北京时间 04:00。`Persistent=true` 会在服务器错过计划时间后补跑。更新时间和节点数量写入私有的 `last-update.json`。失败原因可通过 `journalctl -u doraread-proxy-refresh.service` 查看，日志不会包含订阅 URL 或节点凭据。

刷新流程先下载和筛选节点，再运行 Mihomo 配置校验，通过控制器热加载候选配置。只有确认代理能够访问 OpenAI 后才保存新配置，并把上一份配置保存为 `config.yaml.previous`。下载失败、配置无效、候选节点均不可用或保存失败时，会保留或恢复原配置。下载先尝试直连，失败后尝试当前代理。

节点组使用 `fallback`，每 60 秒检测一次 `https://api.openai.com/v1/models`，只有返回未登录预期的 `401` 才视为可用。当前节点失效后，按顺序选择可用节点。检测不使用 API Key，也不调用付费生成接口。正在传输的回答若因节点断线而中断，仍保留已收到的部分，需要重新提问后才能继续生成。

回滚时，先检查 `config.yaml.previous` 的内容和权限，再将其恢复为 `config.yaml`，重启 `doraread-ai-proxy` 并重新验证 OpenAI。代码回滚不需要恢复 DoraRead 文档数据库。

代理行为参考 [Mihomo 自动回退](https://wiki.metacubex.one/config/proxy-groups/fallback/) 和 [代理组健康检查](https://wiki.metacubex.one/config/proxy-groups/)。
