# VREC - 语音识别服务

VREC 提供录音转写、字幕和会议纪要。服务使用 Gin、SQLite 和 S3，通过 FFmpeg API 读取音频元数据，并调用阿里云 Qwen 转写。

## 配置

将 [配置示例](config.toml.example) 复制为 `config.toml`，填写 S3 地址、凭据和 ASR 密钥。若使用会议纪要，填写 `[llm]` 并启用。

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

本地开发可在仓库根目录运行 `npm start` 或 `./scripts/restart.sh`。脚本编译并重启 Go 服务，Web 前端随 Go 二进制一同启动。默认地址为 `http://127.0.0.1:18081/`，日志见 `bin/vrec-dev.log`。可通过 `VREC_CONFIG`、`VREC_BIND` 和 `VREC_PORT` 覆盖配置文件、监听地址及端口。与 Docker 实例并行运行时，为本地实例指定一个空闲端口，例如 `VREC_PORT=18082 npm start`。

ASR 端点和模型见配置示例的 `[asr]`，密钥需与端点地域匹配。已有任务应在原端点完成查询后再切换配置。请求格式见 [阿里云 Qwen 转写文档](https://www.alibabacloud.com/help/en/model-studio/qwen-audio-asr-filetrans-http-api)。

### Web 界面与账号

浏览器打开 `http://localhost:8080/`。登录后可上传录音并取得订单号，查看或取消进行中的任务，以及下载转写、字幕和会议纪要。取消任务前会弹出确认框。登录表单的眼睛图标用于查看当前输入的密码。订单和产物只对提交它们的账号可见；升级前创建的无归属订单仍在数据库中，但不会显示在个人工作台。

账号通过服务器本地工具管理。工具和服务读取同一份配置及 SQLite 数据库。终端交互会隐藏密码，支持从标准输入读取单行密码进行自动化。

```sh
go run ./cmd/accounts -config config.toml create alice
go run ./cmd/accounts -config config.toml reset-password alice
```

用户名区分大小写，密码需要 12–72 字节。重置密码会注销该账号的所有会话，重新登录后仍可访问原有订单。网页没有注册或重置入口，业务 API 也需要登录会话。通过 HTTPS 反向代理访问时，将 `[server].secure_cookie` 设为 `true`。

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

### 日志

服务、批处理和账号工具使用 Zap。通过 `[logger].level` 设置级别，`format` 可选 `json` 或 `console`。日志输出到 stderr。设置 `path` 后，Lumberjack 同时写入并轮转文件，由 `max_size`（MB）、`max_backups`、`max_age`（天）和 `compress` 控制保留策略。并行运行的进程各用自己的日志文件路径。

## API 接口

`POST /auth/login` 接收包含 `username`、`password` 的 JSON，成功时设置会话 Cookie 并返回 204。`GET /auth/session` 返回当前用户，`POST /auth/logout` 注销会话。以下业务接口需要该 Cookie，`GET /health` 可直接访问。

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
    "order_no": "550e8400-e29b-41d4-a716-446655440000",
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
| limit          | string | 1-100，默认20           |
| after_order_no | string | 分页游标                |
| after_time     | string | RFC3339 格式，分页游标  |

### DELETE /orders/:order_no - 取消订单

### GET /results/:order_no - 转写结果

返回与 ASR 格式一致的结构化数据。

### POST /subtitles/:order_no - 生成字幕

订单状态为成功后可调用。

### GET /subtitles/:order_no - 获取字幕

### POST /meeting_notes/:order_no - 生成会议纪要

订单状态为成功后可调用，需要启用 LLM。

### GET /meeting_notes/:order_no - 获取会议纪要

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
