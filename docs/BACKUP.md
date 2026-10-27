# 备份、恢复与搬迁

Docker 部署（`deploy/`）的状态分两处：数据目录 `NOTGARUPA_DATA`（默认 `./data`）与数据库目录 `NOTGARUPA_PGDATA`（默认 `./pgdata`）。其中大部分可以重新生成，只有少数内容丢失后无法找回：

| 内容 | 位置 | 备份 |
|---|---|---|
| 数据库：上传关卡的信息与审核记录、更新事件 | `pgdata/` | 是（`pg_dump`） |
| 上传关卡的文件 | `data/uploads/<ID>/` | 是 |
| 当前的引擎与资源包版本 | `data/active.json` | 是 |
| launcher 的状态：运行的服务器版本、失败的版本 | `data/state/launcher.json` | 是 |
| 引擎、资源包、`store/` | `data/engine/`、`data/packs/`、`data/store/` | 否：恢复时按 `active.json` 的版本从 Release 重新安装、生成 |
| 缓存 | `data/cache/` | 否：自动重新下载 |
| 下载的服务器版本 | `data/releases/server/` | 否：缺少时 launcher 使用镜像中的服务器，之后照常检测更新 |
| 设置、密码与密钥 | `.env` | 否：其中有数据库密码、上传密钥、隧道与 GitHub 令牌，请单独保管一份 |

## 备份

`deploy/backup.sh` 在宿主机上、`compose.yaml` 所在的目录中运行（需要 `docker compose` 与 `tar`），服务运行时即可备份：

```sh
./backup.sh                  # 写入 ./backups/notgarupa-<日期>-<时间>.tar
./backup.sh -o /mnt/backup -k 14   # 写入 /mnt/backup，只保留最新的 14 个
```

备份文件包含 `manifest.json`（格式、时间、服务器版本）、`database.dump`（`pg_dump` 自定义格式）与 `data.tar`（上表中「是」的文件）。先导出数据库，再复制文件：上传的关卡先把文件放到位，再写入数据库，所以备份中的每个关卡都有它的文件（备份过程中刚完成的上传可能只有文件，不影响恢复）。上传中的临时目录（`uploads/.tmp-*`）不备份。数据库没有运行时备份失败。

定期备份可以用宿主机的 cron，例如每天 4 点、保留两周：

```cron
0 4 * * * cd /srv/notgarupa && ./backup.sh -k 14 >>backups/backup.log 2>&1
```

备份中有上传者的歌曲与封面，请按用户内容保管。

## 恢复

`deploy/restore.sh` 把备份恢复到当前目录的部署：

```sh
./restore.sh backups/notgarupa-20261028-031931.tar
```

它停止服务器、启动数据库并等待就绪，把数据库恢复为备份的内容（`pg_restore --clean`），放回文件（替换 `uploads/`），再 `docker compose up -d`。服务器启动前，入口按恢复的 `active.json` 重新安装同样版本的引擎、生成同样版本的资源包（与第一次启动相同，约十几分钟），然后照常运行。

部署中已有上传的关卡（数据库中或 `uploads/` 中）时，恢复会拒绝执行；`-f` 用备份替换它们。

数据库只增加不删除（迁移只会添加），所以备份可以恢复到相同或更新版本的服务器镜像；恢复到更旧的镜像时，数据库中会有它不认识的表，不影响运行。PostgreSQL 的大版本（`postgres:17-alpine`）需要与备份时相同或更新。

## 搬迁

两种方式：

1. **备份与恢复**（文件小，新主机需要重新生成资源包）：在旧主机上 `./backup.sh`；把 `compose.yaml`、`backup.sh`、`restore.sh`、`.env` 与备份文件复制到新主机的部署目录，按需修改 `.env`（端口、数据目录；`POSTGRES_PASSWORD` 可以换成新的），然后 `./restore.sh <备份文件>`。确认新主机运行正常后，再把域名或隧道指向它。
2. **复制整个部署目录**（不需要重新生成，但要复制数据目录全部内容，约 1.5 GB）：在旧主机上 `docker compose down`，复制整个部署目录（含 `data/` 与 `pgdata/`，保留文件属主；`data/cache/` 可以不带），在新主机上 `docker compose up -d`。PostgreSQL 的数据目录不保证能在不同 CPU 架构之间使用，新旧主机的架构不同（x86_64 与 arm64）时请用第一种方式。

使用私有镜像时，新主机需要先登录 GHCR（`docker login ghcr.io`，令牌需要 `read:packages` 权限）。
