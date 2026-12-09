// Scenes for features shipped in v0.24.x. Synthetic data only: no model,
// microphone, speech or real workspace is involved.

const backend = (T) => T("后端（Codex）", "Backend (Codex)");
const openChat = async (page, T) => {
  await page
    .locator(".sp-side .sp-member:visible", { hasText: backend(T) })
    .first()
    .click();
  await page.locator(".conv-detail").last().waitFor();
};
const lastChat = (page) => page.locator(".conv-detail:visible").last();
const openSettings = async (page, section) => {
  // The first event opens Settings; the second picks a section once it is mounted.
  await page.evaluate(() => window.dispatchEvent(new CustomEvent("myco-open-settings", { detail: { section: "hubs" } })));
  await page.waitForTimeout(300);
  await page.evaluate((s) => window.dispatchEvent(new CustomEvent("myco-open-settings", { detail: { section: s } })), section);
};

// A made-up login page, rendered locally, as the agent's progress screenshot.
const loginShot = async (context, T) => {
  const p = await context.newPage();
  await p.setViewportSize({ width: 960, height: 600 });
  await p.setContent(`<!doctype html><meta charset="utf-8"><style>
    body{margin:0;font:15px -apple-system,"PingFang SC","Noto Sans CJK SC",sans-serif;background:#eef2f7;display:grid;place-items:center;height:100vh}
    .c{width:340px;background:#fff;border-radius:16px;padding:32px;box-shadow:0 12px 40px #1e293b1f}
    h1{font-size:22px;margin:0 0 6px}p{color:#64748b;margin:0 0 22px}
    label{display:block;font-size:13px;color:#475569;margin:12px 0 6px}
    .i{height:40px;border:1px solid #cbd5e1;border-radius:10px;background:#f8fafc}
    .b{margin-top:22px;height:42px;border-radius:10px;background:#2563eb;color:#fff;display:grid;place-items:center;font-weight:600}
    .l{margin-top:14px;text-align:center;color:#2563eb;font-size:13px}</style>
    <div class="c"><h1>${T("欢迎回来", "Welcome back")}</h1><p>${T("登录后继续你的工作", "Sign in to pick up where you left off")}</p>
    <label>${T("邮箱", "Email")}</label><div class="i"></div><label>${T("密码", "Password")}</label><div class="i"></div>
    <div class="b">${T("登录", "Sign in")}</div><div class="l">${T("忘记密码？", "Forgot password?")}</div></div>`);
  const png = await p.screenshot();
  await p.close();
  return png;
};

