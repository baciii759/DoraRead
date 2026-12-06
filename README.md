# DoraRead

Markdown 与 PDF 阅读、批注和 AI 对话工具，提供 macOS、Windows App 和 Web 版。文件正文、评论、书签和阅读设置保存在 CVM 的 SQLite 数据库中，各端登录同一账号后使用同一份数据。个人文档和数据库不进入 Git 仓库。

## 开始阅读

- Web：访问部署时配置的 `DORAREAD_ORIGIN`。
- Mac App：`release/mac-arm64/DoraRead.app`，适用于 Apple 芯片 Mac。
- Windows App：运行 `release/DoraRead-Windows-Setup-2.5.0.exe` 安装，支持 Windows 10/11 x64。
- 当前部署的登录信息位于本机 `private/登录信息.txt`。凭据不会打进安装包或 Web 静态文件。

![Markdown 阅读与选区批注演示](docs/screenshots/doraread-light.png)

App 从不入库的本机配置读取 HTTPS 服务地址。迁移后的本机已保存登录会话；在其他 Mac 或浏览器首次使用时，需要登录。

## MCP 接口

DoraRead 通过 Model Context Protocol 暴露资料库，供 Claude、Codex 等 MCP 客户端拉取文档。端点位于 `DORAREAD_ORIGIN` 下的 `/mcp`（Streamable HTTP，JSON-RPC）。

- 工具：`list_documents` 列出全部文档，`get_document` 按 id 拉取 Markdown 或 PDF 解析正文，`search_documents` 在名称、标题与正文中搜索。
- 会话：`list_ai_conversations` 查找会话，`get_ai_conversation` 获取指定会话的全部原始问答、思考、引用和附件资源，不受界面 100 轮分页及模型摘要影响；`get_ai_turn_context` 通过 DoraEval SDK 查询一轮实际请求及错误链路。附件原件可通过 `resources/read` 读取。
- 鉴权：登录后访问 `GET /api/mcp/token` 获取长期 Bearer Token，也可直接使用浏览器会话 Cookie。
- 在客户端中配置为远程 HTTP 服务器，URL 填 `https://你的域名/mcp`，请求头带 `Authorization: Bearer <token>`。

## PDF 阅读与书库

点击左侧「我的书库」，在内容区查看全部文档，包括已移出最近阅读的文件。支持按名称或标题搜索、按 Markdown / PDF 筛选，以及按最近阅读、修改时间或名称排序。

打开 PDF 后，原件和解析文字一并保存在 CVM 数据库中。支持翻页、缩放、适宽、适页、旋转、PDF 目录、页码恢复、文字搜索、选区评论、高亮、书签和 AI 提问；没有文字层的页面可添加页注和页书签。下载或导出 PDF 时保留原始文件。

「可编辑解析稿」将提取文字转换为关联的 Markdown 文档，用于源文编辑、AI 新增问题和补充已有问题。解析稿可返回原件，修改不会重排或覆盖 PDF。文字提取按 PDF 的文字层顺序处理，复杂表格、多栏和公式不保证还原为原版 Markdown 结构。扫描件可阅读，但搜索、划词和解析稿需要先通过 OCR 获取文字；当前不内置 OCR。受密码保护的文件仅在当前读取时使用输入的密码。

## 手机阅读

在手机浏览器打开同一个 Web 地址，使用原账号登录。手机和平板窄屏使用底部的「书库、目录、阅读、旁注、AI 对话、设置」导航。书库、旁注和 AI 对话以面板展开，点击关闭、遮罩或「阅读」返回正文；选择目录标题、书签或评论引文后会定位到正文。

长按正文并调整选区后，底部浮动工具提供评论、AI 提问、书签和复制。评论与回复自动同步；编辑源文后点击「保存」同步正文。手机上的面板开关仅影响当前页面，不会改动桌面端的侧栏和旁注设置。横屏、屏幕安全区及可视区域变化均有适配；表格和代码在各自区域横向滚动。

## 对选中文字提问

在右侧「旁注 / AI 对话」页签或顶部「AI 对话」入口中开始会话。选中文字后点击划词工具的「提问」，会将选区引用加入当前文档的对话；选择新的段落可以继续追问，每轮保留各自的引用。默认只发送该选区和少量前后文，参考范围可切换为文档全文；没有选区时直接结合全文提问。回答优先依据当前资料；资料未覆盖时会明确标注，并像普通对话助手一样使用通用知识补充，不会把通用知识伪装成原文或虚构引用；通用知识也不足以可靠回答时则如实说明。

