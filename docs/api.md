# HTTP API

## 会话与响应

| 接口 | 请求与响应 |
| --- | --- |
| `POST /auth/login` | 接收 `application/json`，字段为 `username` 和 `password`。成功返回 HTTP 204 并设置 `vrec_session` Cookie，会话有效期 24 小时 |
| `GET /auth/session` | 返回 HTTP 200 和包含当前用户的 `user` 对象 |
| `POST /auth/logout` | 注销当前会话并清除 Cookie，成功返回 HTTP 204 |
| `GET /health` | 无需登录，返回 HTTP 200 和 `{"status":"ok"}`。可用来检查 HTTP 进程是否正常响应 |

登录并发达到上限时，登录接口返回无正文的 HTTP 429。

业务接口需要携带会话 Cookie。未登录或会话失效时返回 HTTP 401，订单不存在、已删除或不属于当前账号时，受订单访问控制的接口返回 HTTP 404。

业务响应通常包含 `code`、`msg` 和可选的 `data`。HTTP 200 也可能携带业务错误，客户端应检查 `code`。`code: 0` 表示成功。HTTP 204 响应没有正文。

## 建单

三个建单入口都在音频写入 S3 后返回订单号，`audio_duration` 的单位为秒。新订单号使用 UUIDv7。

### S3 直传接口

1. `POST /uploads` 接收 `{"filename":"recording.m4a","size":209715200}`，其中 `size` 是字节数。启用时返回 `enabled`、`upload_id`、`url` 和 `headers`。未启用时 `enabled` 为 `false`。
2. 对 `url` 发起 `PUT`，按 `headers` 设置请求头并发送文件原始字节。
3. `POST /uploads/{upload_id}/complete` 无需请求体。服务校验对象并返回与 `POST /orders/stream` 一样的建单响应。确认需在申请后 24 小时内由同一账号发起。在会话有效期内，若订单仍可见，同一账号重复确认会收到同一订单。

上传对象缺失、大小与申请时声明的大小不符，或对象在确认期间发生变化时，确认接口可能返回 HTTP 409。HTTP 410 表示上传不可用或已过期，需重新申请。HTTP 422 表示音频无法通过校验。存储配置见 [S3 直传部署说明](deployment.md#s3-直传)。

### POST /orders - 远程 URL 创建订单

远程录音必须通过无内嵌凭据的公开 HTTP 或 HTTPS 地址访问。重定向到的地址也受同样的网络限制。服务端最多下载 1 GiB，下载总超时为 10 分钟。

**请求**

```json
{
  "audio_url": "https://example.com/audio.mp3",
  "need_subtitle": false,
  "need_meeting_note": false,
  "callback_url": ""
}
```

**成功响应（HTTP 200）**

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

**请求（`multipart/form-data`）**

```
audio: <file>
need_subtitle: false
need_meeting_note: false
callback_url: <可选回调地址>
```

这两个入口接受可选的 `callback_url`、`need_subtitle` 和 `need_meeting_note`。配置订单回调时，VREC 在转写成功后向该地址发送 JSON，包含 `order_no`、`status`、转写结果和两个布尔字段。需要生成字幕或纪要时，调用对应的生成接口。回调地址必须使用公开 HTTP 或 HTTPS 地址，请求总超时为 15 秒。回调直接请求配置的地址，重定向响应视为失败。回调失败记录到日志，客户端可继续查询订单和结果。

## 订单与结果

### GET /orders/:order_no - 查询订单

返回订单状态、音频元数据、原始地址、S3 读取地址及其过期标志 `s3_expired`。状态包括 `pending`、`processing`、`success`、`failed`、`canceled` 和 `expired`。

### GET /orders - 订单列表

| 参数           | 类型   | 说明                    |
| -------------- | ------ | ----------------------- |
| limit          | int    | 1–100，默认 20          |
| page           | int    | 从 1 开始的页码          |
| q              | string | 按录音文件名或订单号搜索，最长 200 个字符   |
| after_order_no | string | 分页游标                |
| after_time     | string | RFC3339 格式，分页游标  |

传入 `page` 或非空搜索词时返回 `orders`、`page`、`total_pages` 和 `total`，并使用页码分页。游标模式只返回 `orders`，按创建时间和订单号降序排列。请求下一批时，将上批最后一条的 `order_no` 和 `created_at` 分别传给 `after_order_no` 和 `after_time`。

### DELETE /orders/:order_no - 取消订单

对 `pending` 或 `processing` 的订单发起取消。成功返回 HTTP 200 和 `code: 0`，可通过订单详情确认最终状态。

### DELETE /orders/:order_no/record - 删除转写记录

订单所有者可以删除已完成、失败、已取消或已过期的记录。成功返回 204。删除写入 `deleted_at`，从用户列表、搜索和详情中隐藏该订单。数据库保留订单、关联结果和对象键。

### GET /results/:order_no - 转写结果

返回 `order_no`、`file_url`、`properties` 和 `transcripts`。转写正文无法解析成结构化 JSON 时，返回 `order_no` 和 `result_text`。转写结果尚未保存时返回业务码 `5003`。

## 字幕与会议纪要

| 产物 | 提交任务 | 获取状态和结果 | 成功时的正文字段 |
| --- | --- | --- | --- |
| SRT 字幕 | `POST /subtitles/:order_no` | `GET /subtitles/:order_no` | `subtitle_content` |
| 纯文本会议纪要 | `POST /meeting_notes/:order_no` | `GET /meeting_notes/:order_no` | `summary_text` |

订单进入 `success` 后可提交生成任务。会议纪要还需要启用 `[llm].enabled`。任务已完成时，提交接口返回 HTTP 200 和结果。其他已受理的提交返回 HTTP 202，`data` 包含 `order_no` 和 `status`。同一订单的同类任务在排队或执行期间可重复查询，失败后可再次提交。

查询接口返回 `idle`、`queued`、`processing`、`success` 或 `failed`。客户端在排队或执行时可轮询查询接口，成功后从 `data` 读取正文。

内置提示词要求新生成的纪要使用纯文本，Web 工作台将纪要下载为 `.txt`。已有纪要保留原始正文。

## 音频限制

HTTP 建单接口允许的最大音频大小为 1 GiB（1073741824 字节），时长上限为 6 小时。

## 错误码

| code | msg                                  | 说明              |
| ---- | ------------------------------------ | ----------------- |
| 1001 | internal error                       | 服务器内部错误    |
| 1002 | invalid parameters                   | 参数错误          |
| 1003 | audio file exceeds 1GB limit         | 音频文件超过 1 GiB   |
| 1004 | audio duration exceeds 6 hours limit | 音频时长超过 6 小时 |
| 5001 | order not found                      | 订单不存在        |
| 5002 | invalid order status                 | 无效订单状态      |
| 5003 | result not found                     | 结果不存在        |
| 5006 | llm not enabled                      | LLM 未启用        |
