# sonolus-notgarupa-server

NotGarupa 的谱面转换器与本地 Sonolus 服务器：把 GarupaEditor 的 Garupa JSON（以及 Bestdori 官方谱面 JSON）转换为 Ex-Garupa 引擎读取的 Sonolus LevelData，并在本地提供引擎、资源包与关卡。

- 转换器设计：[docs/CONVERTER.md](docs/CONVERTER.md)
- 数据库：[docs/DATABASE.md](docs/DATABASE.md)
- 关卡上传（NotGarupa!）：[docs/UPLOAD.md](docs/UPLOAD.md)
- 备份、恢复与搬迁：[docs/BACKUP.md](docs/BACKUP.md)
- 输出的关卡数据格式由引擎约定：`sonolus-notgarupa-engine/docs/LEVEL_DATA.md`
- 资源条目名由引擎约定：`sonolus-notgarupa-engine/docs/RESOURCE_CONTRACT.md`

## 目录

| 路径 | 内容 |
|---|---|
| `levelconv/` | 谱面 → Sonolus LevelData 转换器（Garupa JSON、Bestdori JSON；官方 BMS → Garupa JSON） |
| `bestdori/` | Bestdori 官方曲目列表与素材（曲目、乐队、封面、BGM、预览、BMS 谱面）与社区谱面接口（帖子列表 / 详情），带磁盘缓存 |
| `cmd/levelconv` | 转换器命令行 |
| `cmd/fullmusic` | 从官方 master 重新生成全长曲列表 `levelconv/fullmusic_gen.go` |
| `cmd/devserver` | 本地 Sonolus 服务器：引擎 + 资源包 + 测试关卡 |
| `cmd/launcher` | 容器中运行 devserver 的常驻进程：监听端口、检测更新、零停机切换服务器版本 |
| `db/` | PostgreSQL：连接、嵌入的迁移（`db/migrations/`）、更新事件、上传的关卡 |
| `cmd/ngadmin` | 上传关卡的管理命令：列出、查看、改变状态（审核、下架） |
| `Dockerfile`、`deploy/` | 服务器镜像与 Docker Compose 部署（见「Docker 部署」） |

```sh
go test ./...   # 转换器测试（levelconv/testdata/bms 的官方谱面不随仓库发布，缺少时 BMS 测试跳过）
```

## 谱面转换

```sh
go run ./cmd/levelconv -format garupa   -o level.json chart.json
go run ./cmd/levelconv -format bestdori -stats    -o level.json.gz bestdori.json
```

Garupa 谱面中 `"long": true` 的两节点 Slide 才是原作 Long；带 `{"type":"Header","data":"#HABAHIRO"}` 的谱面是 HABAHIRO（宽音符）谱面，可带 `{"type":"System","beat":…,"data":"#LANE_CHANGE"}` 换道。

### 全长曲

原作按乐曲判断全长曲（`DamageUtility.CalcDamage`：乐曲 master 的 `musicDataType` 为 `full` 时 Miss / Bad 伤害减半为 −50 / −25），谱面本身不带这一信息。转换器把它写成 `Initialization` 的 `fullLength`，引擎据此减半，玩家无需设置。服务器按乐曲决定：

- 官方谱面给出乐曲 ID：`levelconv -music-id 243`，或关卡 `meta.json` 的 `"musicId": 243`。ID 在 `levelconv/fullmusic_gen.go`（官方 master 中 `musicDataType` 为 `full` 的乐曲）中即为全长曲。
- 自制谱面没有官方乐曲：`levelconv -full-length`，或 `meta.json` 的 `"fullLength": true`。`meta.json` 的 `fullLength` 优先于 `musicId`；两者都没有时，`level.json` 保留自带的值，转换的谱面不是全长曲。

官方新增全长曲时重新生成列表（参数为解码后的 `suite/master` 选曲 JSON，`masterMusicList.entries[]` 带 `musicId` 与 `musicDataType`）：

```sh
go run ./cmd/fullmusic -version 10.2.0.140 selection-master.json
```

## Docker 部署

`deploy/` 是完整的部署目录：`compose.yaml`、`.env.example`，以及镜像中的 `entrypoint.sh` 与 `seed.sh`。把它复制到主机，`cp .env.example .env` 按需修改，然后：