直接输入「新增二级标题 MCP」「把这段改短」这类指令时，Agent 会先判断是回答问题还是修改文档。修改请求在对话流中展示判断与生成过程，模型只返回最小编辑补丁，由服务端应用到当前草稿；修改后的正文以绿色标出改动，确认后才写入并同步，撤销后恢复原文，也可以继续输入要求多轮调整。待确认期间仍可正常提问。

对话按文档和独立会话保存到 CVM 的 SQLite 数据库，桌面端和 Web 共用记录，包含在资料库备份中。每个会话先显示最近 100 轮，可加载更早记录；模型按窗口预算携带当前会话的全部历史，接近上限时摘要较早内容，并支持明确选择仅裁剪。模型选择旁的圆环可查看当前用量和待发送内容；每轮下方的「上下文与调用日志」通过 DoraEval SDK 读取当时的请求与错误链路。详细策略见[会话上下文说明](docs/conversation-context.md)。收起侧栏、切换「旁注」或另开会话时，当前回答会继续生成；点击「停止生成」后保留已收到的回答。尚未同步的记录和输入草稿保留在本机，连接恢复后重试同步。

- 「存为旁注」将问题和回答挂到对应引用上，和普通评论一样保存到 CVM。
- 侧栏右上角的「展开提问窗口」保留独立窗口形式，支持「加入源文草稿」，在文末加入引用、问题和回答，检查后点击「保存」同步；只读指南可保存旁注。
- 停止或中断的回答标为未完成，复制、保存和重新打开时仍可查看。
- 「补充到文档」结合全文整理完成的回答，支持智能归类、新增问题和补充已有问题。整理范围可选择整个会话或仅当前这一轮，单轮模式不会混入其他历史问答。生成结果会严格校验 JSON 字段、目标章节、标题、摘要、Markdown 结构、代码块与公式；不合格结果会携带具体问题自动打回模型修正，最多三次。先检查目标章节与新增片段，再点击「保存补充」同步；连续编号的问题会按原顺序重新编号。原文有未保存草稿或版本冲突时，不会覆盖正文。

### 会话历史

侧栏标题右侧的「新建会话」用于另开话题，不会携带其他会话的问答、附件或旁注引用。「会话历史」可查看当前文档或全部文档的记录，按标题、问答内容和文档名称搜索，并支持重命名、归档和恢复。选择其他文档的会话后，会打开对应文档并恢复该会话。

旧版按文档保存的问答会迁入该文档的默认历史会话，原问答 ID、正文和引用快照保留。旧版未发送草稿在首次打开默认会话时恢复。新会话根据首问自动命名；重命名后保留手动名称。归档只改变历史列表分类，不删除问答或附件。展开窗口中的新问答同样会保存到所属会话。

模型返回推理内容时，回答上方会显示可折叠的「思考过程」：生成中自动展开并实时更新，回答结束后可收起，并随会话记录保存。

上游返回 token 用量时，回答标题旁会显示前缀缓存命中率（`cached_tokens / input_tokens`），悬停可查看实际缓存与输入 token 数。缓存率随该轮问答保存，刷新页面或换设备后仍会恢复；上游未返回缓存字段时不显示百分比，也不会用 0% 冒充有效数据。

### 多模态与旁注引用

点击「添加附件」、向输入框粘贴图片，或将文件拖入 AI 侧栏，可上传 PNG、JPEG、WebP、PDF、ZIP，以及 MP3、WAV、M4A、OGG、FLAC、WebM 音频。每轮最多 8 个附件，不限制合计大小；单文件默认上限为 512 MiB，可用 `DORAREAD_MAX_ATTACHMENT_BYTES` 调整。图片和 PDF 交给模型读取；音频先转写为文字再参与问答。ZIP 在服务端按白名单解析，拒绝上级路径，只提取文本文件（解压后 256 MiB、2000 个文件、192 KiB 提取文本上限），二进制和依赖目录仅列名；压缩包原件仍可下载。消息中的网页链接由服务端抓取正文后注入上下文，GitHub / Gitee 仓库优先读取 README；仅支持 http/https，内网与回环地址会被拒绝，单页上限 48 KB。附件只在上传后的当轮请求中发送，文档修改也会读取当轮附件内容。后续追问保留历史文字问答和附件名称说明，不自动重发附件，也不计入后续请求的媒体预算；需要再次分析时，请重新添加附件。

