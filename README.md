# 火星救援 Bot

[![License: MITNC-1.0](https://img.shields.io/badge/License-MITNC--1.0-blue.svg)](LICENSE)

一个用 Go 编写的 Telegram 群聊重复内容检测机器人：当群内反复出现相同内容时，机器人将发出「火星救援」星际延迟提醒，并记录成员的火星档案（重复发送次数）。次数仅统计重复出现，同一内容的首次出现不计入。项目基于 Go + GORM + SQLite 构建，支持单实例部署运行。

检测逻辑会忽略私聊消息，主要适用于群聊场景；`/start`、`/changelog` 等说明命令在私聊中同样可用。

## 核心特性

- **重复检测与火星救援提醒**：文本、纯链接（含“短评 + 链接”）、富文本、图片/视频/文件以及频道转发均参与检测；GIF 动图与贴纸一样完全不参与。普通文本在剔除 `@` 提及后须达到内容分下限（约 5 个英文单词，或 10 个汉字/平假名/片假名/韩文；其他文字按字母计；链接不计分），过短文本与各类无意义重复刷屏（如单字刷屏、空格分隔重复等）将被跳过。再次转发本群已记录的消息（含隐藏来源账号的情况），或在回复时重复原消息内容，均不作记录；从其他会话转发的相同内容仍正常检测。其余相同内容按出现顺序两两配对，通常隔一次触发一次「星际延迟提醒」或「火星回声提醒」；同一相册（media group）重复转发时仅提示一次（紧邻的连续重复等例外规则见 [行为说明](docs/behavior.md)）。
- **火星驻留榜与个人火星档案**：`/mars_rank`（火星驻留榜）与 `/mars_me`（个人火星档案）按群内重复发送次数统计（同一内容首次出现不计入），支持本周、本月及累计历史查询。
- **只读查询**：回复任意消息发送 `/hyw`，可只读查询其是否已被记录、累计出现次数（含首次，非重复发送次数）以及本次提醒状态。
- **更新日志**：发送 `/changelog` 可查看最近 1 条更新日志，`/changelog 3` 查看最近 3 条，单次最多 10 条；内容较长时将自动分条依次发送。
- **群内管理**：支持启停检测、设置提醒冷却间隔、维护忽略名单，以及配置提醒时是否 @ 重复发送者。
- **隐私优先**：数据库仅保存内容键、Telegram ID、计数与群聊配置，不保存消息正文、原始链接或媒体内容；数据默认保留 180 天。

详细规则和边界见 [行为说明](docs/behavior.md)。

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
