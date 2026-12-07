# 接着做本机 API

AI 会话关联默认关闭。启用方法见 [AI 关联使用指南](AI-GUIDE.md)。`GET /home` 的 `agentEnabled` 表示开关状态。关闭时快照省略任务的 `agents`，`agent_*` 命令返回 `422`，`POST /agent-events` 返回 `204` 并忽略回调。

`GET /home` 的 `settings.hideAIProgress` 表示是否隐藏「AI 执行中」和「待验收」，默认 `false`。该显示偏好独立于 `agentEnabled`。

应用启动后会在 `%APPDATA%\JieZheZuo\api.json` 写入 `baseUrl`、`token` 和进程 ID（`pid`）。API 地址和令牌每次启动都会更新，脚本应在连接时读取该文件。应用退出后接口关闭。服务监听 `127.0.0.1`，请求需要 `Authorization: Bearer <token>`。

```powershell
$api = Get-Content (Join-Path $env:APPDATA 'JieZheZuo\api.json') -Raw | ConvertFrom-Json
$headers = @{ Authorization = "Bearer $($api.token)" }
$snapshot = Invoke-RestMethod "$($api.baseUrl)/home" -Headers $headers
$snapshot.tasks | Select-Object id, title, priority, status
$snapshot.dueFollowUps

# 打开小窗。发送 false 可隐藏。
Invoke-RestMethod "$($api.baseUrl)/widget" -Method Put -Headers $headers `
  -ContentType 'application/json' -Body '{"visible":true}'

# 以高优先级添加今天的任务，返回 taskId。
$task = @{
  action = 'create'
  title = '整理资料'
  start = $snapshot.today
  end = $snapshot.today
  priority = 'p1'
} | ConvertTo-Json -Compress
Invoke-RestMethod "$($api.baseUrl)/commands" -Method Post -Headers $headers `
  -ContentType 'application/json; charset=utf-8' -Body ([Text.Encoding]::UTF8.GetBytes($task))
```

| 方法与路径（相对 `baseUrl`） | 用途 |
| --- | --- |
| `GET /home` | 返回任务 `tasks`、当前任务 ID `activeId`、按执行顺序排列的任务 ID `suggestions`、恢复后待继续的任务 ID `readyToResume`、已到跟进时间的任务 ID `dueFollowUps`、计时器和设置 |
| `POST /commands` | 执行一项任务或计时操作，成功时返回 `taskId`，无关联任务时为 0 |
| `GET /widget` | 读取小窗的 `visible`、`alwaysOnTop` 和 `opacity` |
| `PUT /widget` | 更新 `visible`、`opacity` 或两者，返回小窗状态。例 `{"visible":true,"opacity":65}`。不透明度为 30–100 的整数，默认 85，重启后保留 |
| `POST /agent-events` | 上报已关联会话的事件，成功返回 `204` |

每条命令都需要 `action`。日期使用应用本地的 `YYYY-MM-DD`，`followUp` 是 Unix 毫秒时间戳，可用 PowerShell 的 `[DateTimeOffset]::Now.AddMinutes(15).ToUnixTimeMilliseconds()` 生成。

| `action` | 字段 |
| --- | --- |
| `create` | 必填 `title`，选填 `start`、`end`、`priority`、`description` 和 `tags`。新建子任务时传 `parentId` |
| `edit` | `id`、`title`、`start`、`end`、`priority`。编辑时提交完整计划，子任务日期规则同上。已完成任务可选传 `outcome`、`link`，省略则保留，空字符串可清空 |
| `start` | `id`、当前快照的 `activeId`，选填 `note`（当前任务的续做备注） |
| `pause` | `id`，选填 `note` |
| `wait` | `id`、`reason`、`followUp`，选填 `note` |
| `block` | `id`、`reason`，选填 `followUp` 和 `note`。任务进入 `blocked` |
| `snooze` | `id`、新的 `followUp` |
| `unblock` | `id` |
| `complete` | `id`，选填 `outcome`、`link` |
| `break` | 当前快照的 `activeId`，选填 `note` |
| `later`、`return` | 延后休息提示、结束休息 |
| `settings` | `settings: {"focus":50,"break":10}`，单位为分钟。可选在命令顶层传 `hideAIProgress`，传 `true` 隐藏两种 AI 进度状态，传 `false` 显示，省略则保留当前偏好 |
| `widget_opacity` | `settings: {"widgetOpacity":65}`，单位为百分比，可用 `PUT /widget` 完成相同设置 |
| `delete` | `id`。有子任务时传 `includeChildren: true`，原子删除父子任务 |
| `agent_link` | `id`、`agent: {"name":"前端 Agent","step":"优化页面","provider":"codex","sessionId":"会话ID"}`。返回 `agentId`。可提供 `url`（HTTP/HTTPS），Codex 和 WorkBuddy 可用会话 ID 生成桌面跳转地址 |
| `agent_update` | `id`、`agent: {"id":步骤ID,"status":"review","detail":"回报内容"}`。状态为 `running`、`blocked` 或 `review` |
| `agent_accept`、`agent_unlink` | `id`、`agent: {"id":步骤ID}`。验收只确认这一步 |

`create` 和 `edit` 支持 `description`。主任务的 `start` 和 `end` 都留空时为长期任务，只填一个日期时按当天安排。编辑长期任务时可明确提交两个空字符串。子任务的 `start` 留空则继承主任务日期，指定日期时只提交 `start`。有日期的主任务会限制子任务可选的日期范围。未完成任务超过截止日期后继续保留。

`tags` 是 `[{"name":"工作","color":"#54734d"}]` 形式的数组。每项任务最多 20 个标签，每个名称为 1–30 字，同一任务内名称按忽略大小写去重。颜色接受六位十六进制值，省略时为 `#54734d`。编辑时省略 `tags` 保留已有标签，提交空数组清空。快照会在任务上返回非空的 `tags`。

