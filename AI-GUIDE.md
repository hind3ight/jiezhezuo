# AI 会话关联使用指南

AI 会话关联默认关闭。启用后，「接着做」可把本地任务和 Codex、Claude Code、WorkBuddy 等客户端的会话关联起来，汇总步骤状态并提供会话跳转。你仍在原客户端下达指令、审批和查看结果。

## 启用和关闭

从系统托盘退出「接着做」，在项目目录打开 PowerShell，运行：

```powershell
$env:JIEZHEZUO_AGENT_ENABLED = '1'
Start-Process -FilePath '.\dist\JieZheZuo-v8.exe'
```

这个设置只影响由当前 PowerShell 会话启动的进程。要关闭，从托盘退出后，清除变量，再启动应用：

```powershell
Remove-Item Env:JIEZHEZUO_AGENT_ENABLED -ErrorAction SilentlyContinue
Start-Process -FilePath '.\dist\JieZheZuo-v8.exe'
```

关闭期间，旧关联保存在数据库里，任务可手动开始和完成，会话事件会被忽略。重新启用后，未完成任务会显示上次保存的会话状态。可以按原会话的实际情况，在队列里手动更新状态或解除关联。

## 第一次使用

1. 在原客户端打开对应会话，获取会话 ID。Codex 或 WorkBuddy 桌面会话地址的最后一段是会话 ID。也可填写可打开的 HTTP 或 HTTPS 会话地址。
2. 在「接着做」的任务卡上点「关联 Agent」，选来源，填写名称和这次要做的步骤。需要自动回报时填写会话 ID。同一个任务可以关联多个会话，同一个会话一次对应一个待处理步骤。
3. 回到原客户端发出指令。安装 Hook 后，新指令、权限请求和回合结束等事件会回报到「接着做」。也可以在任务队列里手动更新状态。
4. 在任务队列查看「进行中」「卡住」和「待验收」，点「打开会话」查看或处理结果。确认结果后点「验收步骤」。所有待处理步骤完成，且任务满足其他条件时，才能继续该任务。

## 自动回报

自动回报需要安装客户端的 Hook，也就是在会话发生指定事件时运行的本地脚本。先关联会话，再触发新事件。已发生的事件不会补传。

- **WorkBuddy** 在项目目录运行 `pwsh -File .\setup-workbuddy-hook.ps1`。脚本会合并 Hook 设置并保留原配置备份，执行后重启 WorkBuddy 以加载配置。
- **Codex 和 Claude Code** 按 [API 文档中的 Hook 示例](API.md) 配置 `agent-hook.ps1` 的绝对路径和客户端来源。仓库的 [Codex Hook 配置](.codex/hooks.json) 也可作为参考。
- **其他客户端** 支持通过本机 API 回报会话事件，参数见 [API 文档](API.md)。

状态没有变化时，先确认 `GET /home` 的 `agentEnabled` 是 `true`，再核对来源和会话 ID，并在原客户端触发一次新事件。
