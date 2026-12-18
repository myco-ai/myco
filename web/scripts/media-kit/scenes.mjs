import { interactionScenes } from "./interactions.mjs";
import { recentScenes } from "./recent.mjs";
import { coedit, design, motion, disk, servers, webAutomationLaunch, webAutomationLaunchVideo, webAutomationSelftest, webAutomationSelftestVideo } from "./apps.mjs";
const click = async (x) => {
  await x.first().click();
};
const nav = async (page, sel) => {
  await click(page.locator(sel + ":visible"));
  await page.waitForTimeout(650);
};
const member = async (page, T) => {
  await click(
    page.locator(".sp-side .sp-member:visible", {
      hasText: T("后端（Codex）", "Backend (Codex)"),
    }),
  );
  await page.locator(".conv-detail").last().waitFor();
};
const home = async () => {};
export const scenes = [
  {
    id: "web-automation-selftest",
    title: "Agent 录完自己验证 / Agents check their own recordings",
    zh: "Agent 录下网页操作，再自己回放一遍、核对数据，确认能用才把草稿交给你。",
    en: "An agent records browser steps, replays them itself and checks the data before handing you the draft.",
    tags: ["应用", "自动化", "网页自动化"], themes: ["light"],
    description: "myco 里和云端 Agent 的对话：录制、自测回放逐步打勾、数据一致，右侧是网页自动化的草稿；演示论坛数据",
    boundary: "Synthetic UI demonstration with demo forum data; no real workspace, native browser, grant or model request.",
    prepare: webAutomationSelftest,
    video: webAutomationSelftestVideo,
    videoSeconds: 30,
  },
  {
    id: "web-automation-launch",
    title: "跨电脑网页自动化 / Browser automation across computers",
    zh: "云端 Agent 安排任务，公司电脑执行网页脚本；每一步和结果在 myco 里看得见。",
    en: "A cloud agent coordinates; your office computer runs the browser script. Follow every step and result in myco.",
    tags: ["应用", "自动化", "协作"], themes: ["light"],
    description: "myco 侧边栏、云端 Agent 对话与网页自动化官方应用分屏，展示公司电脑上的订单导出步骤；纯演示数据",
    boundary: "Synthetic UI demonstration; no real workspace, native browser, model request or order export.",
    prepare: webAutomationLaunch,
    video: webAutomationLaunchVideo,
    videoSeconds: 28,
  },
  {
    id: "project-storage",
    title: "项目文件独立额度 / Project storage limits",
    zh: "图片和视频不再挤占文档名额，还能为每个项目单独增加文件空间。",
    en: "Keep images and videos separate from document slots, and give each project the storage it needs.",
    tags: ["设置", "用量"], themes: ["light", "dark"],
    description: "工作区设置中的项目文件额度，展示文件数量、总大小、独立上限和恢复默认值",
    prepare: async ({page,T}) => {
      const usage={files_used:76,docs_used:24,bytes_used:416*1024**2};
      await page.route("**/app/hubs/hub_studio/projects",async route=>{
        const response=await route.fetch(),data=await response.json();
        await route.fulfill({response,json:{...data,projects:data.projects.map(p=>p.name==="website"?{...p,...usage}:p)}});
      });
      await page.route("**/app/hubs/hub_studio/projects/website/storage",async route=>{
        const response=await route.fetch();await route.fulfill({response,json:{...await response.json(),...usage}});
      });
      await page.evaluate(()=>window.dispatchEvent(new CustomEvent("myco-open-settings",{detail:{section:"hubs"}})));
      await page.evaluate(()=>window.dispatchEvent(new CustomEvent("myco-open-settings",{detail:{section:"storage"}})));
      const card=page.locator('[data-setting="project-storage"][data-hub="hub_studio"]');
      await card.locator("select").selectOption("website");
      await card.getByRole("spinbutton",{name:T("文件数上限","File count limit"),exact:true}).fill("2000");
      await card.getByRole("spinbutton",{name:T("项目总大小上限（GiB）","Total project size limit (GiB)"),exact:true}).fill("4");
      await card.getByRole("button",{name:T("保存","Save"),exact:true}).click();
      await card.getByRole("status").filter({hasText:T("已保存","Saved")}).waitFor();
      await card.scrollIntoViewIfNeeded();
    },
  },

  {
    id: "browser-approved-version",
    title: "批准固定版本的网页自动化 / Approve a fixed browser script",
    zh: "先看清网址和代码，再让 Agent 在专用浏览器里运行你批准的版本。",
    en: "Review the URLs and code before an agent runs your approved version in a dedicated browser profile.",
    tags: ["应用", "权限与安全", "自动化"], themes: ["light", "dark"],
    description: "宿主的浏览器脚本批准框，展示固定版本、profile、网址和只读代码",
    prepare: async ({page,T}) => {
      await click(page.locator(".app-nav-item:visible",{hasText:T("官网改版","Website redesign")}));
      await page.evaluate(()=>window.dispatchEvent(new CustomEvent("myco-open-page",{detail:{kind:"page",hubId:"hub_studio",id:"pg_browser_review"}})));
      const frame=page.frameLocator(".pg-frame");await frame.locator("h1").waitFor();
      const request={script_id:"monthly_report",version:3,profile:"profile_work",script:{name:T("月报检查","Monthly report check"),profile:"profile_work",start_url:"https://example.com/reports",params:[],on_error:"stop",graph:{nodes:[{id:"check-title",type:"js",code:"return document.title;"},{id:"open-summary",type:"navigate",url:"https://example.com/summary"}],edges:[["check-title","open-summary"]]}},scripts:{}};
      await frame.locator("body").evaluate((_body,request)=>{window.myco.browser.approvals.request(request).catch(()=>{});},request);
      await page.locator("[data-testid=browser-script-review]").waitFor();
    },
  },

  {
    id: "teamwork",
    title: "多 Agent 项目协作 / Multi-agent teamwork",
    zh: "把不同电脑上的 AI 组成团队，在一个项目里一起推进工作。",
    en: "Bring AI agents across computers together to work on one project.",
    tags: ["协作"],
    prepare: home,
  },
  {
    id: "progress",
    title: "任务过程实时可见 / Live task progress",
    zh: "不用反复追问，直接看到 AI 做到了哪一步。",
    en: "See what your agent is doing without asking for updates.",
    tags: ["可见性"],
    prepare: async ({ page, T }) => {
      await member(page, T);
      await page
        .locator(
          '.conv-detail:visible button.trace-head[aria-expanded="false"]',
        )
        .last()
        .click();
    },
  },
  {
    id: "named-page-links",
    title: "页面卡片自定义标题 / Named page links",
    zh: "一眼看清每张卡片指向哪条任务，页面来源也始终可见。",
    en: "See exactly which task each card opens, with its page source always visible.",
    tags: ["协作", "应用"], themes: ["light", "dark"],
    description: "聊天中的三张任务直达卡片，分别显示任务标题并保留团队看板来源，使用模拟数据",
    prepare: async ({ page, api, T }) => {
      await page.route("**/app/hubs/hub_studio/pages/pg_routes", async route => {
        const response = await route.fetch();
        await route.fulfill({response,json:{...await response.json(),name:T("团队任务看板","Team tracker")}});
      });
      const root = "http://192.168.1.20:7780/pages/pg_routes";
      const body = T("这三项可以直接打开查看：", "Open any of these tasks directly:") + "\n\n" + [
        `[${T("DEMO-12 · 检查新版首页","DEMO-12 · Review the homepage")}](${root}#i12)`,
        `[${T("DEMO-13 · 完善键盘快捷键","DEMO-13 · Keyboard shortcuts")}](${root}#i13)`,
        `[${T("DEMO-14 · 核对发布清单","DEMO-14 · Release checklist")}](${root}#i14)`,
      ].join("\n\n");
      await api("/app/mock/media-web-selftest", "POST", {
        display_name:T("后端（Codex）","Backend (Codex)"),description:T("整理项目里的任务链接。","Organizes project task links."),
        messages:[
          {id:"task_named_pages",from:"me",type:"task",status:"done",body:T("把待审阅的任务链接发给我，要能看清每个任务。","Send me the tasks to review, with a clear title for each one.")},
          {id:"reply_named_pages",from:"agent",type:"reply",reply_to:"task_named_pages",body},
        ],
      });
      await member(page,T);
      await page.locator('.pg-card-name').getByText(T("DEMO-12 · 检查新版首页","DEMO-12 · Review the homepage"),{exact:true}).waitFor();
      await page.locator('.pg-card-source').getByText(T("团队任务看板","Team tracker"),{exact:true}).first().waitFor();
    },
  },
  {
    id: "terminal",
    title: "云端 AI 使用本机终端 / Your computer, available to cloud agents",
    zh: "让云端 AI 用上你电脑里的仓库和工具，命令与输出随时可查。",
    en: "Let cloud agents use your local repos and tools, with commands and results visible.",
    tags: ["协作"],
    prepare: async ({ page }) => {
      await nav(page, ".sp-nav-pc");
      const i = page.locator(".term-input").first();
      await i.fill("go test ./...");
      await i.press("Enter");
      await page.waitForTimeout(8500);
    },
  },
  {
    id: "coedit",
    title: "和 Agent 共同编辑 / Co-edit with your agent",
    zh: "你和 AI 在同一个页面工作，修改马上看见。",
    en: "Work with your agent on the same page and see changes as they happen.",
    tags: ["协作", "应用"],
    prepare: coedit,
  },
  {
    id: "workflow",
    title: "可视化工作流 / Visual workflows",
    zh: "把写作、审查和修改串起来，每一步的结果都能追溯。",
    en: "Connect creation, review and revision, with results you can follow at every step.",
    tags: ["自动化", "可见性"],
    prepare: async ({ page }) => {
      await nav(page, ".sp-nav-workflows");
      await click(page.locator("[data-testid=workflows] .au-row"));
      await page.locator("[data-testid=workflow-detail]").waitFor();
    },
  },
  {
    id: "automation",
    title: "定时与事件自动化 / Scheduled and event-driven tasks",
    zh: "日报按时来，CI 出问题也能自动交给 AI 跟进。",
    en: "Get scheduled reports and send CI failures straight to an agent.",
    tags: ["自动化"],
    prepare: async ({ page }) => {
      await nav(page, ".sp-nav-auto");
      await page.locator("[data-testid=automations]").waitFor();
    },
  },
  {
    id: "permissions",
    title: "限时授权与撤销 / Time-limited access",
    zh: "由你决定 AI 能用哪台电脑、做什么，以及什么时候收回。",
    en: "Choose which computer an agent may use, what it may do and when access ends.",
    tags: ["权限与安全"],
    prepare: async ({ api, page, T }) => {
      await api("/app/mock/superagent-ask", "POST", {
        hub: "hub_studio",
        agent: "mbp-frontend",
        kind: "action_grant",
        machine: "Demo Mac",
        what: T(
          "查看 Demo Mac 的屏幕，5 分钟",
          "View Demo Mac’s screen for 5 minutes",
        ),
        reason: T(
          "检查演示应用的布局，不操作键盘鼠标。",
          "Inspect the demo layout without keyboard or mouse input.",
        ),
        permissions: ["remote.desktop.view"],
      });
      await page.reload();
      await page.locator(".sa-approval").first().waitFor();
    },
  },
  {
    id: "usage",
    title: "团队用量分析 / Team usage insights",
    zh: "看清哪些成员、项目和模型用了多少 token。",
    en: "See token usage by member, project and model.",
    tags: ["用量"], themes: ["light", "dark"],
    prepare: async ({ page }) => {
      await click(page.locator(".sp-switch .app-hub-trigger"));
      await click(page.locator("[data-testid=menu-usage]"));
      await page.locator(".usage-page").waitFor();
    },
  },
  {
    id: "sessions",
    title: "接入已有 AI 会话 / Connect existing AI sessions",
    zh: "不必从头配置，把正在用的 Claude Code 或 Codex 加进团队。",
    en: "Bring your existing Claude Code or Codex sessions into the team.",
    tags: ["协作", "设置"],
    prepare: async ({ page, T }) => {
      await click(
        page.locator(`[title="${T("添加 agent", "Add an agent")}"]:visible`),
      );
      await click(
        page
          .getByRole("dialog")
          .getByText(T("这台电脑", "This computer"), { exact: true }),
      );
    },
  },
  {
    id: "focus",
    title: "多对话分屏 / Side-by-side chats",
    zh: "把协调者和成员的对话并排放，少切窗口也能掌握上下文。",
    en: "Keep coordinator and member chats side by side without losing context.",
    description:
      "项目中的双栏对话，左侧协调者、右侧成员，同时查看上下文和任务进展",
    tags: ["协作", "可见性"],
    prepare: async ({ page, T }) => {
      await member(page, T);
      await page.locator(".conv-detail:visible").nth(1).waitFor();
    },
  },
  {
    id: "rich",
    title: "消息里的图表与交互卡片 / Rich answers in chat",
    zh: "AI 的答复可以直接变成图表、步骤和可操作的结果卡。",
    en: "Turn agent answers into diagrams, steps and actionable result cards.",
    tags: ["可见性"],
    prepare: async ({ api, page, T }) => {
      const card = {
        type: "Card",
        props: { title: T("发布检查", "Release check") },
        children: [
          {
            type: "Metric",
            props: {
              label: T("测试通过", "Tests passed"),
              value: "412",
              delta: "+12",
              tone: "success",
            },
          },
          {
            type: "Metric",
            props: {
              label: T("构建时间", "Build time"),
              value: "38s",
              delta: "−8s",
            },
          },
          {
            type: "Callout",
            props: {
              text: T(
                "检查已完成，等待你决定是否发布。",
                "Checks complete. Ready for your release decision.",
              ),
              tone: "success",
            },
          },
          {
            type: "Button",
            props: {
              label: T("准备发布", "Prepare release"),
              action: "reply",
              value: T("整理发布说明", "Prepare release notes"),
            },
          },
        ],
      };
      await api("/app/mock/media-message", "POST", {
        body:
          T("检查结果如下：", "Here are the results:") +
          "\n\n```myco-ui\n" +
          JSON.stringify(card) +
          "\n```",
      });
      await member(page, T);
      await page.locator(".ui-root").last().waitFor();
      await page.locator(".ui-root").last().scrollIntoViewIfNeeded();
    },
  },
  {
    id: "providers",
    title: "统一管理模型与服务商 / Manage models and providers",
    zh: "不用逐台电脑来回配置，在 App 里调整 Agent 的模型和服务商。",
    en: "Adjust agent models and providers from one App instead of visiting every computer.",
    tags: ["设置"],
    prepare: async ({ page }) => {
      await page.locator(".sp-nav-chat-sort").first().click();
      await page
        .getByRole("menuitem", { name: /管理成员|Manage members/ })
        .click();
      await page
        .locator(".mb-card", { hasText: /后端（Codex）|Backend \(Codex\)/ })
        .first()
        .click();
      await page.locator(".ms").waitFor();
      await page.locator(".ms .ms-fold").first().click();
      await page.locator(".ms").evaluate((e) => (e.scrollTop = e.scrollHeight));
    },
  },
  {
    id: "design",
    title: "可编辑设计与白板 / Editable designs and whiteboards",
    zh: "把想法变成能继续修改的画布，而不只是一张图片。",
    en: "Turn ideas into an editable canvas, not just a finished image.",
    tags: ["应用"],
    prepare: design,
  },
  {
    id: "motion",
    title: "动效视频创作 / Motion video creation",
    zh: "让 Agent 帮你组织分镜，在本机做出产品短片。",
    en: "Build a product short with agent-assisted scenes and local video export.",
    tags: ["应用"],
    prepare: motion,
  },
  {
    id: "recording",
    title: "录屏与重点剪辑 / Recording and focused edits",
    zh: "录完直接裁剪、加文字和重点放大，让演示更容易看懂。",
    en: "Trim recordings, add text and zoom into the details that matter.",
    tags: ["应用"],
    skip: "Native recording not available in the web mock. Editing fixture pending.",
  },
  {
    id: "disk",
    title: "可视化空间清理 / Visual disk cleanup",
    zh: "一眼找到占空间的大目录，再决定清理什么。",
    en: "Find the folders taking up space before deciding what to remove.",
    tags: ["应用"],
    prepare: disk,
  },
  {
    id: "remote",
    title: "远程桌面 / Remote desktop",
    zh: "离开电脑也能查看和操作自己的 Mac 或 Windows。",
    en: "View and control your Mac or Windows when you are away.",
    tags: ["应用"],
    skip: "Real desktop control requires the native remote component; no real desktop capture.",
  },
  {
    id: "servers",
    title: "SSH 服务器管理 / SSH Server Console",
    zh: "集中查看 Linux 状态和日志，也能给 Agent 指定服务器的限时权限。",
    en: "Inspect Linux status and logs, and grant an agent temporary access to one server.",
    tags: ["应用", "权限与安全"],
    prepare: servers,
  },
  {
    id: "project-scheduling",
    title: "协调者的权限 / Coordinator permissions",
    zh: "在一处决定协调者能在哪开 Agent、邀请成员和安排定时任务。",
    en: "Choose where coordinators can start agents, invite teammates and schedule tasks in one place.",
    tags: ["协作", "权限与安全", "自动化"], themes: ["light", "dark"],
    description: "项目成员页的协调者权限，集中展示定时任务、邀请和电脑授权",
    prepare: async ({ api, page, T }) => {
      await api("/app/hubs/hub_studio/projects/website/automation-permission", "PUT", { allowed: false });
      await api("/app/hubs/hub_studio/projects/website/agent-invites", "PUT", { allowed: false });
      await page.reload();
      await click(page.locator(".app-nav-item:visible", {hasText:T("官网改版", "Website redesign")}));
      await click(page.locator(".sp-head").getByRole("button", {name:T("项目资料", "Project notes")}));
      await click(page.locator("[data-testid=project-tabs]").getByRole("tab", {name:T("成员", "Members"), exact:false}));
      await page.locator("[data-testid=coordinator-permissions]").scrollIntoViewIfNeeded();
    },
  },
  {
    id: "automation-window",
    title: "有起止日期的自动化 / Bounded schedules",
    zh: "给定时任务设好起止时间，也可以只执行一次，到期自动停用。",
    en: "Set active dates or run a scheduled task once, with automatic stopping.",
    tags: ["自动化", "协作"], themes: ["light", "dark"],
    description: "自动化编辑器中的开始时间、结束时间和只跑一次选项",
    prepare: async ({page,T}) => {
      await click(page.locator(".sp-nav-auto:visible"));
      await click(page.locator(".ph").getByRole("button", {name:T("新建自动化", "New automation")}));
      const editor=page.locator("[data-testid=automation-editor]");await editor.waitFor();
      await editor.getByPlaceholder(T("比如：每天早上汇总 issue", "e.g. Morning issue summary")).fill(T("发布前检查", "Pre-release checks"));
      await editor.locator("textarea").fill(T("核对项目进展，整理发布检查清单。", "Review project progress and prepare the release checklist."));
      await editor.getByLabel(T("开始时间", "Starts at"),{exact:true}).fill("2026-11-26T09:00");
      await editor.getByLabel(T("结束时间", "Ends at"),{exact:true}).fill("2026-11-28T18:00");
      await editor.getByRole("checkbox",{name:T("只跑一次", "Run once"),exact:false}).check();
      await editor.locator("[data-testid=automation-date-editor]").scrollIntoViewIfNeeded();
    },
  },
  {
    id: "project-invites",
    title: "项目协调者邀请 Agent / Coordinator invitations",
    zh: "让项目协调者邀请新 Agent，是否需要逐次批准由你决定。",
    en: "Let project coordinators invite agents, with approval when you need it.",
    tags: ["协作", "权限与安全"],
    themes: ["light", "dark"],
    description: "项目成员设置中的协调者邀请开关，默认关闭，展示一次性邀请和成员权限说明",
    prepare: async ({ api, page, T }) => {
      await api("/app/hubs/hub_studio/projects/website/agent-invites", "PUT", { allowed: false });
      await page.reload();
      await click(page.locator(".app-nav-item:visible", {hasText:T("官网改版", "Website redesign")}));
      await click(page.locator(".sp-head").getByRole("button", {name:T("项目资料", "Project notes")}));
      await click(page.locator("[data-testid=project-tabs]").getByRole("tab", {name:T("成员", "Members"), exact:false}));
      await page.locator("[data-testid=project-agent-invites]").scrollIntoViewIfNeeded();
    },
  },
  {
    id: "project-invite-approval",
    title: "一键批准项目邀请 / Approve project invitations",
    zh: "看清谁将加入、归谁所有，再一键批准一次性邀请。",
    en: "See who will join and who owns the agent before approving an invitation.",
    tags: ["协作", "权限与安全"],
    themes: ["light", "dark"],
    description: "项目协调者的邀请批准卡，展示文档助手、24小时有效和普通成员权限",
    prepare: async ({ api, page, T }) => {
      await api("/app/mock/superagent-ask", "DELETE");
      await api("/app/mock/superagent-ask", "POST", {
        hub: "hub_studio", agent: "mbp-frontend", kind: "project_invite",
        reason: T("协助整理项目文档", "Help organize the project documentation"),
        payload: {invitation_id:"pinv_demo", project:"website", project_title:T("官网改版", "Website redesign"), display_name:T("文档助手", "Documentation assistant"), description:T("整理与校对项目文档", "Organize and review project documentation"), note:T("文档", "Documentation")},
      });
      await page.reload();
      await page.locator(".sa-approval").first().waitFor();
    },
  },

  {
    id: "watch-command",
    title: "命令盯着 / Local command watches",
    zh: "不用反复叫醒模型，后台定时检查命令；会话里能看到已脱敏的最近结果，并随时停止或延长。",
    en: "Check a command in the background without repeated model calls, with a redacted latest result and Stop or Extend controls.",
    tags: ["协作", "自动化"], themes: ["light", "dark"],
    description: "Agent会话顶部展开的命令盯着条，显示最近检查的脱敏结果、检查次数、起止时间及延长和停止按钮",
    prepare: async ({ page, T }) => {
      await page.route("**/app/hubs/*/watches*", async route => {
        if (route.request().method() !== "GET") return route.continue();
        const response = await route.fetch(), data = await response.json();
        for (const w of data.watches || []) if (w.agent === "build-backend" && w.state === "watching") {
          Object.assign(w, {kind:"command",what:T("构建部署成功", "Build deployment succeeds"),command:"echo pending",match:"^success$",every_sec:30,last_result:"build: pending [redacted]",checks:8});
        }
        await route.fulfill({response,json:data});
      });
      await member(page, T);
      const bar = page.locator(".conv-detail:visible [data-testid=watch-bar]").last();
      await bar.waitFor();
      await bar.locator(".watch-toggle").click();
      await bar.locator(".watch-result",{hasText:"build: pending [redacted]"}).waitFor();
    },
  },

  {
    id: "watch",
    title: "后台盯着，一眼看到 / Watching in the background",
    zh: "Agent 在后台等回复、等流水线时，会话顶部写着在等什么、还剩多久，可以延长或停止。",
    en: "While an agent waits for a reply or a pipeline, its chat says what it is waiting for and for how long, with Extend and Stop.",
    tags: ["可见性", "协作"], themes: ["light", "dark"],
    description: "Agent 会话顶部的「正在盯」条（展开：最近一次检查、起止时间），会话里结束的灰字，成员栏的「盯着 N」",
    prepare: async ({ page, T }) => {
      await member(page, T);
      const bar = page.locator(".conv-detail:visible [data-testid=watch-bar]").last();
      await bar.waitFor();
      await bar.locator(".watch-toggle").click();
      await bar.locator(".watch-result").waitFor();
    },
  },
  {
    id: "goal",
    title: "给会话一个目标 / A goal for a chat",
    zh: "设定一个目标和完成标准，Agent 空闲时按节奏被唤醒，一轮一轮往前推，每轮做了什么都看得到。",
    en: "Set a goal and when it counts as done; the agent is woken on schedule while idle and pushes it forward round by round, every round on record.",
    tags: ["自动化", "可见性"], themes: ["light", "dark"],
    description: "Agent 会话顶部的目标条（第几轮、下次唤醒、已进行多久，展开：终止条件、上一轮、下一步、每轮记录），以及成员栏的「目标中」",
    prepare: async ({ page, T }) => {
      await member(page, T);
      const bar = page.locator(".conv-detail:visible [data-testid=goal-bar]").last();
      await bar.waitFor();
      await bar.locator(".watch-toggle").click();
      await bar.locator(".goal-round").first().waitFor();
    },
  },
  {
    id: "machine-health",
    title: "机器负载与进程归属 / Machine pressure and process ownership",
    zh: "看清电脑负载和进程归属，确认后才结束可疑进程；来源未知的进程只告警。",
    en: "See machine pressure and process ownership, then confirm before ending a verified suspect.",
    tags: ["电脑", "权限与安全"], themes: ["light", "dark"],
    description: "电脑详情的机器健康面板，展示负载、可用内存、已知与未知进程，以及结束进程确认框；纯演示数据",
    prepare: async ({page,T}) => {
      // The showcase uses its own machine names/IDs; keep all data synthetic.
      await page.route("**/app/overview", async route => {
        const response=await route.fetch(), data=await response.json();
        for (const hub of data.hubs || []) for (const machine of hub.overview?.machines || []) {
          machine.can_stop_process=true;
          if (machine.hostname) machine.hostname="demo-"+machine.id.replace(/^m_/,"")+".local";
          machine.machine_health={at:new Date().toISOString(),runner_instance:"demo-runner",complete:true,alert:true,cores:8,load_metric:"load1_per_core",load_ratio:0.86,memory_total:16*1024**3,memory_available:2*1024**3,processes:[
            {pid:4101,name:"demo-worker",created:"demo-birth-1",cpu:99,memory:8388608,agent:"demo-coder",suspicious:true,ref:"demo-suspect"},
            {pid:4102,name:"legacy-worker",created:"demo-birth-2",cpu:95,memory:8388608,suspicious:false},
          ]};
        }
        await route.fulfill({response,json:data});
      });
      // The showcase computers run a myco too old for Files; answer it with a small synthetic tree.
      const ago=(h)=>new Date(Date.now()-h*3600e3).toISOString();
      const tree={
        "~":[["code",1,0,.2],["Documents",1,0,30],["Downloads",1,0,5]],
        "~/code":[["demo-shop",1,0,.2],["demo-blog",1,0,72]],
        "~/code/demo-shop":[["api",1,0,.3],["docs",1,0,48],["web",1,0,5],["design.pdf",0,1832440,280],["Makefile",0,58,140],["README.md",0,182,3],["go.mod",0,52,210],["notes.txt",0,40,2],["package.json",0,48,96]],
        "~/code/demo-shop/api":[["main.go",0,120,.3],["orders.go",0,2410,1]],
      };
      const text={"~/code/demo-shop/README.md":T("# demo-shop\n\n演示用的订单服务和它的网页。\n\n- `api/`：Go 写的接口\n- `web/`：React 页面\n\n```bash\nmake test\n```\n","# demo-shop\n\nA demo orders service and its web page.\n\n- `api/`: the Go API\n- `web/`: React pages\n\n```bash\nmake test\n```\n"),
        "~/code/demo-shop/notes.txt":T("- 周五发布\n- 文档站换新首页\n","- Ship on Friday\n- New docs home page\n")};
      await page.route("**/machines/*/files?*", async route => {
        const q=new URL(route.request().url()).searchParams, path=(q.get("path")||"~").replace(/\/+$/,"")||"~", roots=["~"];
        await new Promise(r=>setTimeout(r,200));
        if (q.get("read")==="1") { const t=text[path]; return route.fulfill({json:{path,roots,file:{size:(t||"").length||1832440,modified:ago(3),...(t?{text:t}:{binary:true})}}}); }
        if (q.get("thumbs")==="1") return route.fulfill({json:{path,roots,thumbs:{}}});
        return route.fulfill({json:{path,roots,entries:(tree[path]||[]).map(([name,dir,size,h])=>({name,dir:!!dir,size,modified:ago(h)}))}});
      });
      await page.reload();
      await nav(page,".sp-nav-computers");
      await click(page.locator(".pc-card"));
      await click(page.getByTestId("pc-tabs").getByRole("tab",{name:T("机器健康","Health")}));
      const health=page.getByTestId("machine-health");
      await health.locator(".mh-c-source.is-unknown").first().waitFor();
      await click(health.locator(".mh-proc",{hasText:"demo-worker"}).getByRole("button",{name:T("结束","End"),exact:true}));
      await page.getByRole("dialog",{name:T("结束这个进程？","End this process?")}).waitFor();
    },
    videoSeconds: 30,
  },

];