从自然语言生成并导入任务的工作流见 [AI 任务创建提示词](AI-TASK-PROMPT.md)。

标记等待时，`followUp` 为 0 表示等待且未设置提醒。
`unblock` 解除等待。执行条件满足后，任务 ID 会出现在 `readyToResume`，调用 `start` 后才成为当前专注任务。查看 `GET /home` 不会开始任务。
`snooze` 与 `unblock` 支持 `waiting` 和 `blocked`。确认切换到更高优先级的任务后，原任务为 `paused`，附有 `interruptedBy`，包含打断任务的 `taskId` 和切换时的 `title`。

`GET /home` 的 `queue` 包含 `running`、`waiting`、`blocked` 和 `review` 四个任务 ID 列表。手动等待出现在 `waiting`，任务卡住和 AI 步骤卡住出现在 `blocked`。各列先按优先级从高到低排序，同级优先显示较早的跟进时间。一个任务下多个步骤处于不同状态时，可以在多列同时出现。

有子任务的主任务包含只读 `childProgress`。其中 `total`、`completed`、`waiting` 和 `blocked` 分别是子任务总数、完成数、手动等待数和手动卡住数。专注子任务时包含 `activeChildId`。汇总 `status` 可为 `in_progress`（专注子任务）、`children_complete`（全部子任务已完成）、`children_waiting`（剩余子任务均在等待）、`children_blocked`（剩余子任务都有等待条件或阻塞，且至少一项卡住）、`started`（任务组曾推进）或 `not_started`（尚未推进）。任务自身的 `status` 和全局 `activeId` 仍用于判断执行及计时。

`hasProgress` 为只读布尔字段，值为真时表示任务本身或其子任务曾开始或完成，值为假时省略。

支持 Codex（`codex`）、Claude Code（`claude`）、WorkBuddy（`workbuddy`）和其他 Agent（`custom`）。一个会话同一时间关联一个待处理步骤，以便将回调归到正确任务。不同会话可并行，同一个任务可以关联多个会话。

自动回报需要客户端配置 Hook 或调用 API。把 [agent-hook.ps1](agent-hook.ps1) 的绝对路径加入客户端的命令型 Hook，例如 `powershell.exe -NoProfile -ExecutionPolicy RemoteSigned -File "C:\path\to\agent-hook.ps1" -Provider codex`。Codex 使用 `UserPromptSubmit`、`PermissionRequest`、`PostToolUse`、`Stop`。Claude Code 将参数改为 `-Provider claude`，可另外配置支持的 `StopFailure`。配置位置和信任步骤参照各客户端的 Hooks 文档。脚本从标准输入提取会话和事件，只将状态信息发给本机「接着做」。

其他集成可直接发送 `{"provider":"custom","sessionId":"agent-session","turnId":"turn-1","event":"Stop"}` 至 `POST /agent-events`。回合结束会进入「待验收」，待批准进入「卡住」。要附带进展或结果说明，调用 `agent_update`。

## WorkBuddy

用 PowerShell 7 在项目目录运行 `pwsh -File .\setup-workbuddy-hook.ps1`。脚本向 WorkBuddy 的 `settings.json` 合并命令 Hook，保存修改前的配置备份，可重复执行。配置默认在 `%USERPROFILE%\.workbuddy`，也可以通过 `WORKBUDDY_CONFIG_DIR` 或脚本的 `-ConfigPath` 指定。已有会话需重新加载配置，可在 WorkBuddy 空闲时从托盘退出后重开。

在「接着做」里关联 Agent，来源选择 WorkBuddy，填写会话 ID。通过 API 关联时使用 `"provider":"workbuddy"`。桌面版会话地址 `workbuddy://chat/<会话ID>` 的末段就是 ID。可以先关联，再让 WorkBuddy 执行对应步骤。

如果手上没有会话地址，可以按最近修改时间查看本地会话 ID。

```powershell
$workBuddyDir = $env:WORKBUDDY_CONFIG_DIR
if (!$workBuddyDir) { $workBuddyDir = Join-Path $env:USERPROFILE '.workbuddy' }
Get-ChildItem (Join-Path $workBuddyDir 'projects') -Recurse -File -Filter '*.jsonl' |
  Where-Object BaseName -Match '^[0-9a-f-]{36}$' |
  Sort-Object LastWriteTime -Descending |
  Select-Object -First 10 @{Name='SessionId'; Expression={$_.BaseName}}, LastWriteTime
```

已关联的会话在提交新指令后进入「进行中」，在权限请求时进入「卡住」，工具执行后恢复，回合结束时进入「待验收」。验收由用户确认。需要 WorkBuddy 和「接着做」都在运行，Hook 只向本机 API 发送会话标识和事件类型。

优先级从最高到最低为 `p0` 到 `p6`，新任务默认 `p3`。API 返回小写值，提交时也接受大写。旧值 `urgent`、`high`、`normal`、`low` 分别对应 `p0`、`p1`、`p3`、`p6`。旧调用仍可提交这些值，或省略优先级并传 `urgent: true` 设置为 `p0`。只有已开放且可开始或续做的任务进入建议列表，到期的等待任务在解除等待后可重新进入列表。

接口用 HTTP 状态码和 `error` 字段返回错误。无效令牌为 `401`，请求体无效为 `400`，任务操作不符合当前状态或字段规则为 `422`，小窗尚未就绪为 `503`。

测试时可在启动应用前设置 `JIEZHEZUO_DATA_DIR` 为独立目录。该实例在这里保存任务和 `api.json`，可以并行运行。
