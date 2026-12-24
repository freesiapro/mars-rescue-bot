# 火星救援 Bot

[![License: MITNC-1.0](https://img.shields.io/badge/License-MITNC--1.0-blue.svg)](LICENSE)

当 Telegram 群里出现重复内容时，火星救援 Bot 会提醒群友最早是谁发的。每成功发出一条提醒，触发提醒的成员在本群的火星档案就增加一次。项目基于 Go + GORM + SQLite 构建，支持单实例部署运行。

检测只在群聊中运行。`/start` 和 `/changelog` 在私聊中也可用。提醒分两行展示，首行点明类型和提醒对象，次行给出首发信息和可用的原消息链接。

> 🚨 **火星救援｜星际延迟提醒** · 小南<br>
> 该图片由 **阿澈** 于 `12:30` 首发 · 定位原消息

## 核心特性

- **重复检测与火星救援提醒**：文本、纯链接（含“短评 + 链接”）、富文本、图片/视频/文件以及频道转发均参与检测；GIF 动图与贴纸一样完全不参与。普通文本在剔除 `@` 提及后须达到内容分下限（约 5 个英文单词，或 10 个汉字/平假名/片假名/韩文；其他文字按字母计；链接不计分），过短文本与各类无意义重复刷屏（如单字刷屏、空格分隔重复等）将被跳过。再次转发本群已记录的消息（含隐藏来源账号的情况），或在回复时重复原消息内容，均不作记录；从其他会话转发的相同内容仍正常检测。其余相同内容按出现顺序两两配对，通常隔一次触发一次「星际延迟提醒」或「火星回声提醒」；同一相册（media group）重复转发时仅提示一次（紧邻的连续重复等例外规则见 [行为说明](docs/behavior.md)）。
- **火星驻留榜与个人火星档案**：`/mars_rank`（火星驻留榜）与 `/mars_me`（个人火星档案）按本群成功发出的提醒次数统计，支持本周、本月及累计查询。同一相册只提醒一次就只计一次。旧版未记录每次提醒的发送结果，从升级后开始计分。
- **只读查询**：回复任意消息发送 `/hyw`，可只读查询其是否已被记录、累计出现次数（含首次和未提醒的重复）、提醒状态和未提醒的原因。
- **更新日志**：发送 `/changelog` 可查看最近 1 条更新日志，`/changelog 3` 查看最近 3 条，单次最多 10 条。最新一条直接显示，点击日期和标题可展开历史详情，超长内容会分条发送。
- **群内管理**：支持启停检测、设置提醒冷却间隔、维护忽略名单，以及配置提醒时是否 @ 重复发送者。
- **隐私优先**：数据库仅保存内容键、Telegram ID、计数、相关时间戳、未提醒原因与群聊配置，不保存消息正文、原始链接或媒体内容；数据默认保留 180 天。

详细规则和边界见 [行为说明](docs/behavior.md)。

## 消息处理路径

新消息先经过[写入前检查](internal/bot/middleware.go)，通过后才记录出现次数。[配对规则](internal/policy/pair.go)决定是否进入发送阶段。同相册已提醒、群冷却等情况可以在发送前结束流程。[发送结果](internal/repo/delivery.go)记录在触发消息上。

- [处理入口](internal/bot/processor.go)组装两组中间件。[流水事务](internal/repo/occurrence.go)负责去重、配对和写入。
- [单条查询](internal/bot/history.go)只读历史，不重跑发送流程。[榜单与个人档案](internal/repo/alerts.go)只查有成功提醒时间的流水。
- [跨命令测试](internal/handler/exemptions_test.go)用同一组消息核对回复、记录、榜单和个人档案。

## 快速开始

要求 Go 1.26.1 或更高版本（以 `go.mod` 为准）。

```bash
cp .env.example .env
# 编辑 .env，至少填入 BOT_TOKEN
go run .
```

数据库默认创建在当前目录的 `bot.db`，并自动建表。机器人需要读取群内全部消息，使用前请按 [BotFather 注意事项](docs/configuration.md#botfather-注意事项) 关闭隐私模式，或用管理员身份把 Bot 拉进群。

Docker、Compose、数据卷和备份方式见 [部署](docs/deployment.md)；完整环境变量见 [配置](docs/configuration.md)。

## 文档

| 文档 | 内容 |
| --- | --- |
| [行为说明](docs/behavior.md) | 检测范围、归一化、纯链接/富文本/mention-only、配对、排行榜、命令、已知限制 |
| [配置](docs/configuration.md) | 环境变量、`.env`、BotFather、配置变更影响 |
| [部署](docs/deployment.md) | 本地运行、Docker、Compose、数据目录权限、备份与回滚 |
| [运维](docs/operations.md) | 数据与隐私、决策日志、`/hyw`、保留清理、排障 |
| [开发](docs/development.md) | 目录结构、测试、贡献 |

完整目录见 [docs/README.md](docs/README.md)。

## 许可证

本仓库当前版本采用 [MIT + NO CLAUDE License (MITNC-1.0)](LICENSE)。此前按 [WTFPL](https://github.com/freesiapro/mars-rescue-bot/blob/90b25c40ae14ca5857aefe7617ba1bc39f65424e/LICENSE) 发布的版本不受本次变更影响；第三方组件保留各自的许可。