scenes.push({
  id: "voice-providers",
  title: "自由选择语音服务 / Choose your speech service",
  zh: "聊天模型和声音分开选择，豆包、MiniMax、OpenAI 随时切换，先试听再保存。",
  en: "Choose your chat model and speech service independently: Doubao, MiniMax or OpenAI, with a preview before saving.",
  tags: ["App", "语音", "设置"], themes: ["light", "dark"],
  description: "语音设置，聊天模型预设与豆包、MiniMax、OpenAI 服务选项，展示模型、音色和独立密钥输入",
  boundary: "Isolated mock settings with no credentials, model requests or real speech synthesis.",
  prepare: async ({page}) => {
    await page.evaluate(() => window.dispatchEvent(new CustomEvent("myco-open-settings", {detail:{section:"voice"}})));
    const services=page.locator(".vs-services .seg-btn");
    await services.filter({hasText:"MiniMax"}).click();
    await page.getByTestId("voice-model-preset").selectOption("deepseek");
    await page.getByTestId("voice-tts-model").selectOption("speech-02-turbo");
    await services.first().scrollIntoViewIfNeeded();
  },
});
scenes.push(...interactionScenes);
scenes.push(...recentScenes);

// Optional local video actions. Capture the interaction, not a motionless screenshot.
const videos = {
  motion: async ({ page }) => {
    await page
      .locator("iframe:visible")
      .last()
      .contentFrame()
      .locator(".mo-play")
      .evaluate((el) => el.click());
  },
  teamwork: async ({ page, T }) => {
    await member(page, T);
    await page.waitForTimeout(1800);
  },
  progress: async ({ page }) => {
    const b = page.locator("button.trace-head").last();
    await b.click();
    await page.waitForTimeout(800);
    await b.click();
  },
  terminal: async ({ page }) => {
    const i = page.locator(".term-input").first();
    await i.fill("go test ./...");
    await i.press("Enter");
    await page.waitForTimeout(4500);
  },
  workflow: async ({ page }) => {
    await page
      .locator("[data-testid=workflow-runs] .wf-run-row")
      .first()
      .click();
    await page.locator("[data-testid=workflow-run]").waitFor();
  },
  automation: async ({ page }) => {
    await page
      .locator("[data-testid=automations] .au-row-main")
      .first()
      .click();
    await page.locator("[data-testid=automation-detail]").waitFor();
  },
  // Computer page tour: health panel, the end-process confirm (cancelled),
  // then the Files tab browsing the mock's synthetic tree.
  "machine-health": async ({ page, T }) => {
    await page.evaluate(() => {
      const c = document.createElement("div");
      c.style.cssText = "position:fixed;left:0;top:0;width:18px;height:18px;z-index:2147483647;pointer-events:none;transition:transform 40ms linear";
      c.innerHTML = '<svg viewBox="0 0 24 24" width="18" height="18"><path d="M3 2l7.5 19 2.3-8.2L21 10.5z" fill="#111" stroke="#fff" stroke-width="1.6" stroke-linejoin="round"/></svg>';
      document.body.appendChild(c);
      addEventListener("mousemove", (e) => { c.style.transform = `translate(${e.clientX - 3}px,${e.clientY - 2}px)`; }, true);
    });
    const glide = async (loc) => {
      const b = await loc.first().boundingBox();
      await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2, { steps: 18 });
      await page.waitForTimeout(250);
    };
    const tap = async (loc) => { await glide(loc); await loc.first().click(); };
    const dialog = page.getByRole("dialog", { name: T("结束这个进程？", "End this process?") });
    await page.mouse.move(720, 500);
    await tap(dialog.getByRole("button", { name: T("取消", "Cancel") }));
    await dialog.waitFor({ state: "hidden" });
    const health = page.getByTestId("machine-health");
    await page.waitForTimeout(1200);
    await glide(health.locator(".mh-gauge").first());
    await page.waitForTimeout(900);
    await glide(health.locator(".mh-gauge").nth(1));
    await page.waitForTimeout(900);
    await glide(health.locator(".mh-proc", { hasText: "legacy-worker" }).locator(".mh-c-source"));
    await page.waitForTimeout(1200);
    await tap(health.locator(".mh-proc", { hasText: "demo-worker" }).getByRole("button", { name: T("结束", "End"), exact: true }));
    await dialog.waitFor();
    await page.waitForTimeout(2200);
    await tap(dialog.getByRole("button", { name: T("取消", "Cancel") }));
    await page.waitForTimeout(900);
    await tap(page.getByTestId("pc-tabs").getByRole("tab", { name: T("文件", "Files") }));
    const files = page.getByTestId("pc-files-list");
    await files.locator(".pcf-tile[data-name=code]").waitFor();
    await page.waitForTimeout(1400);
    const into = async (name) => {
      const t = files.locator(`[data-name="${name}"]`);
      await glide(t);
      await t.first().dblclick();
      await page.waitForTimeout(1400);
    };
    await into("code");
    await into("demo-shop");
    await tap(page.getByTestId("pc-files-views").getByRole("radio").nth(2));
    await page.waitForTimeout(1200);
    await tap(files.locator(".pcf-crow[data-name='README.md']"));
    await page.getByTestId("pc-file").waitFor();
    await page.waitForTimeout(2500);
  },
};
for (const s of scenes) if (videos[s.id]) s.video = videos[s.id];

