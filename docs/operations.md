# 运维

本文说明机器人保存的数据、运行日志与去重决策日志、`/hyw` 查询、数据保留清理和常见排查。检测规则见 [行为说明](behavior.md)，环境变量见 [配置](configuration.md)，部署与备份见 [部署](deployment.md)。

## 隐私与数据

数据库（SQLite）中保存的内容（群内可发送 `/mars_privacy` 查看）：

- **文本内容键**：`HMAC-SHA256(DEDUP_SECRET, 归一化后的文本)` 的十六进制结果，不保存原文或归一化后的文本。富文本消息先提取去除格式后的纯文本，再按同一流程计算。未设置 `DEDUP_SECRET` 时回退使用 `BOT_TOKEN` 作为密钥。
- **链接内容键**：纯链接及“短评 + 链接”消息使用 `link:v1:` 前缀。链接按出现顺序、经 `CanonicalizeURL` 规范化后以换行连接，再计算 `HMAC-SHA256(DEDUP_SECRET, ...)`；数据库和日志都不保存链接原文。
- **Telegram ID**：群 ID、用户 ID、消息 ID；频道转发的内容键中还包含原频道 ID 与原消息 ID；参与检测的媒体内容键中包含 `file_unique_id`。GIF 动图与贴纸一样整条豁免，不保存内容键或 `file_unique_id`。内容记录还保存最近一次出现的消息 ID，仅用于识别连续刷屏。每条出现流水还保存发送者 ID，以及该消息的 Telegram `date`（`forward_logs.message_unix`，Unix 秒，可空）。升级前的旧流水此列为 NULL。只存数字，不存原文，用来判断后来的转发是不是本群这一条。
- **排行榜数据**使用触发消息的发送者 ID 和流水上的成功提醒时间（`forward_logs.alerted_at`，UTC）。旧流水和没有确认发送成功的流水此列为空，不计入榜单。姓名和 username 不写入数据库；展示排行榜、首发者时使用进程内缓存，未命中再调用 Telegram `getChatMember`，查询失败显示“用户 &lt;id&gt;”。升级时会清空旧版本 `user_stats` 中已经保存的 `username`/`first_name`，列本身保留以兼容旧数据库。
- **未提醒的原因**随出现流水保存到 `forward_logs.silent_reason`，只使用固定的处理结果，首发可由首条消息编号识别。重放不覆盖原判定。升级前的流水无需补写。
- **群设置**：群 ID、开关、冷却秒数、操作者用户 ID。
- **忽略名单**：群 ID、被忽略用户 ID、操作者用户 ID、添加时间。
- **时间戳**：记录的创建与更新时间。

不保存：消息原文、链接原文、媒体文件内容、文件下载链接。参与检测的媒体消息只保存不可逆的 `file_unique_id` 用于去重；GIF 动图整条豁免，不保存；纯链接消息只保存 HMAC 内容键。机器人不保存原始消息 JSON；`present_fields` / `rich_block_types` 来自 telebot 已解析的 `Message` 结构，只包含字段名和块类型，不包含字段值或正文。

运行日志以 JSON 输出到 stdout，包含群 ID、用户 ID、消息 ID、消息类型等元数据，不包含用户名或消息正文。`收到消息` 日志对转发额外输出 `forward_origin`（`user`、`chat`、`channel`、`hidden_user` 或空）、`has_sender_name`（布尔值，仅表示有没有姓名，不输出姓名本身）；有原发送者 ID 时输出 `origin_user_id`，有原发送时间时输出 `origin_date`（Unix 秒）。

## 去重决策日志

每条经过去重处理的消息都会额外输出一条 INFO 日志，消息固定为 `dedup decision`。它与原有的 `收到消息` 日志并列：前者说明检测结果，后者记录收到的更新，每条消息各一条，不重复输出。字段只有：

