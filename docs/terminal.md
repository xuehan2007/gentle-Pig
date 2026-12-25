# gentle-Pig 终端版使用说明

`gentle-Pig.exe` 就是一个**完整版 PiG**（把 gentle-Pig 组合包编译进去的单文件，零 Node、零 Go）。
它既能给 GPUI 桌面端当后端（`--mode rpc`），也能像 gentle-pi 的终端版一样直接在终端里用。

## 1. 先准备配置（首次用）

`gentle-Pig.exe` 需要知道去哪找模型和设置。两种方式任选：

**方式 A：跟着 exe 放（便携）**

在 exe 同目录建 `agent\` 和 `pig-home\` 两个文件夹，然后把 `examples\` 里的文件复制进 `agent\`：

```
gentle-Pig.exe
启动后端.cmd
agent\
  models.json     ← 模型供应商（必填）
  settings.json   ← 默认模型、压缩设置
  mcp.json        ← MCP 服务器（可选）
pig-home\         ← PiG 自己的缓存/文档（自动生成）
```

`启动后端.cmd` 会自动把 `PIG_HOME` 和 `PIG_CODING_AGENT_DIR` 指到这两个目录。

**方式 B：手动设环境变量**

```cmd
set PIG_HOME=D:\gentle\pig-home
set PIG_CODING_AGENT_DIR=D:\gentle\agent
gentle-Pig.exe
```

`models.json` 最小示例（接本地 magpie 网关，或任何 OpenAI 兼容接口）：

```json
{
  "providers": {
    "magpie": {
      "baseUrl": "http://127.0.0.1:3425/v1",
      "api": "openai-completions",
      "apiKey": "local",
      "models": [
        { "id": "auto/deepseek-v4.1-flash", "name": "DeepSeek V4.1 Flash", "contextWindow": 1000000, "maxTokens": 16384 }
      ]
    }
  }
}
```

`settings.json` 最小示例：

```json
{
  "defaultProvider": "magpie",
  "defaultModel": "auto/deepseek-v4.1-flash",
  "compaction": { "enabled": true, "reserveTokens": 40000, "keepRecentTokens": 20000 }
}
```

## 2. 终端怎么用

| 想做什么 | 命令 |
| --- | --- |
| 进入终端界面（TUI） | `gentle-Pig.exe` 或 `启动后端.cmd` |
| 一次性问一句就退出 | `gentle-Pig.exe -p "帮我看看这个目录有什么"` |
| 继续当前目录上一次会话 | `gentle-Pig.exe -c` |
| 挑一个历史会话恢复 | `gentle-Pig.exe -r` |
| 指定模型 | `gentle-Pig.exe --model auto/deepseek-v4.1-flash` |
| 只读模式（不给写/执行工具） | `gentle-Pig.exe --tools read,grep,find` |
| 不保存会话 | `gentle-Pig.exe --no-session` |
| 当 GPUI 后端（RPC） | `gentle-Pig.exe --mode rpc` |
| 查版本 | `gentle-Pig.exe --version` |
| 全部参数 | `gentle-Pig.exe --help` |

> 双击 `gentle-Pig.exe` 会弹一个控制台窗口直接进 TUI；如果闪退，请打开 cmd 在那个目录里运行它看报错（通常是没配 `agent\models.json`）。

### TUI 里常用的斜杠命令

| 命令 | 作用 |
| --- | --- |
| `/help` | 看当前可用的命令 |
| `/model` | 切模型 |
| `/btw <问题>` | 旁问（不打断主任务，`pig-btw-go` 提供） |
| `/context`、`/tools`、`/cost`、`/prompts` | 看上下文用量、工具列表、花费、提示词（`context-info` 提供） |
| `/run-chain`、`/subagents-fleet` | 子代理链与舰队（`pi-subagents` 提供） |
| `/mcp` | 看 MCP 服务器（engram 等） |
| `/reload` | 重载扩展 |
| `/quit` | 退出 |

## 3. 内置了什么

`gentle-Pig.exe` 已把 6 个扩展融合进二进制（不需要再装）：

| 扩展 | 提供 |
| --- | --- |
| `gentle-desktop-go` | GPUI 桌面 RPC：提问卡片、todo、生成式 UI、浏览器、屏幕、画布、设计评审 |
| `pig-web-access-lean` | `web_access` 联网搜索/抓取 |
| `pig-btw-go` | `/btw` 旁问 |
| `context-info` | `/context` `/tools` `/cost` `/prompts` |
| `pi-subagents` | `subagent` 工具 + 子代理链 |
| `sol-pig` | 上下文压缩 / 观察包 / 行动融合（SoL-Pi 的四个机制） |
| `pig-mcp-adapter` | 保留 `mcp.json` 的 MCP 工具（如 engram） |

## 4. 和 GPUI 桌面端的关系

同一个 exe 两种用法：

- **终端**：`gentle-Pig.exe`（TUI）
- **桌面端**：GPUI 的 `GENTLE_SHELL_BIN` 指向 `启动后端.cmd`（或直接指 `gentle-Pig.exe`），GPUI 用 `--mode rpc` 拉起它

两者共用同一份 `agent\` 数据（会话、模型、技能、AGENTS.md），所以终端里开的会话桌面端也能看到。

## 5. 目录说明

| 路径 | 内容 |
| --- | --- |
| `agent\models.json` | 模型供应商 |
| `agent\settings.json` | 默认模型、压缩、TUI 主题等 |
| `agent\mcp.json` | MCP 服务器 |
| `agent\sessions\` | 会话记录（jsonl） |
| `agent\skills\` | 技能（如 `checkupdate`） |
| `agent\AGENTS.md` | 项目/全局指令 |
| `pig-home\` | PiG 的配置根：文档、缓存、状态 |
