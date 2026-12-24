package handler

const startMessage = `<h2>🚀 火星救援指挥部</h2>
<p>我会留意群里的重复内容，提醒你最早是谁发的。</p>
<h3>这条消息发过吗？</h3>
<p>在群里回复那条消息，发送 /hyw。<br>可以查出现次数（含首次）、提醒状态和未提醒的原因。<i>查询不会增加次数。</i></p>
<h3>常用命令</h3>
<p>/mars_me · 我的火星档案<br>/mars_rank · 本周火星驻留榜<br>/mars_privacy · 数据与隐私<br>/changelog · 最新一条更新</p>
<details><summary>切换榜单周期，查看更多更新</summary>
<p>榜单和个人档案只统计升级后成功发出的提醒。同一相册只提醒一次，就只计一次。</p>
<p><code>/mars_rank week</code> 本周（默认）<br><code>/mars_rank month</code> 本月<br><code>/mars_rank all</code> 累计</p>
<p><code>/changelog 3</code> 最近 3 条更新，单次最多 10 条。</p>
</details>
<details><summary>什么时候提醒？</summary>
<p>首次出现只记录。通常在<mark>第 2、4、6… 次</mark>出现时提醒。紧邻的连续重复和冷却期间的重发仍会记录，未发提醒就不计入榜单。</p>
<p><b>检测范围</b><br>文本、富文本、纯链接、图片、视频、文件和频道转发。文本匹配会忽略大小写、全半角和标点差异，频道转发按原帖识别。</p>
<p><b>跳过的消息</b><br>过短文本、纯表情、单字符刷屏、仅含 @ 提及的消息，以及 GIF 动图、贴纸、音频和命令。</p>
<p>转发本群已记录的消息，或在回复中重复原消息内容，也会跳过。从其他会话转来的相同内容仍会检测。</p>
</details>
<details><summary>管理员命令</summary>
<p>/mars_status · 查看本群配置<br>/mars_on · 开启检测<br>/mars_off · 关闭检测</p>
<p>/mars_cooldown · 设置冷却时间（0–86400 秒，0 表示不限）<br>/mars_mention · 是否 @ 重复发送者（<code>on</code> 或 <code>off</code>）</p>
<p>/mars_ignore_list · 查看忽略名单<br>/mars_ignore · 加入忽略名单<br>/mars_unignore · 移出忽略名单</p>
<p>添加或移除成员时，回复其消息或在命令后附上数字用户 ID。</p>
</details>`
