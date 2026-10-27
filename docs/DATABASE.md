# 数据库

服务器使用 PostgreSQL（Docker 部署中为 `postgres:17-alpine` 服务 `db`，只在 compose 内部网络可达，数据在 `NOTGARUPA_PGDATA`，默认 `./pgdata`）。数据库只保存元数据与状态；文件（资源包、谱面、音频、封面）留在 `data/` 中按 sha1 存放，与现有资源一样以内容寻址的方式提供。

## 连接与迁移

- 连接：`NOTGARUPA_DATABASE_URL`（PostgreSQL 连接串），为空时使用 libpq 环境变量 `PGHOST`、`PGUSER`、`PGPASSWORD`、`PGDATABASE`、`PGSSLMODE`。compose 设置了后者（密码为 `.env` 的 `POSTGRES_PASSWORD`）。两者都没有时不使用数据库。
- 代码：`db/`（`db.Open` 连接并迁移；迁移在 `db/migrations/NNNN_name.sql`，嵌入二进制）。
- 迁移在启动时按编号依次执行，每个一个事务，已执行的记录在 `schema_migrations`；同时启动的多个进程由 advisory lock 保证只执行一次。
- 迁移只增加（新表、新列、新索引），不删除、不改名：launcher 可以把服务器退回上一版本，旧版本必须能在新的结构上运行。需要删除的内容先停止使用，在之后的版本中再处理。
- 数据库不可达时服务照常运行：launcher 每分钟重试连接，期间的事件留在内存中，连接后按顺序写入。

## 现有的表

### `update_events`（0001）

launcher 为保持服务器最新所做的事，`launcher status`（最近 5 条）与 `launcher history [条数]` 显示：

| 列 | 内容 |
|---|---|
| `at` | 时间 |
| `component` | `server`、`engine`、`skin`、`effect`、`particle`、`background`；`content`（启动时被拒绝的整体内容） |
| `action` | `available`（发现可用版本，notify 策略下每个版本记录一次）、`install`、`refuse`（服务器拒绝加载的内容，已恢复）、`switch`、`rollback`、`crash`、`restart` |
| `from_version`、`to_version` | 版本（镜像中的 devserver 记为 `<版本> (image)`） |
| `ok`、`message` | 是否成功；原因或错误 |

## 关卡上传（计划）

开放服务器自行接收关卡时增加的表，与现有三个来源并列为第四个 Sonolus 服务器（例如 `/custom`）。流程：Sonolus 认证（`ServiceUserProfile`）→ 上传谱面与歌曲、封面 → 登记并排队 → worker 转换（`levelconv`：Bestdori v2 / Garupa JSON / BMS → LevelData）→ 关卡出现在列表中。

| 表 | 内容 |
|---|---|
| `users` | Sonolus 账号：id、handle、昵称、首次与最近登录时间 |
| `levels` | 关卡：所有者、标题、艺术家、评级、标签、描述、可见性（公开 / 隐藏 / 草稿）、状态、创建与更新时间 |
| `level_revisions` | 每次上传的原始谱面：格式（Bestdori v2、Garupa JSON、BMS）、文件 hash、上传时间 |
| `level_builds` | (revision, 转换器版本, 引擎 LevelData 版本) → 关卡数据 hash、统计、警告与错误；转换器或引擎升级后可批量重新转换 |
| `level_files` | 歌曲、封面、预览：hash、大小、MIME |
| `jobs` | 异步任务（转换、音频转码与截取预览、重新转换）：类型、参数、状态、尝试次数、错误；worker 用 `SELECT … FOR UPDATE SKIP LOCKED` 领取，不需要另外的队列服务 |
| （以后）`level_results`、`likes`、`reports` | 成绩、点赞、举报与审核 |

需要先决定的事：谁可以上传（所有 Sonolus 账号或邀请）、单个用户的数量与大小限制、是否需要审核后才公开、接受的谱面格式，以及第四个服务器的名称。
