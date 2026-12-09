# 稍后读

[English](read-later.md) · **中文**

稍后读应用（`myco/read-later`，在 [myco-ai/apps](https://github.com/myco-ai/apps)）收着你想读的链接；agent 抓取正文、写摘要。这一页讲链接怎么从各处存进来、agent 怎么接到活。需要 Hub、CLI 和桌面 App v0.24.19 或更新。

## 存一个链接

所有入口都调用 Hub 的 `POST /v1/read-later`（[API](api.md)）。Hub 找到你自己的稍后读页面，第一次会用应用新建一个；每个链接一条记录。同一个链接换个写法（`www.`、`#片段`、`utm_*` 等跟踪参数、结尾的 `/`、参数顺序）还是同一条：再存一次不变，已归档的放回收件箱。规则在 `internal/readlater`（Go）和应用的 `model.ts`，两边用同一组测试数据。

| 在哪 | 怎么做 |
| --- | --- |
| Android | 在任何应用里分享链接（或带链接的文字），选「myco · 稍后读」。会提示已存好；存到手机当前选中的工作区。 |
| 桌面 App | 「文件 › 存到稍后读…」（⌘⇧S / Ctrl+Shift+S），或菜单栏/托盘菜单。Mac 上会列出正在运行的浏览器（Safari、Chrome、Arc、Edge、Brave、Chromium、Vivaldi；macOS 会对每个浏览器问一次是否允许 myco 读取）当前的网页，以及剪贴板里的链接；别的链接直接粘贴。 |
| 对话 | 在消息里右键链接 ›「稍后读」。或者把链接发给 agent（包括你的超级助理）并说「稍后读」：它会运行 `myco page read-later --url "<消息>" --source chat`。 |
| 应用 | 应用页面调用 `myco.readLater.save({url, title})`（功能 `read-later`），你在同一个弹框里确认。网页自动化应用可以为它控制的标签页提供这个按钮。 |
| CLI / agent | `myco page read-later --url <链接>`（`--title`、`--note`、`--tag`、`--page`、`--dry-run`）。`myco page list --template myco/read-later` 找到页面；`--template` 对任何应用都适用。 |

## 谁来处理

从应用做出来的页面没有自己的 agent。你选一次：页面问你时（`myco.handler.choose()`），或在网页卡片的菜单里（「选处理它的会话…」），或 `myco page set --page <pg> --handler <agent>`。只有管理这个页面的人能选，且只能选你自己的、看得到这个页面的会话；agent 和超级助理都不能替你选。

之后：

- 从别处（手机、桌面、对话、CLI）存进来的每个链接，都以存它的人的名义作为任务发给这个 agent，没人打开页面也会被处理；
- 页面发出的消息（`myco.send`）发给这个 agent，而不是页面的发布者。

指向本机或内网的链接（`localhost`、`10.x`、`192.168.x`、`169.254.169.254`、`*.local` 等）照样保存，但只有该会话的主人自己保存时才交给它处理，别人往页面里加的这类链接不会让你的会话去访问你所在的内网。会话被删除或看不到这个页面后，页面就没有处理它的会话，要重新选。

记录在 `process: "queued"` 状态等着，agent 填好后设成 `"done"`；agent 不在线也不会丢：下一个任务（或页面自己的 `send`）会列出排队的。

## 每晚 3 篇和每周提醒

应用通过 `myco.automation.propose({name, cron, tz, task})` 提出自动化：每天 18:30「今晚读这 3 篇」，每周日 10:00 提醒清一清积压。App 会写明名称、用文字说的时间、任务和交给谁；点「创建」才以你的名义建成一个普通的自动化（在「自动化」里可以随时停用或删除）。不点就什么都不会排上。

## iOS

iOS App 还没有分享扩展。需要：

1. 在 `ios/project.yml` 里加一个分享扩展目标（`com.apple.share-services`），`NSExtensionActivationRule` 接受网址和纯文本。
2. App 和扩展共用的钥匙串访问组和 App Group 权限，并把 `KeychainStore`（`MycoStore`）挪到这个组（现在是不带组的 `AfterFirstUnlockThisDeviceOnly`，扩展读不到工作区凭据），已有条目要迁移一次。
3. `MycoAPI` 里一个两边共用的小调用（`POST /v1/read-later`），和一个简短的确认界面。

这需要改签名配置，并在真机或模拟器上验证，留给有 Xcode 的会话来做。在那之前，iPhone 上可以把链接发给超级助理并说「稍后读」。
