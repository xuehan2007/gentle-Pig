---
name: ok-use
description: 自动使用的 Windows 外部桌面控制（不用用户提醒）：操作 Gentle Shell 之外的窗口（屏幕外/后台点击输入、UIA 控件树、读控件文字、截图、启停切换窗口）。用一次性 ok-use Python 客户端，不常驻；仅不要用于 Gentle Shell 自己的界面/内嵌浏览器（用内置 screen/browser）。
---

# ok-use（按需 Windows 桌面控制）

这不是常驻 MCP，而是**一次性脚本**：每次调用启动 ok-use Python 客户端、执行、退出，不占后台内存。默认 `--admin off`、不弹 UAC。

## 怎么调（用 bash 工具）

```bash
OK="/d/Gentle Shell Gpui/data/agent/tools/ok-use.sh"
"$OK" help                                    # 列出全部 31 个工具
"$OK" list_windows '{}'                       # 列窗口（hwnd/title/process/rect/controllable/elevated）
"$OK" inspect_window '{"window":"Notepad"}'   # 判断窗口类型（accessible_app / 纯截图）
"$OK" find_elements '{"window":"Notepad","interactive_only":true,"max_results":30}'
"$OK" element_text '{"window":"Notepad"}'     # 读文档/控件文字（比截图省 token）
"$OK" element_action '{"element":"e5","action":"invoke"}'
"$OK" set_text '{"window":"Notepad","text":"hello"}'    # 后台写输入框
"$OK" type_text '{"window":"Notepad","text":"hi"}'
"$OK" key '{"key":"ctrl+s","window":"Notepad"}'
"$OK" screenshot '{"window":"Notepad","path":"/d/pi-data/tmp/okuse-shot.png","max_size":1200}'
"$OK" batch '{"steps":[{"tool":"element_action","args":{"element":"e5","action":"invoke"}},{"tool":"wait","args":{"seconds":1}}]}'
```

- `window` 可以用标题、进程名或 hwnd；`eN` 元素 id 只在界面变化前有效，操作前现查。
- JSON 用单引号包起来；结果是一行 JSON；失败返回 `{"error": "..."}`。
- 每次调用约 0.7–1.5 秒启动开销；一次要连做多步时，可用 `batch` 或少次调用省往返。
- 截图只返回路径/尺寸，不把图片直接塞上下文；需要看时用内置 read 查看文件。
- 不要 `--admin full`（不接管理权限）；需要 UAC 窗口时再临时单独处理。
- 如果某工具参数不确定，`help` 只列名字；读 `C:\Users\38065\AppData\Roaming\uv\tools\ok-use\Lib\site-packages\ok_use\server.py` 里的 `@tool()` 函数签名即可。

## 什么时候用

- 要操作 **Gentle Shell 之外**的 Windows 程序（记事本、资源管理器、设置、Electron 应用、Office、游戏等）。
- 需要后台操作、不想抢键盘鼠标/焦点，或要读 UIA 控件文字省截图 token。
- 需要列出/启动/切换/关闭窗口、批量表单输入、读对话框消息。

## 什么时候不用

- Gentle Shell 自己的界面/内嵌网页 → 用内置 `screen` / `browser`。
- 只是看一眼屏幕截图且不需要交互 → 内置 screen 更快。