附件存入 CVM 数据库，并随问答保存到对应会话；历史问答中的附件可下载。切换到其他会话时不会自动携带原附件。上传后移除附件表示将它移出当前输入，不会删除历史记录引用的文件。数据库备份包含会话元信息和附件原文件。

旁注卡片上的「引用 AI」可以引用整条讨论，消息菜单中的「引用到 AI」可以引用单条评论或回复。输入区显示引用作者和内容，发送时同时附带原文引文。旁注在引用后被编辑或删除时，会提示重新引用；已保存的历史问答仍保留当时的引用快照。

### 配置 AI MCP

在「阅读设置 → AI MCP」或对话输入区的「MCP → 管理 MCP」中添加远程 Streamable HTTP / SSE 服务，也可导入含 `mcpServers` 的 JSON 配置。stdio 配置需要先部署为远程端点。接入 DoraEval 后，DoraRead 从「4D Pocket → MCP Servers」读取远程服务和工具目录。在 DoraRead 新建、编辑、删除服务或刷新工具，会同步更新该目录。DoraRead 填入的授权头和 URL 查询参数加密保存，并绑定到原服务地址。

每轮最多选择 8 个服务。发送时通过 MCP SDK 发现工具，模型按需生成结构化工具计划，应用执行工具后将结果交给回答或文档修改流程。界面显示连接和工具进度；调用可随回答一起停止。最多执行 8 次工具调用，重复调用会终止，完整链路和错误通过 DoraEval SDK 上报。工具资料会重新纳入上下文预算，文档修改仍需预览并确认。

「添加 Context7」使用官方端点 `https://mcp.context7.com/mcp` 并测试工具发现。如服务要求 API Key，可在授权头中填写自己的凭据。

### 配置 AI Skill

在「阅读设置 → AI Skill」或对话中的「管理 Skill」中，新建、编辑、导入或删除规则。可导入 32 KB 以内的 `SKILL.md`、Markdown 或文本文件，也可选择 ZIP。ZIP 可以将 `SKILL.md` 放在根目录或文件夹内，但必须只包含一个规则文件。导入先填入编辑区，确认后点击「保存 Skill」。

ZIP 文件上限为 5 MB，解压后合计不超过 2 MB、最多 128 个条目，其中 `SKILL.md` 仍限制为 32 KB 的 UTF-8 文本。仅读取规则文件，其余附件不会导入或执行，界面会显示被忽略的数量。声明 `disable-model-invocation: true` 的规则导入时默认按需选择。启用 DoraEval 时配置保存在 DoraEval；未启用时保留在 CVM 的 SQLite 数据库中。两种来源都不进入 Git。

「提问时默认选中」决定新提问窗口的初始选择，每次可选择最多 8 个 Skill，总规则不超过 64 KB。规则通过 Responses API 的 `instructions` 传递，提问与文档内容作为参考资料单独发送。接入 DoraEval 后，Skill 列表和规则以 DoraEval 为来源，界面中的新建、编辑和删除会直接写入 DoraEval；DoraEval 未配置或暂不可用时回退本机 SQLite 中的旧配置。全文提问与补充整理支持 512 KB 以内的文档；补充预览只生成新增片段，由应用按标题位置插入，确认后使用原有版本校验保存。

OpenAI 由 `integrations/openai-cvm-service/` 中的 CVM 服务调用 Responses API，DeepSeek 继续通过已有网关处理。密钥和订阅配置保存在 CVM 私有目录，不进入浏览器、安装包或 Git。两种 API 均可在 Mac 关闭后继续使用。

## 功能

- 文件：新建、打开和导入 Markdown 与 PDF、全部文档书库、多文件标签页、最近阅读、置顶，以及桌面端的拖放和文件定位。
- 阅读：标题目录、正文搜索、匹配项跳转、书签、阅读进度恢复和专注模式。
- 排版：浅色、深色、暖纸与跟随系统，支持字体、字号、行距和正文宽度设置。
- Markdown：CommonMark、表格、任务列表、删除线、自动链接、脚注、代码高亮、代码复制、KaTeX 公式和 Mermaid 图。
- 评论：选区引文、正文高亮、定位标记、回复、编辑、删除、解决与重新打开，支持跨段落选区。
- 源文：查看、编辑、保存和创建副本；版本冲突时保留草稿并提示检查。
- 导出：PDF、HTML、打印和批注 JSON。桌面端使用原生对话框；Web PDF 使用浏览器的「打印 → 存为 PDF」。
- 同步：文件正文、评论及回复、解决状态、书签、最近阅读和偏好设置共用远端资料库。

