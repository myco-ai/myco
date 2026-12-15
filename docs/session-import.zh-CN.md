# 从 t3code / Orca 迁移

[English](session-import.md)

首次使用的上手引导会在本机发现来源数据时提示迁移。勾选会话，点击 **导入会话**；
跳过或完成后，这台电脑不再提示。以后可从 **设置 → Agent → 从 t3code / Orca
导入会话** 打开同一列表。每个所选会话会成为一个 myco
agent，以原会话标题作为显示名称，保留原工作目录；地址沿用已有 join 命名规则。

默认勾选 **导入副本，保留原会话**。副本复用 Claude Code / Codex 已有 fork
路径，在 agent 收到第一个任务时复制上下文。如需继续原会话，取消该选项，并先在
t3code 中关闭对应会话，避免两个应用同时操作同一会话。导入副本不会迁移 t3code
账户，也不会授予其他提供方账户的访问权限。

## 命令行

先按正常流程将这台电脑加入 myco 工作区；列表和预览在加入前也可使用：

```sh
myco session import --from t3code --list
# 从输出复制完整 ID，包含末尾的原生会话 ID：
myco session import --from t3code --ids 'statev2.sqlite:THREAD_ID:NATIVE_ID' --fork --dry-run
myco session import --from t3code --ids 'statev2.sqlite:THREAD_ID:NATIVE_ID' --fork
```

`--ids` 支持逗号分隔的多个 ID。`--list` 只列出会话。`--dry-run` 不连接 Hub、不启动
CLI、不创建配置、不复制 transcript；退出码 10 表示预览成功。不加 `--fork` 会加入
原会话，请先在来源应用关闭它。导入沿用正常 join 路径，使用本机 CLI 的账户和提供方环境。

## 支持范围

默认查找 `~/.t3/userdata/statev2.sqlite` 与 `state.sqlite`。自定义目录可通过 CLI
的 `--path /absolute/path/to/statev2.sqlite` 指定数据库。支持旧版
`projection_threads` + `provider_session_runtime`，以及带强 `nativeThreadRef`
引用的新版 `orchestration_v2_projection_*` 结构。每个数据库最多列出最近 2,000
个未删除会话。只将 DB、WAL、SHM 复制到私有临时目录，再只读打开副本，结束后删除；
复制时数据库持续变化则提示关闭 t3code 后重试。

支持 Claude Code（`claudeAgent`、`claude`、`claude-code`）和 Codex（`codex`）
原生会话。其他提供方仍显示在列表中，但不可勾选。工作目录必须在本机存在，且能在
`CODEX_HOME` / `CLAUDE_CONFIG_DIR` 或正常 CLI 目录中核对原生 transcript 的
会话 ID 和目录。远端会话、其他应用管理的独立账户目录、缺少原生引用的已迁移历史，
以及未知数据库结构均不导入。不打开来源应用的账户文件，不复制凭据，不修改原应用。

已核对 t3code 的 [SQLite 迁移](https://github.com/pingdotgg/t3code/tree/05bd8e5c/apps/server/src/persistence/Migrations)
和[原生会话引用类型](https://github.com/pingdotgg/t3code/blob/46f558a487060d83b64b0415d1900e8199e7dfe2/packages/contracts/src/orchestrationV2.ts)。

这里的 **Orca** 指 [stablyai/orca](https://github.com/stablyai/orca) agent 开发环境。
目前暂不支持直接导入：其按 profile 拆分的文档混合了远端主机会话及账户设置，需要
另行验证会话归属映射。目前只检测数据目录，不读取 profile 文档或凭据。已经能在本机
CLI 找到的 Claude Code / Codex 会话，可以使用 **用上面已有的会话** 加入。
`myco session import --from orca --list` 返回结构化 `unsupported_source` 错误及此指引。

## 本机 Codex 桌面会话

「新建会话 → 已有会话」也会列出 Codex 桌面版创建的本机会话。
扫描范围包括配置的 `CODEX_HOME` 和 `~/.codex`。新版 Codex 把标题与活动时间
存入 `state_*.sqlite`，并可能将历史压缩成 `.jsonl.zst`；myco 通过私有、只读的
元数据快照列出这些会话，不解压正文。用户指定的 `name` 优先于生成的 `title`。
旧版仍通过 rollout JSONL 和 `session_index.jsonl` 发现会话。

每次打开都会刷新列表，搜索匹配显示标题、工作目录和 CLI 名称。扫描仍保留
180 天、4,000 个候选、200 个会话和 100 个未加入的自动会话上限。
元数据读取不会列出已归档或本机历史已丢失的记录。复制导入仍按会话 ID
调用 Codex 原生 fork，不会改写或解压来源历史。
