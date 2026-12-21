<p align="center">
  <img src="docs/logo-ghost-wave-effect.svg" alt="Reasonix Studio" width="360"/>
</p>

<h3 align="center">Reasonix Studio</h3>
<p align="center">一个可以长期稳定运行的本地编码智能体 · Lx 维护分支</p>

<p align="center">
  <a href="./README.en.md">English</a>
  &nbsp;·&nbsp;
  <strong>简体中文</strong>
</p>

<p align="center">
  <a href="./LICENSE"><img src="https://img.shields.io/badge/license-MIT-8b949e.svg?style=flat-square&labelColor=161b22" alt="license"/></a>
  <img src="https://img.shields.io/badge/based%20on-studio--v2.4.0-58a6ff.svg?style=flat-square&labelColor=161b22" alt="based on studio-v2.4.0"/>
</p>

<br/>

> [!NOTE]
> 上游 [esengine/DeepSeek-Reasonix](https://github.com/esengine/DeepSeek-Reasonix) 已经停止维护。本项目不是它的后继版本，只是我个人用顺手了的版本。

## 关于这个分支

本项目基于 [esengine/DeepSeek-Reasonix](https://github.com/esengine/DeepSeek-Reasonix) 的 `studio-v2.4.0` 改进而来。

这个分支一直是我自己在用，很久没有跟进上游的新功能。用 Reasonix 半年，从最早的版本一路用到 Reasonix Studio，后来就停在 Studio 上。最近看到上游停止维护，就把这份一直在用的版本整理了出来。

## 这个分支改了什么

在 `studio-v2.4.0` 的基础上：

| 功能 | 做了什么 |
| --- | --- |
| **图片** | 可以发送图片，AI 也能主动用 `view_image` 检查本地图片；模型支持视觉时会把图片显示在会话里 |
| **内置浏览器** | 从上游最新基线移植，使用软件自带的固定版本 Chromium，让 AI 打开、读取、操作和调试网页 |
| **会话导出** | 一键把整段会话导出为 Markdown，保存位置自选 |
| **内置提示词** | 提供一版优化过的内置提示词，随时可切回原始版本 |
| **会话压缩** | 压缩阈值和压缩思考强度均可自行调整，避免上下文过长导致费用上涨 |
| **内置定时器** | AI 可在会话内创建、查看、停止提醒 |
| **插话** | 插话可立即发送并中断当前操作，支持撤回修改与一键批量发送 |

### 使用注意

- **压缩阈值**是触发压缩的上下文占用比例，范围 `0.10–0.90`，默认 `0.28`。调低会更早压缩、更省钱，但保留的上下文也更少。
- **压缩思考强度**在模型设置里配置，只作用于压缩过程，日常回答仍用你原本设置的思考强度。
- **优化内置提示词**、**发送会话时顺带发送时间**、**允许 AI 主动显示图片**这三个开关，**中途切换会让当前会话的前缀缓存失效**，要改请新开会话。
- **内置浏览器**关掉后，浏览器工具不会发给模型；它使用软件自带的 Chromium，不碰系统浏览器。
- **允许无效 HTTPS 证书**只对新建的隔离浏览器会话生效，默认仍然校验证书。
- **内置定时器**关掉只是暂停创建和触发，已有的定时器会保留。

除压缩思考强度外，其余开关都在 **设置 → 自定义**。改动不大，但足够我日常使用。如果不合你的使用习惯，换别的软件也完全没问题——发出来只是给需要它的人。

## 为什么不跟进上游

我对 Reasonix 最糟糕的体验，恰恰来自它频繁的更新：不太考虑稳定性，更新后经常冒出一堆问题（有些功能发布前大概都没用满两天）。上一版用得好好的功能，下一版直接删掉或改版，而新引入的功能我又用不到。

所以在 `2.4.0` 附近，我就把代码拉下来自行维护，一路改到现在。为了保持稳定，**这个分支不会跟随上游最新代码重新移植**，只会挑我觉得实用的功能移植过来。

代价也很直接：比较实用的 SSH 功能目前还不支持。如果确实需要，我会考虑用另一种方式实现远程访问。

## 安装

只发布桌面版，两种获取方式。

### 方式一：下载安装包

到 [Releases](https://github.com/naxleldzmqu04443/ReasonixStudio-Lx/releases) 下载对应平台的包：

| 平台 | 包 | 架构 |
| --- | --- | --- |
| Windows | `.exe` 安装器 | x64 |
| Linux | `.deb` / `.AppImage` | x64 |
| macOS | `.dmg` / `.zip` | Apple Silicon / Intel |

> 安装包**没有签名**。Windows 首次运行会出现 SmartScreen 提示，点「更多信息 → 仍要运行」；macOS 需要右键 → 打开，或到「系统设置 → 隐私与安全性」里允许。

### 方式二：自己编译

需要 **Go 1.25+**、**Node 20+**、**pnpm 10+**。

```sh
git clone https://github.com/naxleldzmqu04443/ReasonixStudio-Lx.git
cd ReasonixStudio-Lx

# 前端
pnpm --dir desktop/frontend-next install
pnpm --dir desktop/frontend-next build

# 编译 Go 后端（示例为 Windows x64；换平台需同时改目录、GOOS/GOARCH 和输出文件名）
mkdir -p desktop/electron/bin/win-x64
(cd desktop && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -tags desktop -ldflags "-s -w" \
  -o electron/bin/win-x64/reasonix-electron-host.exe ./electron-host)

# 打包
pnpm --dir desktop/electron install
pnpm --dir desktop/electron dist:win     # 或 dist:linux / dist:mac
```

产物在 `desktop/electron/dist/`。

## 快速开始

1. 安装并启动 Reasonix Studio
2. 在应用里配置 Provider 和模型
3. 开始对话

常用开关都在 **设置 → 自定义**：图片输入、允许 AI 主动显示图片、内置浏览器、内置定时器、任务完成通知、压缩阈值等。

## 文档

上游文档大部分仍然适用：

- [使用指南](./docs/GUIDE.md)
- [CLI 参考](./docs/CLI.md)
- [配置路径](./docs/CONFIG_PATHS.md)
- [检查点与回滚](./docs/CHECKPOINTS.md)
- [扩展开发](./docs/EXTENSIONS.md)

## 致谢

- 上游项目 [esengine/DeepSeek-Reasonix](https://github.com/esengine/DeepSeek-Reasonix) 及其全体贡献者

## License

MIT，见 [LICENSE](./LICENSE)
