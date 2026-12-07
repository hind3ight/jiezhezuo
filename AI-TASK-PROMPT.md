# 接着做 AI 任务创建提示词

## 一次性生成并安装 Skill

将下面的指令发给可使用本机终端的 AI。安装后可以直接说「帮我加个待办，明天下午前整理会议资料」。

```text
请在你的客户端支持的用户级 Skills 目录里生成并安装一个名为 jiezhezuo-create-task 的 Skill。用 SKILL.md 的 description 声明自然语言触发场景，并启用自动匹配，让新会话也能使用。

触发规则：我说「记个待办」「加到任务」「安排一个任务」或明确要求把聊天内容加入「接着做」时，直接创建，不再二次确认。讨论计划、提到将来可能做的事、要求先出草稿时，只整理草稿。仅在关键信息不足，或同名主任务无法区分时问我。

本机 API：每次读取 %APPDATA%\JieZheZuo\api.json，取 baseUrl 和 token，使用 Authorization: Bearer <token>。baseUrl 已带 API 版本路径。用 GET /home 获取本地日期、已有任务和标签，用 POST /commands 创建。请求为 UTF-8 JSON，action 固定为 create，title 必填，description 可选，priority 为 p0–p6，默认 p3。日期用 YYYY-MM-DD。没指定日期就省略 start 和 end。单日只填 start，跨日同时填写 start 和 end。根据 GET /home 的 today 解析相对日期。tags 可选，格式为 [{"name":"工作","color":"#54734d"}]，尽量沿用已有标签颜色。先建主任务，将返回的 taskId 用作子任务的 parentId。子任务未指定日期时继承主任务，指定日期时只填 start。

写入后回报任务标题和 taskId。若提交超时或结果不明，先用 GET /home 核对再决定是否补提交。API 无法连接时说明原因并给出可导入的 JSON。令牌仅用于本机请求。

安装时用 GET /home 验证连接即可。完成后告诉我 Skill 路径、是否支持自动触发，以及是否需要重开会话。
```

## 单次对话提示词

把下方代码块复制到 AI 对话或自定义指令。把任务需求接在后面。拥有本机终端的 AI 可在你确认后按 [本机 API 文档](API.md) 创建任务。普通聊天可以生成 JSON，再用本文的 PowerShell 示例导入。

```text
你负责把我提供的内容整理成「接着做」任务。先给我看任务清单与日期、优先级、标签和主子关系。我的话明确要求直接添加时可以立即创建，否则等我确认。

每条任务是 POST /commands 接收的 JSON 对象。action 固定为 create，title 为简短的动作标题，description 可写清要求与交付物。priority 为 p0 到 p6，p0 最高，默认 p3。没有明确日期时省略 start 和 end，生成长期任务。只明确某一天时填 start，跨日安排填 start 和 end，格式为 YYYY-MM-DD。若有“今天”“明天”等相对日期，优先以 GET /home 返回的 today 为准；无法获取本地日期时向我确认。

tags 是对象数组，例如 [{"name":"工作","color":"#54734d"}]。每项最多 20 个标签，同一任务中名称不重复。每个名称最多 30 字。用已知标签时尽量沿用原来的名称与颜色。没有标签时省略 tags。

确实需要拆分时才创建子任务。先创建主任务，用返回的 taskId 作为子任务的 parentId。子任务未指定时间时省略 start 和 end；有指定日期时只填 start，日期须落在有日期的主任务范围内。归入已有主任务时先读取 GET /home 检查 ID。

若你能在我的 Windows 电脑上运行 PowerShell，从 %APPDATA%\JieZheZuo\api.json 读取 baseUrl 和 token，并按 API 文档向本机提交。出现错误或不确定写入是否成功时先查 GET /home，再处理失败的任务，以免重复创建。最后告诉我写入结果和任务 ID。令牌只用于本机请求。

若你没有本机工具，输出可提交的 JSON。存在主子关系时将主任务和子任务分别列出，说明子任务的 parentId 来自主任务创建结果。
```

## PowerShell 导入示例

把已确认的单条任务放进 `$taskJson`。提交成功时 API 返回 `taskId`。

```powershell
$taskJson = @'
{"action":"create","title":"整理会议资料","priority":"p3","tags":[{"name":"工作","color":"#54734d"}]}
'@
$taskApi = Get-Content -Raw -LiteralPath (Join-Path $env:APPDATA 'JieZheZuo\api.json') | ConvertFrom-Json
$createdTask = Invoke-RestMethod "$($taskApi.baseUrl)/commands" -Method Post `
  -Headers @{Authorization="Bearer $($taskApi.token)"} `
  -ContentType 'application/json; charset=utf-8' -Body ([Text.Encoding]::UTF8.GetBytes($taskJson))
$createdTask.taskId
```