最近文件菜单、评论菜单和主菜单使用独立浮层，支持边缘避让、方向键和 Escape，不随列表被裁切，也不会因展开而增加列表滚动条。

## 同步行为

App 和 Web 打开文件后从 CVM 拉取正文及批注。源文需要点击「保存」或按 `⌘S` 上传；评论、回复和书签修改自动上传。页面可见时约每 2 秒检查远端变化，恢复到前台时也会检查。

桌面端导入的可写 Markdown 会保留与原文件的关联。App 运行期间，外部编辑器保存关联文件后会上传正文；App 关闭期间的本地变化会在下次启动时检查。Web 修改正文后，运行中的 App 会将更新回写到关联文件。原文件丢失时，仍可读取云端副本。

如果本地文件与云端从同一版本各自发生修改，App 会保留本地内容为草稿并提示冲突。源文草稿记录原始版本，过期草稿不能直接覆盖较新的云端正文；可检查后重新载入，或用「另存为」创建副本。独立新增的评论和回复由服务端合并，同一条内容的冲突会报告错误。

断网时，已打开页面中的未同步批注保留在当前设备，恢复连接后重试；源文草稿也在当前设备保留。未同步内容需要保留当前浏览器或 App 的站点数据。首次加载 App 和读取云端资料需要网络，暂不支持完整离线资料库。

评论通过「引文 + 前后文 + 文本位置」定位。原文修改后会重新匹配；无法匹配时保留评论并提示引文变化。

## 图片与文件限制

- 支持 PDF 原件（20 MB / 2000 页以内），文字提取上限为 8 MB。Markdown 和文本使用 UTF-8，扩展名为 `.md`、`.markdown`、`.mdown`、`.mkd` 和 `.txt`；单份正文上限为 20 MB。
- 桌面端导入时收集文档目录及其子目录中的引用图片。Web 导入时，需要同时选择 Markdown 和引用图片。每份文档最多导入 100 张、合计 20 MB 的图片。
- 支持 PNG、JPEG、GIF、WebP、AVIF、SVG、BMP 和 ICO；禁止上级目录及越界符号链接。
- 云端保留导入时上传的图片。后续新增或替换本地图片不会单独自动上传。
- 任务列表在阅读视图中只读，可在源文中修改。
- PDF 和 HTML 导出包含正文；评论与书签使用独立的 `.doraread.json` 文件导出，导入仍兼容旧的 `.folio.json`。公式导出使用 MathML，效果可能与阅读界面的 KaTeX 不同。
- 当前为单账号个人资料库，没有多人权限管理或逐字符协同编辑。

## 本地开发与验证

需要 Node.js 22.13 或更新版本，以及 Go 1.26 或更新版本。安装依赖并启动本地桌面开发模式：

```bash
npm ci
npm run dev
```

开发模式默认使用本地资料库。通过 `DORAREAD_DATA_DIR` 指定独立资料目录，可以避免与日常使用的数据混用。

编译服务端测试程序并运行检查：

```bash
npm test
npm run build
cd server
go test ./...
go build -buildvcs=false -o ../deploy/doraread-server-local .
cd ..
npm run test:e2e
```

验证覆盖 Node 单元测试、Go 服务端测试和界面测试。服务端用例包含 SQLite 迁移、历史版本保留、事务失败回滚、重启读取、图片复制与备份，以及 Skill 版本冲突、全文补充、编号顺延和中断处理。云端用例覆盖双向文件与评论同步、断网重连、源文冲突、服务重启、图片导入和关联本地文件回写。移动端覆盖触控选区、面板导航、横竖屏、短可视区域、AI 模型切换、停止生成和问答保存；菜单回归检查裁切、滚动尺寸、边缘避让与键盘操作。自动化测试使用临时资料库和模拟 AI 服务，不会修改正式资料或调用付费模型。

