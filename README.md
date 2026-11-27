# VREC - 语音识别服务

VREC 提供录音转写、字幕和会议纪要。服务使用 Gin、SQLite 和 S3，通过 FFmpeg API 读取音频元数据，并调用阿里云 Qwen 转写。

## 配置

将 [配置示例](config.toml.example) 复制为 `config.toml`，填写 S3 地址、凭据和 ASR 密钥。若使用会议纪要，填写 `[llm]` 并启用。

部署前由存储管理员创建 `[s3].bucket`。运行凭据只需在该 bucket 的对象范围内授予 `s3:GetObject` 和 `s3:PutObject`。S3 直传还使用 `s3:DeleteObject` 清理确认失败或并发重试产生的正式音频副本。bucket 的 CORS 和生命周期由存储管理员配置。

## 运行

构建需要启用 CGO、安装 C 编译器、pkg-config 和 FFmpeg 开发库（FFmpeg 5.1 或更新版本）。以 Debian / Ubuntu 为例：

```sh
sudo apt install build-essential pkg-config libavformat-dev libavcodec-dev libavutil-dev
```

音频探测直接链接 FFmpeg 动态库。服务、批处理和容器均无需安装 `ffmpeg` 或 `ffprobe` 命令。启用 `[llm].enabled` 后，本地批处理会生成会议纪要。可用 `[llm].meeting_summary_prompt` 覆盖[内置提示词](internal/service/meeting_summary_prompt.txt)。

```sh
go run ./cmd/local -config config.toml -workers 1 -path "录音.m4a"
```

默认输出到 `./output`，包括原始转写 JSON（`_raw.txt`）、带时间戳的文本和 Markdown 纪要。Qwen 默认识别第一条音轨，会议纪要使用接口实际返回的说话人标识。

HTTP 服务首次启动会创建并初始化 SQLite 数据库，默认路径为当前工作目录下的 `vrec.db`，可通过 `[database].path` 更改。若已有 PostgreSQL 数据，需要单独迁移。

```sh
go run ./cmd -path config.toml
```

本地开发可在仓库根目录运行 `npm start` 或 `./scripts/restart.sh`。脚本编译并重启 Go 服务，Web 前端随 Go 二进制一同启动。用户级 systemd 可用时由它托管开发进程。默认地址为 `http://127.0.0.1:18081/`，启动输出见 `bin/vrec-dev.log`，应用日志位置由 `[logger].path` 决定。可通过 `VREC_CONFIG`、`VREC_BIND` 和 `VREC_PORT` 覆盖配置文件、监听地址及端口。与 Docker 实例并行运行时，为本地实例指定一个空闲端口，例如 `VREC_PORT=18082 npm start`。