scenes.push({
 id:"voice-consultation",title:"语音查阅工作上下文 / Voice consults your working context",
 zh:"语音里问代码和旧决定，先查工作会话再回答，不为一个问题新建任务。",
 en:"Ask about code or earlier decisions on a call: consult the working session before answering, without creating a task.",
 tags:["App","语音","上下文"],themes:["light","dark"],
 description:"语音通话展开面板，展示用户询问旧决定、我查一下的确认和简短回答；纯模拟资料",
 boundary:"Synthetic voice transcript demonstrating consultation UX; no real model, speech, private session or task dispatch.",
 prepare:async({page,T,lang,api})=>{
  await api("/app/mock/media-interactions","POST",{lang});
  await member(page,T);
  await page.route("**/app/voice/start",async route=>{const body=route.request().postDataJSON();await route.continue({postData:JSON.stringify({...body,aside_demo_lang:lang})});});
  await page.getByRole("button",{name:T("语音聊天","Voice chat"),exact:true}).last().click();
  await page.locator(".vc-full").waitFor();
  await page.getByText(T("之前为什么选本地保存草稿？","Why did we choose to save drafts locally?"),{exact:true}).waitFor();
  await page.getByText(T("当时主要是为了断网也能接着写，恢复连接后再同步。草稿冲突时保留你的版本，让你决定怎么合并。","We wanted you to keep writing offline, then sync when connected. If drafts conflict, your version is kept so you can choose how to merge."),{exact:true}).waitFor();
 }
});
