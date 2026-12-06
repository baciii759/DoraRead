# 主干自动发布

`main` 的新提交触发 `.github/workflows/release.yml`，检查通过后构建并发布到 CVM。PR 只运行检查和打包，部署任务仅接受 `main` 的 `push` 或 `workflow_dispatch`。本项目的交付规则记录在根目录 `AGENTS.md`：授权更新完成并通过相关检查后，通过 PR 合入 `main`，然后核对自动部署结果。

每次构建使用 `package.json` 中的版本，加上工作流序号、构建尝试次数和提交号，例如 `2.3.1+12.1.abcdef0`。流水线不向主干回写版本提交。资料库服务、OpenAI 服务和网页文件都记录构建提交，发布后需与工作流提交一致。

## 发布链路

1. GitHub Actions 安装锁定的依赖，运行 Node 和 Go 检查，构建网页及 Linux 静态二进制。
2. 构建包只包含网页、公开示例、三个应用二进制和 `release.json`。清单记录提交、工作流运行标识及各文件的 SHA256。
3. 部署任务申请短期 GitHub OIDC 身份和本次构建包的短期下载地址，将引用发送到 CVM 的 HTTPS 发布入口。CVM 通过配置的代理拉取 GitHub 构建包，工作流的 GitHub API 令牌不会发往 CVM。没有工作流读取令牌的管理员客户端仍可直接流式上传。
4. 接收服务校验 GitHub 签名、有效期、受众、仓库名称与不可变 ID、`main` 引用、工作流路径、事件和提交。随后校验构建包及文件清单，拒绝越界路径、链接和特殊文件。
5. 接收服务等待订阅更新锁，停止资料库和 OpenAI 服务，并备份整个 `/var/lib/doraread`。
6. 原子切换 `/opt/doraread/current`，启动服务，检查两个服务的版本与提交、网页提交标记，以及相关服务状态。
7. 检查通过后保存发布回执。失败时恢复上一版代码并启动服务，不恢复旧数据库。

流水线串行处理主干发布，接收服务还会拒绝较旧的工作流覆盖较新的成功版本。重新运行部署任务时，可重用同一次工作流已经构建成功的包；部署顺序采用签名身份中的尝试次数。

跨区域传输可能较慢，工作流默认由 CVM 主动拉取构建包。下载地址限定为 GitHub Actions 使用的 HTTPS 存储域名，ZIP 中仅允许应用归档和构建元信息，内层归档仍逐项校验。通过身份校验的直接上传允许最多 15 分钟，客户端最多等待 28 分钟，部署 job 的上限为 35 分钟。未认证请求仍受较短的请求头和服务器默认超时限制。

身份验证使用 [GitHub OIDC](https://docs.github.com/en/actions/reference/security/oidc)。仓库不保存 CVM 登录私钥，发布服务也不接受任意远程命令。认证条件固定为这个仓库、`refs/heads/main` 和 `.github/workflows/release.yml`；PR 与其他工作流不能调用发布操作。

## GitHub 配置

在仓库的 Actions secrets 中设置 `DORAREAD_DEPLOY_HOST`，值为 HTTPS 服务的主机名或地址，可包含端口，不包含协议、路径和凭据。该值只在部署任务中使用，不写入代码或构建包。配置页面为仓库的 `Settings → Secrets and variables → Actions`。

工作流的部署 job 使用 `contents: read`、`actions: read` 和 `id-token: write`，构建 job 不申请 OIDC 身份。Action 依赖固定到完整提交号。部署接收器使用受众 `doraread-cvm`；工作流文件改名或仓库迁移时，先更新接收器的信任配置。

## CVM 首次安装

以下操作通过现有管理员连接执行。实际配置、服务器地址和用户资料不进入 Git。

1. 构建接收服务：

   ```bash
   CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go -C integrations/cvm-release-agent build -trimpath -o ../../deploy/doraread-release-agent .
   ```

2. 参考 `deploy/release.example.json` 创建 `/etc/doraread/release.json`，填入实际仓库名和仓库不可变 ID，设置权限为 `0600`。不可变 ID 必须与 GitHub OIDC 的 `repository_id` 一致。需要代理访问 GitHub 签名公钥时，配置仅监听本机的 `jwksProxyURL`。
3. 将二进制安装到 `/opt/doraread/bin/doraread-release-agent`，权限设为 `0755`，所有者为 root。
4. 创建 root 所有的 `/var/lib/doraread-deploy`，权限设为 `0700`。将 `deploy/doraread-release.service` 安装到 `/etc/systemd/system/`。
5. 在当前发布目录创建 `bin/`，复制正在使用的 `doraread-openai` 和 `doraread-proxy-refresh`，然后将 `/opt/doraread/bin/` 下的对应入口改为指向 `/opt/doraread/current/bin/` 的符号链接。首次复制要保留现有可用二进制，供回滚使用。资料库服务已通过 `/opt/doraread/current/doraread-server` 启动。
6. 验证配置与公钥连接，再启动接收服务：

   ```bash
   /opt/doraread/bin/doraread-release-agent -config /etc/doraread/release.json -check
   systemctl daemon-reload
   systemctl enable --now doraread-release
   ```

7. 将 `deploy/Caddyfile` 中的 `@doraread_release` 路由加入现有 HTTPS 配置，保留实际主机和证书设置。Caddy 配置文件权限设为 `0644`，确保服务账号可读。先验证，再 reload：

   ```bash
   /opt/doraread/bin/caddy validate --config /opt/doraread/Caddyfile --adapter caddyfile
   systemctl reload doraread-caddy
   ```

8. 通过 HTTPS 请求 `/_doraread/release/status`，应返回 `200`；向 `/_doraread/release` 发送不带身份的 POST，应返回 `401`。
9. 合入经过检查的 PR，观察 Actions 的 `Verify and build`、`Deploy CVM`。完成后，`/api/health` 的 `commit` 和 `version` 应与部署回执一致。

接收器具有安装版本、停止和启动固定服务的权限，因此它独立于应用构建包安装。修改接收器源码后，先测试并通过管理员连接安装，再合入依赖新协议的工作流。普通应用发布不能替换这个接收器、systemd 单元、账号文件或代理配置。

## 核对与恢复

```bash
systemctl status doraread-release doraread doraread-openai
journalctl -u doraread-release -n 80 --no-pager
cat /var/lib/doraread-deploy/current.json
curl -fsS http://127.0.0.1:4387/api/health
curl -fsS http://127.0.0.1:18790/health
```

当前成功版本记录在 `/var/lib/doraread-deploy/current.json`，各次回执保存在同一私有目录。发布目录位于 `/opt/doraread/releases/`，更新前备份位于 `/var/backups/doraread/release-before-*.tar.gz`。备份包含数据库和私有配置，仅管理员可读。

身份或构建包校验失败时，服务不会停止应用。健康检查失败时会恢复旧代码；如果恢复检查也失败，工作流会报错，需要查看接收器日志和固定服务状态。不要使用旧备份覆盖当前数据库来修复代码发布。

检查使用临时目录、模拟服务和测试签名，覆盖错误身份、过期令牌、签名篡改、路径越界、链接文件、文件摘要、旧版本覆盖、重试以及失败回滚。界面变更还应运行项目的桌面与移动端回归测试。
