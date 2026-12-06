# 源码来源

本目录复用用户已有 `openai-stream-service` 项目中的流式服务实现，供 DoraRead 的 AI 桥接调用。

- 来源项目：`openai-stream-service`。
- 来源提交：`5b63dece02b0e38dd9b5cf90d415791d6a25251a`。
- 包含范围：服务端、模型切换页面、输入处理、依赖清单和自动化测试。
- 更新方式：先在来源项目验证，再同步本目录的源码；本目录不包含依赖安装目录、账号、密钥、日志或用户输入记录。

在 DoraRead 仓库根目录执行 `npm --prefix integrations/openai-stream-service ci` 安装依赖。AI 桥接的配置与启动方式见根目录 README。