移动端测试使用 Chrome 触屏模拟和 Playwright WebKit。首次运行前执行 `npx playwright install webkit`。macOS 14 使用 Playwright 提供的冻结版 WebKit 与固定的兼容驱动，不能视为最新 Safari 或真实手机验收。

生成 App 并签名：

```bash
npm run package
```

生成 Windows 安装包：

```bash
npm run package:win
```

安装包输出到 `release/DoraRead-Windows-Setup-2.5.0.exe`。Windows 构建包含文件关联、开始菜单和桌面快捷方式；当前安装包未配置 Authenticode 证书，系统可能显示 SmartScreen 提醒。

当前使用本地 ad-hoc 签名，未配置 Apple Developer ID 签名和公证。打包前可将 `electron/cloud-default.example.json` 复制为 `electron/cloud-default.json` 并配置服务地址；后者已被 Git 忽略。本地 App 资料目录中的 `cloud.json` 可以覆盖打包配置。没有服务地址时使用本地模式。配置仅允许 HTTPS，回环地址可用 HTTP 进行开发。

线上验证与迁移脚本从 `DORAREAD_CLOUD_URL` 环境变量或本机 App 的 `cloud.json` 读取地址。仓库只提供示例地址，不包含实际部署地址。

## CVM 部署与运维

前端由 Vite 构建，Go 服务提供静态页面和 JSON API；Caddy 提供 HTTPS。Go 服务绑定 `127.0.0.1:4387`，公网入口为 80/443。两个 systemd 服务均启用开机启动和失败重启。

| 位置 | 用途 |
| --- | --- |
| `/opt/doraread/current` | 当前发布目录的符号链接 |
| `/opt/doraread/releases/` | 各次发布的二进制和静态文件 |
| `/var/lib/doraread/doraread.db` | 正文、历史版本、评论、书签、图片和阅读状态 |
| `/var/lib/doraread/account.json` | 账号认证配置，不进入仓库 |
| `/var/lib/doraread-caddy/` | TLS 证书和续期状态 |
| `/var/backups/doraread/` | 更新前的数据备份 |
| `/opt/doraread/Caddyfile` | 公网 HTTPS 配置 |
| `/etc/doraread/doraread.env` | 实际服务地址，仅保存在服务器上 |

首次安装前，将 `deploy/doraread.env.example` 复制到服务器的 `/etc/doraread/doraread.env`，填入实际的 `DORAREAD_ORIGIN` 和 `DORAREAD_HOST`，并设置文件权限为 `0600`。两个 systemd 服务通过 `EnvironmentFile` 读取配置；Caddy 模板使用 `{$DORAREAD_HOST}`，应用服务使用 `${DORAREAD_ORIGIN}`。

Caddy 自动申请并续期证书。`default_sni {$DORAREAD_HOST}` 用于兼容访问 IP 时不发送 SNI 的客户端。不要在更新静态文件时删除证书状态目录。

查看服务状态与日志：

```bash
systemctl status doraread doraread-caddy
journalctl -u doraread -n 80 --no-pager
journalctl -u doraread-caddy -n 80 --no-pager
curl -fsS "${DORAREAD_ORIGIN}/api/health"
```

### 主干自动发布

更新完成并通过相关检查后，通过 PR 自动合入 `main`。主干新提交触发 `.github/workflows/release.yml`：检查、构建网页和 Linux 二进制，再通过短期 GitHub OIDC 身份部署到 CVM。每次发布使用独立版本号和提交号，部署后同时检查资料库服务、OpenAI 服务和网页文件的构建提交。

服务器地址保存在 Actions 的 `DORAREAD_DEPLOY_HOST` 加密配置中。构建包不包含账号、密钥、订阅、用户文档或数据库。接收服务只接受本仓库主干的指定工作流；发布前备份整个资料目录，失败时回滚代码，保留当前数据库。

安装、信任配置、回执和恢复方式见 [主干自动发布说明](integrations/cvm-release-agent/README.md)。发布状态可在仓库 Actions 中查看，成功版本记录在 CVM 的 `/var/lib/doraread-deploy/current.json`。项目交付约定见 [AGENTS.md](AGENTS.md)。

### 手工应急更新

常规更新使用主干发布流程。手工跨平台构建不依赖远端 Node.js 或 glibc 更新：

