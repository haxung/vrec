# VREC - 语音识别服务

语音识别（ASR）后端服务，支持音频上传、转写、字幕生成、会议纪要。

## 技术栈

- **Web 框架**: Gin
- **数据库**: PostgreSQL + pgx/v5
- **对象存储**: AWS S3 SDK v2 (支持 MinIO 等兼容存储)
- **音频处理**: FFmpeg + FFprobe
- **日志**: Uber zap + lumberjack (日志切割)
- **配置**: TOML (pelletier/go-toml/v2)
- **ASR**: 阿里云 FunAudio ASR (REST API, 轮询模式)
- **LLM**: 支持会议纪要生成

## 目录结构

```
vrec/
├── cmd/
│   ├── main.go              # 服务端入口
│   └── local/               # 本地批量处理工具
├── internal/
│   ├── config/              # 配置加载
│   ├── handler/             # HTTP 请求处理
│   │   └── order.go        # 订单/转写/字幕/会议纪要
│   ├── middleware/          # 中间件 (日志)
│   ├── model/              # 数据模型
│   ├── repository/         # 数据库访问
│   ├── service/            # 业务逻辑
│   │   ├── asr.go         # ASR 服务
│   │   ├── asr_worker.go  # ASR 轮询 worker
│   │   ├── s3.go          # S3 服务
│   │   ├── audio.go       # 音频解析
│   │   ├── subtitle.go    # 字幕生成
│   │   ├── meeting_note.go # 会议纪要生成
│   │   └── llm.go         # LLM 服务
│   └── pkg/
│       ├── errors/         # 统一错误码
│       ├── logger/         # 日志初始化
│       └── response/       # 统一响应格式
├── schema.sql              # 数据库表结构
├── config.toml.example     # 配置示例
└── README.md
```

## 配置说明

```toml
[server]
port = "8080"

[database]
host = "localhost"
port = "5432"
username = "postgres"
password = "postgres"
name = "vrec"

[s3]
endpoint = "s3.amazonaws.com"
access_key = ""
secret_key = ""
bucket = "vrec"
region = "us-east-1"
url_expire_days = 3

[asr]
api_key = ""                    # 阿里云 FunAudio ASR API Key
model = "fun-asr"

[llm]
enabled = false
api_url = ""                    # LLM API 地址（OpenAI compatible）
api_key = ""
model = "gpt-3.5-turbo"

[logger]
level = "info"
format = "json"
path = "app.log"
```

## API 接口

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
    "status": "processing",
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

## 业务流程

### 音频转写流程

```
1. 上传音频 (流式/远程URL)
         │
         ▼
2. 解析音频元数据 (FFprobe)，校验大小和时长限制
         │
         ▼
3. 上传音频到 S3，生成预签名 URL
         │
         ▼
4. 提交 ASR 任务到阿里云 FunAudio
         │
         ▼
5. 后台 Worker 每分钟轮询任务状态
         │
         ▼
6. 任务完成后下载结果、上传到 S3、保存到数据库
         │
         ▼
7. 如果有回调地址，推送结构化结果
```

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