ASR 端点和模型见配置示例的 `[asr]`，密钥需与端点地域匹配。已有任务应在原端点完成查询后再切换配置。请求格式见 [阿里云 Qwen 转写文档](https://www.alibabacloud.com/help/en/model-studio/qwen-audio-asr-filetrans-http-api)。

### 结果存储

HTTP 服务将原始音频上传到 S3，转写 JSON、SRT 字幕和 Markdown 会议纪要写入 SQLite。正文超过 `[database].result_compression_threshold_bytes` 时使用 gzip 压缩，默认阈值为 256 KiB（262144 字节）。设为 `0` 使用默认值，设为 `-1` 禁用新写入的压缩。服务读取时自动识别 gzip，已有原文和压缩记录均可读取。

`result_s3_key`、`subtitle_s3_key` 和 `summary_s3_key` 已弃用。SQLite 缺少历史正文时，服务仍通过这些键从 S3 回读。下一版移除这些列及回读逻辑前，需将仅存于 S3 的历史正文回填到 SQLite。

### Web 界面与账号

直接运行 Go 服务时，浏览器打开 `http://localhost:8080/`。用 `npm start` 启动时，打开 `http://127.0.0.1:18081/`。

登录后可上传录音，按文件名或订单号搜索，并按页浏览自己的记录。点击订单号可复制。详情支持展开、折叠、复制和下载。工作台会自动刷新进行中的订单。进行中的任务可以取消，终态记录可以软删除。升级前创建的无归属订单不会显示在个人工作台。

账号通过服务器本地工具管理。工具和服务读取同一份配置及 SQLite 数据库。终端交互会隐藏密码，支持从标准输入读取单行密码进行自动化。

```sh
go run ./cmd/accounts -config config.toml create alice
go run ./cmd/accounts -config config.toml reset-password alice
```

用户名区分大小写，密码需要 12–72 字节。重置密码会注销该账号的所有会话。网页检测到会话失效后会清理旧 Cookie，并提示重新登录。重新登录后仍可访问原有订单。通过 HTTPS 反向代理访问时，将 `[server].secure_cookie` 设为 `true`。

### Docker Compose（Debian 13）

Compose 使用本地已有的 `vrec:debian13` 镜像，其中包含 Web 前端、Go 后端和账号管理工具。

```sh
docker compose up -d
docker compose logs -f vrec
```

默认访问 `http://127.0.0.1:18081/`。Compose 使用 Linux 宿主机网络，支持通过 `VREC_BIND` 和 `VREC_PORT` 指定监听地址及端口。配置默认从 `./config.toml` 只读挂载，可通过 `VREC_CONFIG` 指定。SQLite 默认写入 `vrec-data` 数据卷，可通过 `VREC_DATA_VOLUME` 指定卷名。容器以 UID/GID 10001 运行，配置文件需对该用户可读。

```sh
docker compose exec vrec vrec-accounts -config /config/config.toml create alice
docker compose exec vrec vrec-accounts -config /config/config.toml reset-password alice
```

### S3 直传

在生产配置的 `[s3]` 中设置 `upload_endpoint`，使用浏览器可直连的 S3 API HTTPS 端点，并指向与 `endpoint` 相同的 bucket。端点需支持路径风格请求（`/{bucket}/{key}`）。Cloudflare R2 可使用控制台提供的 `https://<ACCOUNT_ID>.r2.cloudflarestorage.com`。留空时网页通过 `/orders/stream` 上传。

在 bucket 的现有 CORS 配置中合并以下规则，将站点域名换成实际部署的 HTTPS 源。

```json
[
  {
    "AllowedOrigins": ["https://recordings.example.com"],
    "AllowedMethods": ["PUT"],
    "AllowedHeaders": ["Content-Type"],
    "MaxAgeSeconds": 3600
  }
]
```

可为 `direct-uploads/` 配置两天后过期的生命周期规则来清理临时和未提交的文件。浏览器的单次 PUT 签名有效期为一小时。上传成功后，服务端会读取正式对象并使用临时磁盘运行音频校验，单次确认的处理超时为 90 秒。

### 日志

服务、批处理和账号工具使用 Zap。通过 `[logger].level` 设置级别，`format` 可选 `json` 或 `console`。设置 `path` 后，Lumberjack 按配置级别写入并轮转文件，stderr 只输出 `warn` 及以上日志，也遵守配置级别。留空 `path` 时，日志按配置级别输出到 stderr。文件轮转由 `max_size`（MB）、`max_backups`、`max_age`（天）和 `compress` 控制保留策略。并行运行的进程各用自己的日志文件路径。

## API 接口

`POST /auth/login` 接收包含 `username`、`password` 的 JSON，成功时设置会话 Cookie 并返回 204。`GET /auth/session` 返回当前用户，`POST /auth/logout` 注销会话。以下业务接口需要该 Cookie，`GET /health` 可直接访问。

### S3 直传接口

1. `POST /uploads` 接收 `{"filename":"recording.m4a","size":209715200}`，其中 `size` 是字节数。启用时返回 `enabled`、`upload_id`、`url` 和 `headers`。未启用时 `enabled` 为 `false`。
2. 对 `url` 发起 `PUT`，按 `headers` 设置请求头并发送文件原始字节。
3. `POST /uploads/{upload_id}/complete` 校验对象并返回与 `POST /orders/stream` 一样的建单响应。确认需在申请后 24 小时内由同一账号发起。订单仍可见时，重复确认返回同一订单。

### POST /orders - 远程 URL 创建订单

**请求**
```json
{
  "audio_url": "https://example.com/audio.mp3",
  "need_subtitle": false,
  "need_meeting_note": false,
  "callback_url": ""
}
```

**响应成功 (200)**
```json
{
  "code": 0,
  "msg": "success",
  "data": {
    "order_no": "019ab93b-7f4e-7382-aa31-9dcfc2802d11",
    "status": "pending",
    "audio_duration": 120
  }
}
```

### POST /orders/stream - 流式上传创建订单

**请求** (multipart/form-data)
```
audio: <file>
need_subtitle: false
need_meeting_note: false
callback_url: ""
```

### GET /orders/:order_no - 查询订单

### GET /orders - 订单列表

**查询参数**
| 参数           | 类型   | 说明                    |
| -------------- | ------ | ----------------------- |
| limit          | int    | 1–100，默认 20          |
| page           | int    | 从 1 开始的页码          |
| q              | string | 按录音文件名或订单号搜索   |
| after_order_no | string | 分页游标                |
| after_time     | string | RFC3339 格式，分页游标  |

传入 `page` 或非空搜索词时返回 `orders`、`page`、`total_pages` 和 `total`，并使用页码分页。游标模式只返回 `orders`。新订单号使用 UUIDv7。

### DELETE /orders/:order_no - 取消订单

### DELETE /orders/:order_no/record - 删除转写记录

订单所有者可以删除已完成、失败、已取消或已过期的记录。成功返回 204。删除写入 `deleted_at`，从用户列表、搜索和详情中隐藏该订单。数据库保留订单、关联结果和对象键。

### GET /results/:order_no - 转写结果

返回与 ASR 格式一致的结构化数据。

### POST /subtitles/:order_no - 生成字幕

订单状态为成功后可调用。生成请求返回 HTTP 202 和任务状态。同一订单的同类任务只会排队一次，失败后可再次提交。

### GET /subtitles/:order_no - 获取字幕

返回 `status`，可能为 `idle`、`queued`、`processing`、`success` 或 `failed`。成功时包含 `subtitle_content`。

### POST /meeting_notes/:order_no - 生成会议纪要

订单状态为成功后可调用，需要启用 LLM。提交和重试行为与字幕接口一致。

### GET /meeting_notes/:order_no - 获取会议纪要

返回与字幕接口相同的任务状态，成功时包含 `summary_text`。字幕和会议纪要的任务状态保存在 SQLite，网页关闭后继续处理。服务异常退出时，未完成的工作可在租约过期后重新执行。

### GET /health - 健康检查

## 转写流程

上传并保存到 S3 后立即返回订单号，订单初始状态为 `pending`。后台提交 Qwen 后转为 `processing`，识别结束进入 `success` 或 `failed`，用户也可取消未完成任务。服务启动时会恢复已上传的排队订单，并按已保存的任务 ID 继续查询进行中的订单。结果与成功状态在同一个数据库事务中写入。若服务在 Qwen 接受请求、任务 ID 尚未写入 SQLite 的瞬间中断，恢复时可能重新提交。

## 音频限制

| 限制项   | 最大值 |
| -------- | ------ |
| 文件大小 | 1GB    |
| 时长     | 6小时  |

## 错误码

| code | msg                                  | 说明              |
| ---- | ------------------------------------ | ----------------- |
| 1001 | internal error                       | 服务器内部错误    |
| 1002 | invalid parameters                   | 参数错误          |
| 1003 | audio file exceeds 1GB limit         | 音频文件超过1GB   |
| 1004 | audio duration exceeds 6 hours limit | 音频时长超过6小时 |
| 5001 | order not found                      | 订单不存在        |
| 5002 | invalid order status                 | 无效订单状态      |
| 5003 | result not found                     | 结果不存在        |
| 5004 | subtitle not found                   | 字幕不存在        |
| 5005 | meeting note not found               | 会议纪要不存在    |
| 5006 | llm not enabled                      | LLM 未启用        |