| 字段 | 说明 |
| --- | --- |
| `chat_id` | 群 ID；缺少 chat 时为 0 |
| `message_id` | 消息 ID；缺少消息时为 0 |
| `msg_type` | `channel_forward`、`rich_message`、`text`、`link`、`photo`、`video`、`animation`、`document`、`audio`、`sticker`、`voice`、`location`、`contact`、`caption` 或 `unknown`；频道转发优先于原始内容类型；同时带 `animation` 和 `document` 字段时按 `animation` |
| `mime_type` | 可选。消息带 `animation` 或 `document` 字段时输出 Telegram 提供的 MIME（字符串，可能为空）；`animation` 优先，缺失时回退 `document`。只读元数据，不读取文件内容 |
| `decision` | 本次处理结果，取值见下表 |
| `user_id` | 发送者 ID，与 `收到消息` 日志一致；缺少发送者时为 0 |
| `origin_type` | 可选。消息带新版 `forward_origin` 时输出来源类型：`user`、`chat`、`channel` 或 `hidden_user` |
| `origin_date` | 可选。随 `origin_type` 输出：转发来源里的原发送时间（Unix 秒）；没有时为 0 |
| `reason` | 可选。引用豁免的判定结果：命中时是豁免原因，未命中时是没豁免的原因，取值见下文 |
| `key_hash` | 可选。内容键的 8 位十六进制短指纹；没有内容键时省略 |
| `present_fields` | 可选。仅 `no_content` / `unsupported_type` 时输出：消息中非空顶层字段名（排序、去重；`null`、空字符串、空数组/对象、`false`、`0` 不计），不包含字段值和正文。使用 telebot 解析后的 `Message` 结构，看不到 telebot 未建模的字段；富文本路由用的空白占位 `text` 会被排除 |
| `rich_block_types` | 可选。仅当消息带 `rich_message` 且决策为 `no_content` / `unsupported_type` 时输出：块树中出现过的 `type` 名称（排序、去重，含嵌套块），不包含任何文本 |

`key_hash` 对文本和链接直接使用现有 HMAC-SHA256 内容键的前 8 位；媒体和频道键本身不是 HMAC（包含 `file_unique_id` 或原频道 ID），因此使用 `HMAC-SHA256(DEDUP_SECRET, 完整内容键)` 后再取前 8 位，避免明文暴露这些标识。日志永远不包含完整内容键、消息正文、caption、用户名或姓名。

| `decision` | 产生分支 |
| --- | --- |
| `alerted` | 本次出现完成配对，且提醒发送成功 |
| `paired_silent` | 新内容首次记录，或本次出现进入等待配对、不提醒 |
| `adjacent_repeat_exempt` | 与上一次出现的 `message_id` 相差不超过 5 且时间差在 3 分钟内，按连续重复只写流水，不提醒、不计入榜单 |
| `duplicate_delivery` | 同一 `(record_id, target_msg_id)` 被 Telegram 重放投递时幂等跳过，不计次、不写流水也不触发提醒 |
| `short_text_skipped` | 剔除 @ 提及并归一化后内容分不足 10 分且不含链接的文本（汉字、平假名、片假名、韩文每字 1 分，拉丁单词每个 2 分，其他文字每字母 1 分；URL 不计分）；纯链接与“短评 + 链接”走链接键，不会命中该分支 |
| `repeated_char_skipped` | 归一化后属于无意义重复刷屏且内容分达到下限（含全同字符、忽略空白后全同字符、全同分词以及 1–3 字符短单元连续重复至少 3 次） |
| `mention_only` | 去掉 @ 提及（`mention` / `text_mention` 实体或文本中的 `@username`）后只剩空白、标点或符号；对所有来源（含频道转发）生效，不检测、不记录、不参与配对 |
| `citation_skipped` | 引用豁免：用户转发的原作者和时间对上本群某次已记录出现（容差 2 秒）；`sender_chat` 为本群且时间对得上，或没有可比较的时间；隐藏来源的转发对上带消息时间的流水（时间完全相等），或对上插入时间在原消息后 60 秒内且发送者当前显示名一致的旧流水；以及回复的内容键与被回复消息相同。不记录、不提醒、不进排行。频道转发（含自动转发）不会命中 |
| `bot_ignored` | 发送者本身是 bot |
| `forward_from_bot_ignored` | 保留值，当前不可达：只有发送者是 bot 才会被忽略。人类转发 bot 内容时与其他用户转发一样，按原作者和时间判断 |
| `ignored_user` | 发送者在忽略名单中 |
| `disabled_chat` | 本群检测已关闭 |
| `cooldown_suppressed` | 配对提醒被群冷却抑制，配对状态已回滚 |
| `album_alert_suppressed` | 同一相册（`media_group_id`）短时间内已发出过一次提醒，同组后续媒体配对成功但抑制连环提醒，配对状态不回滚 |
| `send_failed_rolled_back` | 配对提醒发送失败，配对状态已回滚 |
| `no_content` | 没有可检测内容：空文本、纯空白、归一化后为空的纯表情/符号，或支持的媒体缺少 `file_unique_id`。日志会附带 `present_fields` |
| `private_chat` | 私聊消息，直接忽略 |
| `command` | 以 `/` 开头的命令文本 |
| `unsupported_type` | 音频、贴纸、GIF 动图（`Animation`、`image/gif` 或文件名 `.gif` 的 document）、语音、位置、联系人，或没有任何可提取文本的富文本消息等未参与检测的内容。日志会附带 `present_fields`，富文本消息还会附带 `rich_block_types` |
| `no_message` / `no_chat` / `no_sender` | Telegram 更新缺少消息、chat 或发送者，安全跳过 |
| `processing_error` | 读取设置、忽略名单或写入去重数据时出错；原有错误日志仍会输出 |