```sh
docker compose up -d                     # 启动；第一次启动先安装引擎、生成资源包
docker compose logs -f server
docker compose run --rm server seed      # 服务器停止时：把引擎与资源包更新到 .env 指定的版本（默认最新 Release）
docker compose --profile tunnel up -d    # 同时运行 Cloudflare 命名隧道（.env 的 CLOUDFLARE_TUNNEL_TOKEN）
docker compose exec server /app/launcher status            # 版本、可用更新、失败的版本、最近的事件
docker compose exec server /app/launcher history 50        # 最近 50 条更新事件
docker compose exec server /app/launcher check             # 立即检测更新（按策略安装）
docker compose exec server /app/launcher apply content     # 运行中更新引擎与资源包（服务器自动切换，记入 history）
docker compose exec server /app/launcher apply server      # 安装可用的服务器更新
docker compose exec server /app/launcher rollback          # 服务器退回上一版本
./backup.sh -k 14                                          # 备份数据库、上传的关卡与版本状态（见 docs/BACKUP.md）
./restore.sh backups/notgarupa-<时间>.tar                   # 恢复到当前目录的部署
```

- 数据库：compose 同时运行 PostgreSQL（服务 `db`，`postgres:17-alpine`），只在内部网络可达，数据在 `NOTGARUPA_PGDATA`（默认 `./pgdata`，与 `data/` 分开）；`.env` 中必须设置 `POSTGRES_PASSWORD`。目前用于记录 launcher 的更新事件，表结构与之后的关卡上传设计见 [docs/DATABASE.md](docs/DATABASE.md)。数据库不可达时服务照常运行。
- 端口：服务器在容器内监听 8080，宿主的地址与端口由 `.env` 的 `NOTGARUPA_BIND`、`NOTGARUPA_PORT` 决定（默认 `0.0.0.0:8080`）。Sonolus 中添加 `http(s)://<地址>/official`、`/bestdori`、`/test`。
- 上传：NotGarupa!（根路径）在 `/api/levels` 接收 GarupaEditor 上传的 Garupa JSON 谱面并提供关卡文件，需要 `.env` 的 `NOTGARUPA_UPLOAD_KEYS`（GarupaEditor 签名用的密钥）；大小与频率按带宽限制（`NOTGARUPA_UPLOAD_BANDWIDTH` × `NOTGARUPA_UPLOAD_TIMEOUT`、`NOTGARUPA_UPLOAD_INTERVAL`），审核接口保留（`NOTGARUPA_UPLOAD_MODERATION`、`/app/ngadmin`）。见 [docs/UPLOAD.md](docs/UPLOAD.md)。
- 数据：服务器的状态在 `NOTGARUPA_DATA`（默认 `./data`）中，数据库在 `NOTGARUPA_PGDATA` 中。备份只需要数据库、上传的关卡与版本状态（`backup.sh`），引擎与资源包在恢复时重新生成；搬迁可以用备份与恢复，也可以停止服务后复制整个部署目录（`cache/` 可以不带）。见 [docs/BACKUP.md](docs/BACKUP.md)。

  | 路径 | 内容 |
  |---|---|
  | `active.json` | 当前使用的引擎与资源包目录（`{"engine": "engine/v0.1.0", "packs": ["packs/skin/v0.1.0", …]}`） |
  | `engine/<tag>/` | 引擎 dist（Engine*、`resources.json`、`manifest.json`） |
  | `packs/<类型>/<tag>/` | 资源包的 `db.json`（与 `garupa-axes.json`）；`repository` 链接到 `../../../store` |
  | `store/` | 所有版本资源包的资源文件，按 sha1 存放，版本之间共用 |
  | `uploads/<ID>/` | 每个上传关卡的文件：`chart.json`、`bgm.*`、`cover.*`、`level.json.gz` |
  | `cache/official/`、`cache/generator/` | Bestdori 与 Ayachan 缓存；生成器的下载缓存 |

