# Warigari · 简体中文

[English](../README.md) · [한국어](ko.md) · [简体中文](zh-Hans.md) · [हिन्दी](hi.md) · [Español](es.md) · [Français](fr.md) · [安装](install.md) · [UI 指南](ui-guide.md) · [CLI 契约](contracts/cli.md) · [设备迁移](device-migration.md) · [自动化](automation-guide.md) · [贡献](../CONTRIBUTING.md)

Warigari 用于在多台设备间保持一致的项目目录布局。它可以扫描本地项目目录、在不覆盖已有文件的前提下整理 Git 仓库、通过私有 GitHub 仓库或离线归档同步目录清单，并在另一台设备上按经审查的计划恢复工作区。

当前版本：`v1.33.0`（MIT）。支持平台：Linux、macOS、Windows（x64、ARM64）。

## 主要功能

- **工作区与发现** — 支持多工作区与每设备默认设置；扫描在每个 Git 仓库处停止，遵循 `.warigariignore`，支持登记 GitHub（含 fork）与 GitLab.com 仓库。
- **安全本地整理** — 支持分类与仓库移动、保留文件移除、可恢复隔离区、放置冲突处理，以及可恢复/取消的持久化操作历史，绝不覆盖现有目录。
- **Git 操作** — 支持单选及批量 `status`、`clone`、`fetch`、仅 fast-forward 的 `pull` 与常规 `push`，以及首次发布前审查；不执行 force-push、自动 stash、自动 merge 或自动 rebase。
- **目录同步与设备交接** — 基于私有 GitHub 仓库手动上传/下载、自动下载、可选自动上传、按条目冲突审查、工作会话与锁定提交的共享恢复配置。
- **设备初始化与离线传输** — 支持可断点续做的设备初始化（按 128 项分组，最多 2,048 个项目）、工作区健康检查与路径对比、失败项目单独重试的更新检查、迁移演练、`.repos` 导入导出以及完整/增量离线 Git 传输包。
- **环境管理与凭据库** — 检测运行时（`node`、`python`、`bun`、`go`），支持隔离的 `mise` 安装、`.warigari-environment.json` 激活（`environment shell`/`exec`），以及基于系统凭据存储的加密凭据库。
- **CLI、本地 UI 与自动化** — 等价的 `wrgr`/`warigari` 命令、内置 Svelte 网页界面（`wrgr ui`，支持 `en`、`ko`、`zh-Hans`、`hi`、`es`、`fr`）、基于 schema 的严格 JSON 请求接口，以及受验证的全局 npm/pnpm/Bun 与直接归档升级。

不支持跨设备传输未提交的文件。

## 安装与从源码运行

使用 GitHub Releases 的直接可执行归档或从源码构建。全局包启动器需要 Node.js `>=24`；直接下载的 ZIP 可执行文件已内置 UI，无需安装 Node.js 或 Go。Git 与 `gh` 仅用于 Git/GitHub 操作。

```sh
# 检查和执行更新
wrgr upgrade --check
wrgr upgrade --yes

# 从源码构建并启动（需要 Go 1.27.5、Node.js >=24、Bun 1.4.5）
bun install --frozen-lockfile
bun run build
bun run cli version --json
bun run cli ui
```

无浏览器环境可运行 `bun run cli ui --no-open`，再打开终端输出的私密启动文件（切勿分享）。详见 [install.md](install.md)。

## 常用工作流

```sh
# 配置工作区与扫描登记
bun run cli workspace create --name Default --root /absolute/existing/projects --plan --json
bun run cli plan apply plan_<uuid> --json --non-interactive
bun run cli scan --workspace ws_<uuid> --json

# 同步与恢复
bun run cli sync connect --repository owner/private-catalog --plan --json
bun run cli sync upload --plan --json
bun run cli sync download --plan --json
bun run cli workspace attach --workspace ws_<uuid> --root /absolute/existing/projects --plan --json

# 初始化、更新、检查与离线传输
wrgr setup inspect --json
wrgr workspace update -w ws_<uuid> --check --json
wrgr workspace health --workspace ws_<uuid> --locations --json
wrgr transfer export --workspace ws_<uuid> --repo repo_<uuid> --output dev.warigari --json
wrgr environment inspect --workspace ws_<uuid> --repo repo_<uuid> --json

# JSON 自动化
bun run cli schema --json --non-interactive
bun run cli request --file request.json --json --non-interactive
```

## 验证与参考文档

```sh
bun run check
bun run test
bunx playwright install chromium
bun run test:e2e
```

所有测试仅使用临时目录和本地 Git 传输。完整说明请参阅 [英文 README](../README.md)、[UI 指南](ui-guide.md)、[CLI 契约](contracts/cli.md)、[设备迁移](device-migration.md) 与 [自动化指南](automation-guide.md)。许可证：[MIT](../LICENSE)。