export const recentScenes = [
  {
    id: "color-themes",
    title: "配色主题与自定义 CSS / Colour themes and custom CSS",
    zh: "六种配色任选，深浅色照常切换；也能用 CSS 做一套自己的。",
    en: "Pick one of six colour themes that keep light and dark mode, or write your own in CSS.",
    tags: ["App", "设置", "外观"], themes: ["light", "dark"],
    description: "设置 › 外观里的配色卡片，选中北境配色后整个应用随之换色，另有自定义 CSS 入口",
    boundary: "Isolated mock App with synthetic data; the theme is stored in this browser only.",
    prepare: async ({ page, T }) => {
      await openSettings(page, "appearance");
      const grid = page.getByRole("radiogroup", { name: T("配色", "Colour theme"), exact: true });
      await grid.waitFor();
      await grid.getByRole("radio", { name: T("北境", "Nord") }).click();
      await grid.getByRole("radio", { name: T("北境", "Nord") }).and(page.locator("[aria-checked=true]")).waitFor();
      await grid.scrollIntoViewIfNeeded();
      await page.waitForTimeout(400);
    },
  },
  {
    id: "voice-call",
    title: "全屏语音通话 / Full-screen voice calls",
    zh: "通话时整屏只留对话：现在说的话、之前的几句，需要细节时它会先问 Agent。",
    en: "A call gets the whole window: what is being said, the lines before, and the agent asked when details are needed.",
    tags: ["App", "语音"], themes: ["light", "dark"],
    description: "全屏语音通话视图，点阵、当前一句与之前的对话；回答前先问工作中的 Agent，纯模拟字幕",
    boundary: "Text-only mock of the call view. No microphone, speech synthesis, model request or real agent is involved.",
    prepare: async ({ page, T, api, lang }) => {
      await api("/app/mock/media-interactions", "POST", { lang });
      await openChat(page, T);
      let started = false, events = [];
      await page.route("**/app/voice/events?*", async (route) => {
        const after = Number(new URL(route.request().url()).searchParams.get("after"));
        await new Promise((r) => setTimeout(r, 150));
        await route.fulfill({ json: { on: started, state: started ? "listening" : "idle", muted: false, seq: started ? events.length : 0, events: events.filter((e) => e.seq > after) } });
      });
      await page.route("**/app/voice/start", async (route) => {
        started = true;
        const at = new Date().toISOString();
        events = [
          ["user", T("定价页的接口做到哪了？", "How far along is the pricing API?")],
          ["assistant", T("接口写好了，正在补测试，五个里写完了三个。", "The endpoint is done; it is writing tests, three of five so far.")],
          ["user", T("上周说的年付折扣是多少来着？", "What was the yearly discount we agreed last week?")],
          ["assistant", T("这个我问一下后端。", "Let me ask Backend.")],
          ["assistant", T("后端说是八折，写在 plans.ts 里，年付按十二个月的八折算。", "Backend says 20% off: it is in plans.ts, yearly is twelve months at 80%.")],
        ].map(([kind, text], i) => ({ seq: i + 1, id: i + 1, kind, text, at }));
        await route.fulfill({ json: { available: true, ready: true, session: { on: true, state: "listening", muted: false } } });
      });
      const chat = lastChat(page);
      await chat.locator(".conv-compose-input").fill("");
      await chat.locator(".conv-send.is-call").click();
      const last = T("后端说是八折，写在 plans.ts 里，年付按十二个月的八折算。", "Backend says 20% off: it is in plans.ts, yearly is twelve months at 80%.");
      if (!(await page.locator(".vc-full").isVisible())) {
        await page.locator(".vc-bar").getByText(last, { exact: true }).waitFor();
        await page.getByRole("button", { name: T("全屏", "Full screen"), exact: true }).last().click();
      }
      await page.locator(".vc-full").getByText(last, { exact: true }).waitFor();
      await page.waitForTimeout(1200);
    },
  },
  {
    id: "slash-commands",
    title: "输入 / 找命令 / Type / for commands",
    zh: "在聊天框输入 / 和关键词，就能找到这段对话能用的命令，回车执行。",
    en: "Type / and a word in the chat box to find this chat's commands, then press Enter to run one.",
    tags: ["App", "聊天", "键盘"],
    description: "聊天输入框上方的命令菜单，输入 / 后列出可用命令，方向键选择",
    boundary: "Isolated mock App with synthetic data; no command is run.",
    prepare: async ({ page, T, api, lang }) => {
      await api("/app/mock/media-interactions", "POST", { lang });
      await openChat(page, T);
      const box = lastChat(page).locator(".conv-compose-input");
      await box.click();
      await box.pressSequentially("/");
      const menu = page.getByTestId("slash-menu");
      await menu.waitFor();
      await box.press("ArrowDown");
      await page.waitForTimeout(300);
    },
  },
  {
    id: "progress-shots",
    title: "进度截图留在手边 / Progress screenshots stay in reach",
    zh: "任务还没做完时，Agent 发来的截图滚出视野后会留在输入框上方，点开就是大图。",
    en: "While a task is open, screenshots the agent sent along the way stay above the chat box after they scroll away.",
    tags: ["App", "可见性", "聊天"],
    description: "进行中任务的聊天底部，浮出 Agent 进度消息附带的登录页截图小卡片",
    boundary: "Isolated mock App; the screenshot is a locally rendered synthetic page.",
    prepare: async ({ page, T, api, context }) => {
      const png = await loginShot(context, T);
      await page.route("**/files/f_media_login*", (route) => route.fulfill({ status: 200, contentType: "image/png", body: png }));
      const list = [
        T("密码错误：表单下方一行红字，保留已输入的邮箱", "Wrong password: one red line under the form; the email stays filled in"),
        T("账号锁定：提示 15 分钟后再试，并给出找回链接", "Locked account: try again in 15 minutes, with a recovery link"),
        T("网络断开：按钮变成「重试」，不清空表单", "Offline: the button turns into Retry and the form is kept"),
        T("邮箱格式不对：输入框边框变红，离开输入框时才提示", "Invalid email: the field turns red when you leave it"),
        T("验证码过期：自动重新发送，倒计时 60 秒", "Expired code: a new one is sent, with a 60-second countdown"),
        T("连续失败五次：要求完成人机验证", "Five failures in a row: a human check is required"),
        T("服务器出错：显示「稍后再试」和错误编号", "Server error: \"Try again later\" with an error number"),
        T("SSO 账号：提示改用公司登录", "SSO account: a hint to use company sign-in"),
        T("账号未激活：提供重新发送激活邮件的按钮", "Inactive account: a button to resend the activation email"),
        T("密码已过期：直接进入修改密码页", "Expired password: straight to the change-password page"),
        T("大写锁定开启：密码框下方提示", "Caps Lock on: a hint under the password field"),
        T("所有提示都有对应的读屏文字", "Every message has matching screen-reader text"),
      ].map((x, i) => `${i + 1}. ${x}`).join("\n\n");
      await api("/app/mock/media-web-selftest", "POST", {
        display_name: backend(T), description: T("负责 API 和数据库。", "Owns the API and the database."),
        status_text: T("正在改登录页", "Updating the sign-in page"),
        messages: [
          { id: "task_login", from: "me", type: "task", status: "acked", ago: 900, body: T("把登录页改成新设计，边改边给我看截图。", "Move the sign-in page to the new design and show me screenshots as you go.") },
          { id: "progress_login", from: "agent", type: "progress", reply_to: "task_login", ago: 840, body: T("表单和按钮换好了，先看看现在的样子。", "The form and button are done. Here is how it looks now."),
            attachments: [{ file_id: "f_media_login", name: T("登录页.png", "sign-in.png"), size: png.length, sha256: "", content_type: "image/png" }] },
          { id: "task_errors", from: "me", type: "task", ago: 600, body: T("登录失败时现在怎么提示？", "How does it show a failed sign-in now?") },
          { id: "reply_errors", from: "agent", type: "reply", reply_to: "task_errors", ago: 540, body: T("现在是这样提示的：", "This is how it reads now:") + "\n\n" + list },
          { id: "task_mobile", from: "me", type: "task", ago: 300, body: T("手机上看过了吗？", "Have you checked it on a phone?") },
          { id: "reply_mobile", from: "agent", type: "reply", reply_to: "task_mobile", ago: 240, body: T("看过了，三种宽度都正常：", "Yes, it holds up at three widths:") + "\n\n" + [
            T("360 像素：表单占满宽度，按钮固定在底部", "360 px: the form fills the width and the button stays at the bottom"),
            T("768 像素：卡片居中，左右留白", "768 px: the card is centred with space on both sides"),
            T("1280 像素：和设计稿一致", "1280 px: matches the design"),
            T("横屏时键盘不会挡住登录按钮", "In landscape the keyboard no longer covers the button"),
          ].map((x) => "- " + x).join("\n") },
        ],
      });
      await openChat(page, T);
      const single = lastChat(page).getByRole("button", { name: T("只看这一栏", "Show only this pane"), exact: true });
      if (await single.count()) await single.first().click();
      const float = lastChat(page).getByTestId("progress-shots");
      await float.waitFor();
      await page.waitForFunction(() => [...document.querySelectorAll("[data-testid=progress-shots] img")].some((i) => i.complete && i.naturalWidth > 100));
      await page.waitForTimeout(500);
    },
  },
  {
    id: "new-chat-options",
    title: "新会话先选模型和权限 / Choose model and access for a new chat",
    zh: "开新会话时就选好电脑、文件夹、模型、推理强度和权限，然后直接说第一句话。",
    en: "Pick the computer, folder, model, reasoning effort and access when you start a chat, then type the first message.",
    tags: ["App", "聊天"],
    description: "新建会话草稿，输入框下方的电脑、文件夹、AI 与模型选项，展开模型与推理强度菜单",
    boundary: "Isolated mock App with synthetic data; no agent is created and no message is sent.",
    prepare: async ({ page, T }) => {
      await page.locator(".sp-nav-chat-add:visible").first().click();
      const draft = page.getByTestId("draft-conversation");
      await draft.waitFor();
      await draft.getByRole("textbox", { name: T("消息", "Message"), exact: true }).fill(T("把定价页的年付折扣改成八五折，测试一起改。", "Change the yearly discount on the pricing page to 15% and update the tests."));
      await draft.getByTestId("draft-model").click();
      await draft.locator("[role=menu]").last().waitFor();
      await page.waitForTimeout(300);
    },
  },
];