- 引擎与资源包：`seed.sh` 从各项目的 GitHub Release 下载引擎 dist（`ex-garupa-dist_<版本>.tar.gz`）与四个生成器，按 Release 的 `checksums.txt` 校验，生成资源包，把资源文件并入 `store/`（未改变的条目不占新空间），最后原子地替换 `active.json`。已安装的版本跳过。每种组件保留最近安装的 3 个版本（当前版本总是保留），`store/` 中不再被保留版本引用的文件随之删除。启动时只补齐 `active.json` 缺少的组件（`NOTGARUPA_SEED=never` 跳过），生成器运行完即退出，不常驻。第一次生成需要联网（Bestdori、官方 CDN），皮肤包约 1.3 GB，8 核约 10 分钟；内存不足时用 `NOTGARUPA_GENERATOR_JOBS` 减少并行条目数。同一时间只运行一个 `seed`：另一个 `seed` 正在运行时退出码为 75，launcher 的自动更新记为 `skip`（不算失败），下次检测再试。
- 热更新：服务器每 5 秒（`-active-interval`）读取一次 `active.json`，内容变化时在后台加载新的引擎与资源包，检查通过（引擎引用的皮肤、背景、音效、粒子条目存在，条目提供引擎 `resources.json` 声明的全部资源名）后原子切换，进行中的请求在旧内容上完成；检查失败时继续使用当前内容并在日志中给出原因。切换后上一版引擎文件仍可下载，旧版资源包的文件在 `store/` 中保留，正在下载的客户端不受影响。收到 SIGHUP 时也重新加载（`docker compose kill -s HUP server`）。
- 自动更新（launcher）：容器中 `launcher` 持有监听端口，以子进程运行 devserver（`-listen-fd`）。每隔 `NOTGARUPA_UPDATE_INTERVAL`（默认 6 小时，启动 1 分钟后第一次，`0` 关闭）检测 GitHub Release：
  - 内容（引擎与四个生成器，公开仓库）：`NOTGARUPA_UPDATE_CONTENT`，默认 `auto`。有新 Release（或 `.env` 固定的版本与当前不同）时运行 `seed` 安装，devserver 热加载，launcher 读取 devserver 的状态文件（`data/state/content.json`）确认加载结果；devserver 拒绝时恢复上一个 `active.json`，并把这些版本记为失败、不再自动安装。启动时若 devserver 拒绝当前内容，也恢复更新前保存的 `active.json`（`data/state/active.previous.json`）后重试。
  - 服务器（本仓库，私有）：`NOTGARUPA_UPDATE_SERVER`，默认 `notify`，只记录可用版本（`launcher status`、日志），`launcher apply server` 安装；需要 `NOTGARUPA_GITHUB_TOKEN`（fine-grained PAT，只授予本仓库 Contents 只读），没有 token 时不检测服务器。安装时下载 Release 中的 `linux` 压缩包，按 `checksums.txt` 校验，取出 `devserver` 放到 `data/releases/server/<tag>/` 并核对 `-version`；新进程在同一端口上加载完成并报告就绪（`-ready-fd`）后，旧进程停止接收连接、答完已接收的请求再退出，切换不中断服务。新版本未在 `NOTGARUPA_SERVER_READY_TIMEOUT`（默认 3 分钟）内就绪，或更新后 10 分钟内崩溃，就退回上一版本并记为失败。其他情况下崩溃的 devserver 会被重新启动。
  - 版本记录在 `data/state/launcher.json`（当前与上一服务器版本、失败的版本）；镜像中的 devserver 比记录的版本新时（更新了镜像）使用镜像中的版本。`launcher apply` 也会安装记为失败的版本，成功后清除记录。
  - launcher 本身随镜像更新（`docker compose pull && docker compose up -d`）。
- 配置：devserver 的每个参数都可以用环境变量 `NOTGARUPA_<参数名>`（大写，`-` 换成 `_`）给出，命令行优先；`-pack` 的环境变量 `NOTGARUPA_PACK` 为逗号分隔的列表。镜像设置了 `NOTGARUPA_ACTIVE=/data/active.json`（`-active`，代替 `-dist`、`-resources`、`-pack`）与 `NOTGARUPA_OFFICIAL_CACHE=/data/cache/official`。
- 镜像：`ghcr.io/windowssov8forus/sonolus-notgarupa-server`，`v*` tag 发布 `<版本>`、`<主>.<次>` 与 `latest`，main 分支为 `edge`（linux/amd64、linux/arm64）。容器以 root 启动，把 `/data` 交给 uid 10001 后降权运行；`docker stop` 时 devserver 停止接收连接并答完已接收的请求（最多 20 秒）。健康检查为 `/healthz`。
- 本地构建：在 `deploy/` 中 `docker compose build`（构建上下文为仓库根目录）。

## 本地服务器

先在 `sonolus-notgarupa-engine` 中 `sonolus-go build -o ex-garupa ./engine`，再：