`reason` 在消息进入引用判断时出现，普通消息通常没有。命中豁免时取值 `author_time`（用户来源：原作者 ID 和时间对上）、`member_fallback`（用户来源：旧流水没有消息时间，原作者仍在本群）、`chat_time`（本群来源：时间对上）、`chat_no_timed_log`（本群来源：没有可比较的时间）、`hidden_exact_time`（隐藏来源：消息时间完全相等）、`hidden_legacy_window`（隐藏来源：旧流水插入时间在窗口内且显示名一致）、`reply_same_key`（回复的内容与被回复消息相同，不要求是转发）。未命中时取值 `no_record`、`no_timed_match`、`member_lookup_failed`、`not_in_group`、`hidden_name_mismatch`、`hidden_outside_window` 或 `origin_not_candidate`。成员或姓名查询失败时还会输出一条 WARN 日志，包含 `chat_id`、`user_id` 和 `error`，不包含姓名。

## 数据保留与清理

数据保留：默认保留 **180 天**，可通过 `DATA_RETENTION_DAYS` 调整。程序启动时执行一次清理，之后每 24 小时执行一次：

- 删除 `created_at` 早于保留期的 `forward_logs`；
- 先删除过期记录残留的流水，再删除 `updated_at` 早于保留期的 `forward_records`，避免孤儿流水；
- 删除不再被任何保留期流水引用的 `user_stats` 行（该表只含用户 ID）。

清理按批次执行，不会一次性锁住数据库。`/mars_rank all` 和 `/mars_me` 的“累计”只统计保留期内有成功提醒时间的流水。

<a id="hyw"></a>

## 查询一条消息（/hyw）

在群里回复一条消息，再发送 `/hyw`（也支持 `/hyw@botname`）。机器人会回复被查询的那条消息，说明：

- 这条内容在本群有没有记录；
- 累计出现几次（含首次、未提醒的重复和已清理明细但仍计入总数的历史记录）；
- 首次与最近一次出现的时间，格式与提醒一致：当天 `12:30`，其他日期 `11-03 12:30`；
- 就现有记录能够确定时，本次是否发送了提醒，以及未提醒的原因。

用户看到的是完整书面句子，不包含内容键、短码、HMAC、内部字段名或决策代码。没有回复就发送时，提示先回复需要查询的消息。私聊会说明此命令仅支持在群聊中使用。

这是**只读**查询：不会新增/修改 `forward_records`、`forward_logs`、`user_stats`，不会改变配对状态、最近消息 ID 或任何设置，也不会发送提醒。查询只限当前群；其他群记录不会命中。`/hyw` 自身是命令，沿用命令豁免：不记录、不计数，只产生一条 `decision=command` 的决策日志。

`/hyw` 先用群和消息编号查询原流水，读出成功时间或未提醒原因。编辑消息、修改群设置、重启机器人都不会覆盖已保存的判定。没有原流水时才检查当前内容和引用规则。配对已完成也可能是同一相册内被跳过的媒体，因此不能仅凭配对状态确认提醒成功。