```bash
cd server
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -buildvcs=false -trimpath -ldflags='-s -w' -o ../deploy/doraread-server .
cd ..
COPYFILE_DISABLE=1 tar -czf deploy/doraread-web.tar.gz dist examples deploy/Caddyfile deploy/doraread.service deploy/doraread-caddy.service deploy/update-remote.sh deploy/ai.json
```

上传 `doraread-server` 和 `doraread-web.tar.gz` 到 CVM 的 `/tmp/` 后，在 CVM 执行本项目的 `deploy/update-remote.sh`。更新脚本先准备新目录，再停服务并备份数据，切换目录后重新启动并检查健康状态。更新失败时恢复旧发布目录；不要为代码回滚覆盖现有用户资料库。

### AI 连接

CVM 的 `/var/lib/doraread/ai.json` 指向本机双 API 网关。网关分别处理 DeepSeek 和 OpenAI；OpenAI 使用独立的 CVM 服务，必要时通过仅监听本机的订阅代理出网。两种 API 均可在 Mac 关闭后继续使用。`/api/ai/models` 和 `/api/ai/ask` 要求登录，提问接口还检查文档版本、模型、输入长度和并发数量。生成过程中不持有资料库锁；关闭请求会向上游传递取消操作。

### DoraEval

DoraRead 可选接入同机 DoraEval。在 `/etc/doraread/doraread.env` 设置 `DORAEVAL_BASE_URL` 后，阅读、Agent 路由、文档修改和全文补充的系统提示词从 DoraEval Prompt 获取，Skill 列表从 DoraEval 读取并写回，AI 请求会上报包含 `AGENT`、`TOOL`、`RETRIEVER`、`LLM` Span 的 Trace。聊天窗口通过单个 `/api/ai/agent` 请求执行 Agent Loop：`route_question` 作为主 Agent 的 Tool 判断回答或改稿，随后在同一 Trace 中继续执行，不再产生独立的路由 Trace。流式回答完成事件中的输入、输出 token 会写入对应 LLM 或 Tool Span，DoraEval 据此汇总 token 并估算 cost。Prompt 和 Skill 默认缓存 60 秒，可用 `DORAEVAL_CACHE_TTL` 调整；DoraEval 不可用时使用代码内置提示词和本机旧 Skill，避免对话完全中断。

产品和代码仓库已改名为 DoraRead，但 DoraEval 的 `service name`、标签、Trace 名称、属性键和 Prompt slug 继续沿用 `folio-reader` / `folio-*` 稳定标识。它们用于串联存量 Trace、评估器、看板和托管 Prompt，不应随品牌名变化。只有显式设置上面的 `DORAEVAL_*_PROMPT_SLUG` 时才切换到其他 Prompt。

首次接入可运行一次 `doraread-server -data /var/lib/doraread -sync-doraeval`。该命令只创建缺失的托管 Prompt，并将本地旧 Skill、MCP 服务及已发现的工具复制到 DoraEval。迁移保留 MCP 服务 ID，已有会话可继续使用。上报服务名固定为 `folio-reader`，Agent 版本使用当前发布版本与提交号。DoraEval 需要的变量见 `deploy/doraread.env.example`。

### Jev 路由

在 `/etc/doraread/doraread.env` 设置 `JEV_API_KEY` 后，`route_question` 优先调用 EdgeOne Makers 的 Jev（`@makers/jev`）做回答/改稿决策。Jev 只支持 `/v1/systemone` 结构化判断，不进入聊天模型列表，也不参与最终回答生成；请求失败、超时或返回无效选项时自动回退到原 LLM 路由。可用 `JEV_BASE_URL` 和 `JEV_MODEL` 覆盖默认地址与模型别名。

新增的 [CVM OpenAI 服务](integrations/openai-cvm-service/README.md) 提供静态 Go 二进制、systemd 服务、每日订阅更新和节点自动切换。密钥、订阅 URL 和节点配置保存在 CVM 私有目录中。订阅更新先校验、热加载并测试出口，通过后才保存；失败时保留或恢复上一份可用配置。当前部署每天北京时间 04:00 更新订阅，每 60 秒检测节点。

