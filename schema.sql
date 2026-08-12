-- orders 表：音频处理订单
CREATE TABLE orders (
    id              BIGSERIAL PRIMARY KEY,
    order_no        UUID NOT NULL UNIQUE,             -- 订单号
    status          VARCHAR(20) DEFAULT 'pending',  -- pending/processing/success/failed/canceled/expired
    task_id         VARCHAR(64),                     -- ASR 任务 ID
    callback_url    TEXT,                            -- 回调地址（可选）

    -- 原始音频信息
    original_url    TEXT,                            -- 原始音频地址
    source          VARCHAR(20),                     -- 来源: local/remote/stream

    -- 音频元数据
    audio_duration  BIGINT,                          -- 音频时长（秒）
    audio_format   VARCHAR(50),                     -- 音频格式 mp3/wav/m4a等
    sample_rate     BIGINT,                          -- 采样率 Hz
    channels        INT,                             -- 声道数
    bit_rate        BIGINT,                          -- 比特率 bps
    codec           VARCHAR(50),                     -- 编解码器

    -- S3 存储
    s3_key          TEXT,                            -- S3 对象 key
    s3_url          TEXT,                            -- S3 外链（预签名）
    s3_expires_at   TIMESTAMP,                       -- S3 链接过期时间

    -- 可选功能
    need_subtitle   BOOLEAN DEFAULT FALSE,          -- 是否需要字幕
    need_meeting_note BOOLEAN DEFAULT FALSE,        -- 是否需要会议纪要

    created_at      TIMESTAMP DEFAULT NOW(),
    updated_at      TIMESTAMP DEFAULT NOW()
);

-- 自动更新 updated_at 的触发器函数
CREATE OR REPLACE FUNCTION update_updated_at_column()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$ language 'plpgsql';

-- orders 表的触发器
CREATE TRIGGER update_orders_updated_at
    BEFORE UPDATE ON orders
    FOR EACH ROW
    EXECUTE FUNCTION update_updated_at_column();

-- transcription_results 表：转写结果
CREATE TABLE transcription_results (
    id              BIGSERIAL PRIMARY KEY,
    order_no        UUID NOT NULL REFERENCES orders(order_no),
    result_s3_key   TEXT,                             -- S3 存储 key（转写结果）
    result_text     TEXT,                             -- 转写文本（小于阈值时直接存储）
    subtitle_s3_key TEXT,                             -- 字幕 S3 key
    created_at      TIMESTAMP DEFAULT NOW(),
    updated_at      TIMESTAMP DEFAULT NOW()
);

CREATE TRIGGER update_transcription_results_updated_at
    BEFORE UPDATE ON transcription_results
    FOR EACH ROW
    EXECUTE FUNCTION update_updated_at_column();

-- meeting_summaries 表：会议纪要
CREATE TABLE meeting_summaries (
    id              BIGSERIAL PRIMARY KEY,
    order_no        UUID NOT NULL REFERENCES orders(order_no),
    summary_s3_key  TEXT,                             -- 会议纪要 S3 key
    summary_text    TEXT,                             -- 会议纪要文本
    created_at      TIMESTAMP DEFAULT NOW(),
    updated_at      TIMESTAMP DEFAULT NOW()
);

CREATE TRIGGER update_meeting_summaries_updated_at
    BEFORE UPDATE ON meeting_summaries
    FOR EACH ROW
    EXECUTE FUNCTION update_updated_at_column();

-- 索引
CREATE UNIQUE INDEX idx_orders_order_no ON orders(order_no);
CREATE INDEX idx_orders_status ON orders(status);
CREATE INDEX idx_orders_created_at ON orders(created_at);
CREATE INDEX idx_transcription_results_order_no ON transcription_results(order_no);
CREATE INDEX idx_meeting_summaries_order_no ON meeting_summaries(order_no);