```sh
go run ./cmd/devserver \
  -pack ../sonolus-notgarupa-skin-generator/out/pack \
  -pack ../sonolus-notgarupa-effect-generator/out/pack \
  -pack ../sonolus-notgarupa-particle-generator/out/pack \
  -pack ../sonolus-notgarupa-background-generator/out/pack
```

引擎条目名为 `ex-garupa`（`-name`），标题 `Ex-Garupa`、作者 `notgarupa`，副标题为多语言的「BanG Dream! Girls Band Party! 扩展」，描述为多语言的「基于 BanG Dream! Girls Band Party! 的扩展引擎，对原有机制进行了扩充」，缩略图与音效、粒子条目相同（游戏 10.0 版图标，无 logo）。`-dist` 默认为 `../sonolus-notgarupa-engine/dist/ex-garupa`。加载时检查引擎引用的皮肤、背景、音效、粒子条目是否存在，并按引擎的资源名清单（`-resources`，默认 `../sonolus-notgarupa-engine/resources.json`，空字符串跳过）检查这些条目与 HABAHIRO 条目提供的资源名；检查不通过时启动失败（重新加载时保留当前内容）。重新构建引擎或资源包后向 devserver 发送 SIGHUP（`kill -HUP <pid>`）即可重新加载，不必重启。引擎默认引用的资源条目名为 `garupa-skin00-skin00-skin00`（皮肤：音符 / 方向键 / lane）、`garupa-skin00`（音效）、`garupa-skin00-skin00`（粒子：打击特效 / 方向键特效，含两种方向键特效设置，由引擎选项选择）、`garupa-skin00`（背景），可用 `-skin` 等参数覆盖。HABAHIRO 条目（`garupa-habahiro-*` 与背景 `garupa-habahiro`）不是普通皮肤：devserver 不在皮肤、粒子、背景列表中提供它们，只让 `#HABAHIRO` 关卡使用。原作中 HABAHIRO 强制音符、lane、判定、打击特效与背景，保留玩家的方向键皮肤与方向键特效，所以服务器提供配置项 `habahiroDirectional`（Sonolus 的服务器设置；skin00–04、skin_persona，选项文字为原作名称）。HABAHIRO 关卡的列表与详情按请求中的配置项指定皮肤与粒子 `garupa-habahiro-<方向键>` 和背景 `garupa-habahiro`。方向键特效设置（大 / 小）是引擎选项，每个粒子条目都同时含两种设置，不再需要服务器配置项。

### 资源搜索

所有条目都支持 Sonolus 的关键词搜索（匹配条目名、标题、副标题、作者、标签与描述，例如「ペルソナ」「TYPE7 MyGO」）。皮肤与粒子另有「组合」搜索：加载的包中有 `garupa-axes.json`（皮肤、粒子生成器打包时写出）时，devserver 为每个设置轴提供一个下拉选择——皮肤为音符、方向键、lane，粒子为打击特效、方向键——选项为包中出现过的设置（原作名称，按包中顺序，默认「任意」），可与关键词同时使用，结果为同时满足所有已选设置的条目。HABAHIRO 条目不出现在搜索结果中。表单文字与选项名称有英文、简体中文、繁体中文、日文四种（客户端的 `localization` 为 en / zhs / zht / ja，其余语言显示英文）；设置轴的名称用原作各服设置界面的用语（如「左右フリックアイコン」「Directional Flick Note」「左右滑動圖案」「左右flick标志」），选项为条目标题中对应语言的原作名称。

### 关卡来源

关卡按来源分成四个互相独立的 Sonolus 服务器：`/official`（官方谱面）、`/bestdori`（Bestdori 社区谱面）、`/test`（测试服谱面），与 GarupaEditor 的分类相同；以及根路径上的「NotGarupa!」（从 GarupaEditor 上传的谱面，见 [docs/UPLOAD.md](docs/UPLOAD.md)）。在 Sonolus 中分别添加 `http(s)://<地址>/official` 等服务器（NotGarupa! 为 `http(s)://<地址>`）；客户端在服务器地址后接 `/sonolus/info` 等路径，资源 URL（`/sonolus/repository/…`）按规范相对于服务器地址解析，所以每个服务器只提供自己的关卡。资源包、引擎、组合搜索与 HABAHIRO 处理四者相同。前三个服务器不在本地保存关卡：`/official` 与 `/bestdori` 的关卡直接来自 Bestdori，`/test` 的关卡直接来自 Ayachan 测试服；NotGarupa! 的关卡保存在数据库与 `-uploads` 目录中。