| 用户看到的 | 依据 |
| --- | --- |
| `此条为首次出现，仅作记录，未发送提醒。` | 被查询的消息 ID 等于记录的 `first_target_msg_id` |
| `与前一次出现间隔过近（属于连续重复），仅作计数，未发送提醒。` | 记录为 `adjacent_repeat_exempt`，或旧流水符合连续重复条件 |
| `此次开启新一轮配对，未发送提醒。` | `paired_silent`，首次出现除外 |
| `同一相册已提醒过，此条未重复提醒。` | `album_alert_suppressed` |
| `当时处于群提醒冷却期，未发送提醒。` | `cooldown_suppressed` |
| `当时提醒发送失败，未计入榜单。` | `send_failed_rolled_back` |
| `此次已发送提醒。` | 这条流水有 `alerted_at`，即使此后再次出现也能确认 |
| `此条消息的单次流水记录已不存在，无法确认当时是否发送提醒。` | 内容记录还在，但这条消息已经不在流水里 |
| `更早的流水记录已清理，无法确认此次是否发送提醒。` | 这条是目前最早的一条流水，前面的流水已经不在 |
| `无法确认此次是否发送提醒，未计入榜单。` | 没有成功时间且无法确定原因，包括未记录发送结果的旧流水 |

补充说明：

- 本群暂无该内容的记录时，回复说明可能发送时未启用检测、发送者位于忽略名单中，或历史记录已超过保留期。不会把这种情况说成“首次出现”；首次出现本身会被记下。
- 本群存在相同内容的记录、但未包含此条消息时，会说明无法判断此条消息是否曾被检测或触发提醒。
- 旧流水没有明确判定时，连续重复按此前最大的消息编号和上一条流水的时间判断。编号相差 1 至 5，时间差不超过 3 分钟。优先使用 Telegram 发送时间，缺失时使用入库时间。若历史不完整，这项推断有局限，不能据此补分。
- 没有回复消息、在私聊使用、回复 bot 消息，或回复的是命令、仅含 @ 提及的消息、未达检测下限文本、单字符重复消息、没有有效内容、贴纸、GIF 动图、音频等不参与检测的内容时，机器人会用书面语句说明原因，不列出内部消息字段名。

## 排障

- **群里有提醒但榜单少一次**。先核对群和统计周期，再检查是否是升级前的提醒。发送成功后才会写入 `alerted_at`。若 Telegram 已确认但写入失败，日志包含 `record delivery result failed`，发送决策保持 `alerted`。写入前进程异常退出也可能少计。此时不要重发或仅凭配对状态补分。

- **群里收不到普通消息**：检查 BotFather 隐私模式是否已关闭，修改后是否把 Bot 移出群再重新加入；或把 Bot 设为管理员。见 [配置：BotFather 注意事项](configuration.md#botfather-注意事项)。
- **只有命令有反应**：同上，通常是隐私模式仍开启。
- **命令没有反应**：确认是在群聊中使用；管理员命令要求操作者是群管理员或群主，权限通过 `getChatMember` 实时查询。私聊消息会被忽略。
- **重复内容没有提醒**：检查本群是否被 `/mars_off` 关闭、发送者是否在忽略名单、是否处于冷却期、是否属于相邻消息 ID 相差 ≤5 的连续刷屏，或内容本身是否参与检测。转发本群已记下的那一条，或回复时贴出同一内容，不会记录。可用 `/hyw` 回复该消息查看记录和这次有没有提醒，或查看 `dedup decision` 日志中的 `decision`。
- **`/hyw` 说没法判断或看不出来**：这是查询侧证据不够，不代表当时没有检测，也不代表记录存在就一定发出了提醒。具体原因见上面的说明。
- **数据库报错或锁住**：确认只有一个 Bot 实例在写同一个 SQLite 文件；数据库按单实例、单连接设计。见 [行为说明：已知限制](behavior.md#已知限制)。
- **时间或排行榜周期不对**：检查 `STATS_TZ`；非法时区会回退。周/月窗口按该时区的自然时间计算，再换算成绝对时间与数据库时间戳比较，不受服务器时区影响。见 [配置：环境变量](configuration.md#环境变量)。
- **日志在哪里**：运行日志以 JSON 输出到 stdout；Docker 使用 `docker compose logs -f` 查看。