仓库仍保留 Mac 桥接服务，用于本地开发或迁移回滚。`com.doraread.ai-bridge` LaunchAgent 调用 `integrations/openai-stream-service`，监听 `127.0.0.1:18788`，通过 SSH 转发到 CVM 的回环端口。桥接配置位于 `~/.config/doraread-ai-bridge/`，日志位于 `~/Library/Logs/doraread-ai-bridge/`。需要恢复连接时，先配置本机 `~/.config/openai-stream-service/api-key`，再提供 SSH 密钥和已核验的主机指纹文件：

```bash
npm --prefix integrations/openai-stream-service ci
DORAREAD_SSH_TARGET=deploy-user@your-server node scripts/install-ai-bridge.mjs /path/to/ssh-key.pem /path/to/known_hosts
```

安装脚本将 SSH 密钥副本保存在权限为 `0700` 的配置目录中，密钥文件权限为 `0600`。SSH 目标写入同一私有目录的 `config.json`，不硬编码在脚本中。第三个参数可以指定已有 `openai-stream-service` 目录。恢复桥接服务后，还需将网关的 OpenAI 上游改回对应转发端口；不要覆盖 DeepSeek 设置。

## 数据与迁移

本机资料目录为 `~/Library/Application Support/DoraRead/`。首次启动会把旧版 `墨读 Folio` 目录复制过来，并保留原目录作为迁移回滚来源：

- `cloud.json`：服务地址与本地文件关联，不含密码。
- `cloud-auth.json`：迁移时生成的一次性会话，首次启动后删除。
- Electron 站点存储：登录 Cookie、未同步批注和源文草稿。
- `library.json` 及 `.bak`：迁移前的本地资料库，保留用于恢复；云端模式的批注以 CVM 为准。

迁移使用 `node scripts/migrate-cloud.mjs`，需要先退出旧 App。脚本读取 `private/cloud-account.json`，备份本地资料和正文，再上传文件、完整评论、书签、最近阅读和设置。上传后回读比较正文与批注，不匹配时停止，避免直接覆盖已有云端修改。迁移结果记录在 `private/cloud-migration.json`，本地备份位于 `backups/local-*/`。

迁移完成后使用以下命令验证已打包 App 和真实 Web 服务：

```bash
node scripts/verify-cloud.mjs
```

验证使用临时桌面资料目录，确认默认 HTTPS 地址、身份认证、迁移评论和菜单滚动尺寸。`scripts/smoke-packaged.mjs` 保留用于旧版纯本地 App，不能替代云端验证。

服务端唯一的文档存储为 `/var/lib/doraread/doraread.db`。升级时若该文件不存在，会先 checkpoint 旧 `folio.db` 的 WAL，再复制为 `doraread.db`，旧文件保留用于回滚。`documents` 表保存文档元信息和完整批注状态，`document_versions` 表保存按 SHA256 标识的正文历史，`document_assets` 表保存图片，`library_state` 表保存最近阅读、设置和设备会话。正文与批注通过同一个 SQLite 事务提交，启用 WAL 和完整同步。

升级时自动读取旧 `library.json` 和文档目录，将所有正文版本、图片及批注一次性迁入数据库。只有完整迁移成功后才提交，失败时保留原始文件以便修复重试；数据库已经初始化后，不再从旧 JSON 恢复或覆盖数据。核对迁移结果后，可把旧文件归档到服务器备份目录。

登录后可访问 `/api/backup` 下载从数据库导出的当前正文、图片和资料库 ZIP。完整恢复还需要服务器上的 `account.json`；操作系统级备份应先停止服务后备份整个 `/var/lib/doraread/`，或使用 SQLite 在线备份接口，不能在运行中只复制 `doraread.db` 而遗漏 WAL。

## 项目结构

```text
electron/       原生窗口、文件关联、菜单、IPC 和本地资料库
src/cloud/      登录与跨端同步桥接
src/components/ 阅读器、侧栏、评论与设置
src/lib/        Markdown 渲染、选区定位与导出
server/         Go 资料库、认证、版本检查与合并
deploy/         Caddy、systemd 和更新脚本
integrations/   随仓库提供的 OpenAI 流式服务源码
examples/       使用指南、语法示例与资料说明
tests/          单元、桌面、Web 同步与菜单回归测试
scripts/        构建、签名、迁移与线上验证
```

Markdown 渲染内容经过清理。桌面主窗口启用沙箱和上下文隔离，仅允许可信云端来源调用限定的原生接口。API 使用登录认证、HttpOnly Cookie、Origin 与请求头校验，正文和图片接口均要求登录。