### 官方关卡（`/official`）

官方关卡不在本地保存，启动时（之后每小时）从 Bestdori 读取曲目列表 `api/songs/all.8.json` 与乐队 `api/bands/all.1.json`：

- 每首已发布歌曲的每个已开放难度是一个关卡，标识符 `{id}-{easy|normal|hard|expert|special}`。顺序为发布时间从晚到早（取 jp、en、tw、cn、kr 中第一个发布的服务器的时间）→ ID 从大到小 → 难度 EASY → SPECIAL。
- 标题为曲名、艺术家为乐队名，按语言取对应服（ja jp、en en、zht tw、zhs cn，没有时按 jp、en、tw、cn、kr 取第一个）；作者为「BanG Dream! Girls Band Party!」（四种语言）；评级为等级；描述为作词、作曲、编曲。标签：难度、类别（Bestdori 的 `tag`；名称取各服主数据的 `dialog_musicSortFilter_original / cover / tie-up`：en Original / Cover / Tie-up，zhs 原创 / 翻唱 / EXTRA，zht 原創 / COVER / EXTRA，ja オリジナル / カバー / エクストラ）、FULL（曲名的 `[FULL]` 标记）、MV。
- 搜索：关键词，以及「筛选」表单——按原作的曲目筛选：乐队（8 个常驻乐队与其他）、难易度、乐曲等级范围、类别、其他（附 MV / FULL 乐曲）与排序（默认、曲名、追加时间、等级）。原作中依赖账号数据（演出情况、最高分、获得顺序）与只在游戏 master 中的条件（3D 演出、SP 节奏标志、曲目分类）不提供。
- 谱面：Bestdori 上的原作 BMS（`assets/{服}/musicscore/musicscore{B}_rip/{bgmFile}_{难度}.txt`）按原作流程转换为 Garupa JSON（`levelconv.BMSToGarupaJSON`，见 `docs/CONVERTER.md`），再转换为关卡数据。
- 封面、BGM 与预览（原作选曲界面的副歌片段 `bgm{id}_chorus.mp3`）同样取自 Bestdori，按发布服务器优先，Bestdori 对缺失文件返回网页，按 Content-Type 判断并换下一个服务器。

资源链接指向本服务器的 `/garupa/…`，第一次请求时下载 / 转换并写入缓存（`-official-cache`，默认 `.cache/official`）；打开关卡详情时准备谱面与封面，BGM 与预览在后台下载。已缓存的资源在条目中带 hash，客户端可直接使用自己的缓存。超过 `-official-cache-ttl`（默认 7 天）未使用的文件定期删除；曲目列表在 Bestdori 不可用时使用上次的副本。

#### Bestdori 社区谱面（`/bestdori`）

服务器名为「Bestdori! 社区自制谱」，描述为「基于 Ex-Garupa 引擎的 Bestdori! 社区自制谱游玩服务器」（四种语言）；banner 取自 Bestdori 的 Patreon 横幅（1600×400），以标志与标语为中心裁成 6:1（第 73–339 行），左右各 12% 淡出（`cmd/devserver/assets/bestdori-banner.png`）。

关卡不在本地保存。列表的每一页就是 Bestdori `api/post/list`（`categoryName` SELF_POST、`categoryId` chart，每页 20 条，`offset` = 页码 × 20）同一搜索条件下的那一页，顺序与 Bestdori 相同；页数按返回的 `count` 计算。搜索表单：

- 关键词 → `search`；作者（用户名，可带 `@`）→ `username`；标签（逗号分隔，每个作为 `{type: text, data}`）→ `tags`；排序 新→旧 / 旧→新 → `order` `TIME_DESC` / `TIME_ASC`（Bestdori 只接受这两种）。
- 帖子 ID：精准查找，用 `api/post/details?id=`，忽略其他条件；不是谱面帖子或不存在时为空列表。

关卡条目：名称 `bestdori-{帖子 ID}`；标题为帖子标题；艺术家为帖子的 `artists`；作者为 `{nickname} (@{username})`（没有昵称时用用户名）；评级为等级；标签依次为 `♥{点赞数}`、难度（EASY … SPECIAL），再按顺序加上帖子 `tags` 中 `type` 为 `text` 的标签；描述为帖子正文的文字。

