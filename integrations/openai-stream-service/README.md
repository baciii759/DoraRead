# OpenAI 多模态流式服务

在输入框底部选择回复模型，再输入问题，或搭配图片、PDF 和语音一起发送。回复通过服务器发送事件（SSE）逐段显示。可以点击「停止生成」取消请求，也可以保留相同的输入，换一个模型再次发送。

每次提问独立处理。侧栏可回看本页最近 8 次提问及其附件，刷新后清空。浏览器会保存选中的模型，下次打开页面时恢复。

## 本地运行

使用 Node.js 22 或更高版本，在仓库目录安装依赖。

```sh
npm ci
```

服务启动时优先读取 `OPENAI_API_KEY`，也可以读取当前用户的 `~/.config/openai-stream-service/api-key`。文件只包含密钥本身，权限设为 `600`。要在 zsh 前台运行，可在当前终端输入密钥后启动。

```zsh
read -rs 'OPENAI_API_KEY?粘贴 API Key 后按回车：' && export OPENAI_API_KEY && echo
npm start
```

打开 [本机页面](http://127.0.0.1:8787/)。服务仅监听 `127.0.0.1`。默认端口为 `8787`，可用 `PORT` 修改。回复模型默认为 `gpt-5.4-mini`，语音转写模型默认为 `gpt-4o-mini-transcribe`，分别可用 `OPENAI_MODEL`、`OPENAI_TRANSCRIPTION_MODEL` 修改。配置变更在重启后生效。

## 流式接口

通过 `GET /api/models` 查询可选模型 ID 和默认模型。服务启动时从 OpenAI 项目目录筛选支持的回复模型。可以用逗号分隔的 `OPENAI_MODELS` 自定义候选列表，默认模型始终保留。目录读取失败时使用服务配置的候选列表。

向 `POST /api/chat` 发送 JSON 文本请求。`model` 可选，省略时使用服务端默认模型。回复模型按请求生效，语音转写单独使用 `OPENAI_TRANSCRIPTION_MODEL`。

```sh
curl -N http://127.0.0.1:8787/api/chat \
  -H 'Content-Type: application/json' \
  -d '{"model":"gpt-6.2-sol","prompt":"用一句话解释流式输出。"}'
```

带附件时使用 `multipart/form-data`。将下例中的文件名换成实际文件路径。重复使用 `files` 字段可组合多个附件。文字和附件至少提供一项。

```sh
curl -N http://127.0.0.1:8787/api/chat \
  -F 'model=gpt-5.4-mini' \
  -F 'prompt=结合图片、文档和录音，列出三个要点。' \
  -F 'files=@image.png' \
  -F 'files=@document.pdf' \
  -F 'files=@recording.wav'
```

| 输入 | 支持格式 | 处理方式 |
| --- | --- | --- |
| 图片 | JPEG、PNG、WebP | 按上传顺序将图片交给模型 |
| 文档 | PDF | 将原始文件交给模型读取文字和页面图像 |
| 语音 | MP3、WAV、M4A、OGG、FLAC、WebM | 先转写，再将转写文本与其他输入一起交给回复模型 |

每次最多 8 个附件，整个请求体上限为 20 MiB，包含文字和表单开销。附件在服务内存中处理，提交的内容会发送给 OpenAI。

成功连接后，响应类型为 `text/event-stream`。每个 `delta` 事件的 `text` 是新增文本，按顺序拼接即可。`done` 表示完成，其中的 `model` 为 OpenAI 返回的模型 ID，可能包含快照日期。

```text
event: delta
data: {"text":"你好"}

event: done
data: {"model":"gpt-5.4-mini-2026-03-17"}
```

流建立前的错误通过 HTTP 状态码和 `{"error":{"code":"…","message":"…"}}` 返回。流建立后的错误通过 `error` 事件返回 `code` 和 `message`。如果连接提前关闭且尚未收到 `done`，应保留已收到的文本，并将回复标为未完成。

## macOS 后台管理

在当前登录会话中，以本机用户的密钥文件启动后台服务。在仓库目录运行以下命令。

```sh
mkdir -p "$HOME/Library/Logs/openai-stream-service"
launchctl submit -l local.openai-stream-service \
  -o "$HOME/Library/Logs/openai-stream-service/service.log" \
  -e "$HOME/Library/Logs/openai-stream-service/service.err" \
  -- "$(command -v node)" "$PWD/server.js"
```

检查本地进程和模型配置。

```sh
curl -fsS http://127.0.0.1:8787/health
```

更换密钥文件后，重启当前后台服务。

```sh
launchctl kickstart -k "gui/$(id -u)/local.openai-stream-service"
```

停止后台服务后，可重新执行上面的后台启动命令。

```sh
launchctl remove local.openai-stream-service
```

运行 `npm test` 可离线检查混合输入、逐段返回、取消请求和错误处理。