资源链接指向本服务器的 `/community/{帖子 ID}/{cover|audio|data}`，第一次请求时下载 / 转换，与 `/official` 共用 `-official-cache` 磁盘缓存（同样按 `-official-cache-ttl` 清理）：

- 谱面：`api/post/details` 中的 Bestdori v2 谱面按 GarupaEditor 导入器的规则转换为 Garupa 谱面（`levelconv.ParseBestdoriJSON`），再转换为关卡数据；缓存按谱面内容的哈希区分，帖子修改后会重新转换。使用原作歌曲的谱面按原作判断全长曲。
- 歌曲：上传的自定义歌曲取帖子的 `song.audio` / `song.cover`；原作歌曲（`bandori`）取 Bestdori 上的原作 BGM 与封面（与 `/official` 共用缓存文件）；LLSIF 歌曲取 `api/misc/llsif.10.json` 中的素材。封面缺失或下载失败时用原作的默认封面 `musicjacket/none`。
- 预览：社区谱面没有预览片段，预览就是歌曲本身（与 BGM 同一个链接与缓存文件），所以试听后进入关卡不必再下载。
- 打开关卡详情时转换谱面并准备封面，歌曲在后台下载；已缓存的资源在条目中带 hash。列表页在内存中保留 2 分钟、帖子详情保留 10 分钟，短时间内重复浏览或游玩不会再次请求 Bestdori。

#### Ayachan 测试服（`/test`）

服务器名为「Ayachan 自制谱测试」，描述为「基于 Ex-Garupa 引擎的 Ayachan 自制谱测试服务器」（四种语言）；不使用 banner。

关卡来自 6QHTSK 的 Ayachan 测试服（`https://sonolus.ayachan.fun/test`，[sonolus-test-server](https://github.com/6QHTSK/sonolus-test-server)：玩家上传 Bestdori v2 谱面与歌曲，默认保留 6 小时），不在本地保存。列表的每一页就是测试服 `sonolus/levels/list?page=` 的那一页，顺序与测试服相同（上传时间从新到旧），去掉第一页开头不可游玩的公告条目；页数用测试服返回的 `pageCount`。搜索表单只有「谱面 ID」：精准查找，用测试服的 `sonolus/levels/{id}`，隐藏谱面也能找到（与测试服自己的 UID 搜索、GarupaEditor 的 ID 筛选相同），可写 `123` 或 `test-123`；不存在或已过期时为空列表。

关卡条目：名称 `test-{id}`；标题、评级、艺术家（测试服的「Expired at …」过期时间，UTC+8）、作者（「一般测试谱面」/「隐藏测试谱面」）与详情描述都照测试服的条目；没有标签。

资源链接指向本服务器的 `/ayachan/{id}/{cover|audio|data}/{测试服 hash}`，第一次请求时下载 / 转换，缓存在 `-official-cache` 下的 `test/` 目录，按测试服给出的文件 hash 区分（测试服的 ID 过期后会被重新分配）：

- 谱面：测试服的 `sonolus/levels/{id}/bdv2.json`（上传的原始 Bestdori v2 谱面）与 `/bestdori` 共用同一条转换：Bestdori v2 → Garupa 谱面（`levelconv.ParseBestdoriJSON`，GarupaEditor 导入器的规则）→ 关卡数据。
- 歌曲与封面：测试服条目的 `bgm` 与 `cover`（封面是测试服的 40 张备用图之一，下载失败时用默认封面）。
- 预览：测试服谱面没有预览片段，预览就是歌曲本身（与 BGM 同一个链接、hash 与缓存文件），所以试听后进入关卡不必再下载；试听中途离开时下载仍会完成并写入缓存。
- 缓存：打开关卡详情时转换谱面并准备封面，歌曲在后台下载；缓存中已有的文件直接返回，不再请求测试服，所以短时间内重复游玩不需要再次等待下载与转换。列表页在内存中保留 1 分钟、谱面条目保留 2 分钟；超过 `-test-cache-ttl`（默认 24 小时）未使用的缓存文件定期删除。测试服速度波动较大（同一首 5 MB 歌曲有时 11 秒、有时超过 2 分钟），下载只在 30 秒内没有响应头时失败，总时限 10 分钟。

（单个服务器内用多个关卡按钮（`ServerInfoItemButton.infoType`）分来源也可行，但客户端在「更多」列表上方显示可移除的搜索条件，移除后服务器无从得知来源，列表会混入其他来源，所以改为独立服务器。）
