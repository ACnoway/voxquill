# VoxQuill · 声笺

自托管的中文配音工作台。VPS 管理用户、音色、生成队列与作品；GPU 电脑按需开机，主动领取任务并上传 WAV。VPS 不需要显卡或 Python，家里的电脑不开放端口，也不需要固定 IP。

```text
浏览器 / API 客户端 ──HTTPS──▶ Caddy ──▶ Go Server + 内嵌 Vue 3 工作台
                                            ├── PostgreSQL（账号、队列、元数据）
Windows Go Worker ─────HTTPS 主动拉取────────▶ └── 私有音频卷
    └── 本地进程管道 ──▶ Qwen3-TTS / IndexTTS 2.5（Python + CUDA）
```

- Qwen3 预设音色、声音设计、参考音色克隆，IndexTTS 参考情绪、八维情绪和文字描述；双模型 A/B 试听、参数复用、逐行批量、TXT、WAV 和 ZIP 导出。
- 单活跃任务/Worker；按模型能力 FIFO 领取，PostgreSQL `SKIP LOCKED` 防止重复领取。空闲轮询 3 秒，约 12 秒续租，90 秒无续租后回收，失联累计 3 次标记失败。取消立即使租约失效，旧 Worker 不能覆盖结果。**恢复粒度是一条任务，不是单个分段**；断线可能重复计算。
- 多账号数据隔离，默认无注册。账号由服务器管理员通过 CLI 创建。24 小时 HttpOnly 会话、独立用户 API Key、独立 Worker 凭据。任务文本、参考音色和成品保存在主控，只有领取该任务的受信任节点可下载对应参考音频。

## 1. 启动主控（Linux、Docker Compose v2、OpenSSL）

从仓库根目录执行。首次初始化会创建私有 `.env`，不要提交、转发或覆盖它。

```bash
sh scripts/init.sh
# 默认仅本机访问。使用域名时先改 .env 中的 VQ_ORIGIN，例如 https://tts.example.com（无尾斜线）
docker compose up -d --build --wait
# Bash；密码 12–72 字节，仅由标准输入传入
read -rsp 'Password: ' pass; echo
printf '%s\n' "$pass" | docker compose exec -T server voxquill-server passwd owner
unset pass
```

重复执行 `passwd 用户名` 可创建其他账号或重置密码（同时注销该账号全部会话、撤销其 API Key）。登录全局每分钟最多 20 次尝试，适用于个人或小团队。

**临时自用**：默认仅监听 VPS 上的 `127.0.0.1:8090`。本地运行 `ssh -N -L 127.0.0.1:8090:127.0.0.1:8090 nldev`，浏览器和 Worker 均使用 `http://127.0.0.1:8090`。这只是主控的调试入口，不转发本地模型。浏览器地址须与 `VQ_ORIGIN` 一致。

**正式域名**：DNS 指向 VPS，按 [Caddy 示例](deploy/Caddyfile.example) 将域名反代到回环端口，配置 `VQ_ORIGIN=https://你的域名` 后执行 `docker compose up -d`。仅通过 HTTPS 访问；不要公开数据库、原工作台 7860/8000 或主控 HTTP 端口。代理需允许 128 MiB 结果上传及长时间下载。变更 `VQ_PORT` 时同步修改代理；修改 `.env` 中的数据库密码不会改变已有数据库里的密码。

## 2. 连接 GPU 节点

将构建产物 `bin/voxquill-worker.exe` 放在本地仓库 `bin` 下，PowerShell 运行：

```powershell
cd F:\tts\voxquill
.\scripts\worker.ps1 -Server https://tts.example.com -Root F:\tts -NodeName home-pc
```

按提示输入服务端 `.env` 中的 `VQ_WORKER_TOKEN`，不是登录密码或个人 API Key。无须启动旧的 `启动API.bat`。避免本地工作台与 Worker 同时占用同一显卡。关闭节点按 Ctrl+C；可在工作台观察节点在线状态（最多约 40 秒延迟）。

可直接启动 Worker，配置来自 `VQ_SERVER`、`VQ_WORKER_TOKEN`、`VQ_NODE`（字母数字及 `_.-`，各节点应不同）、`VQ_ROOT`（不设置时为当前目录）。非回环 URL 必须为 HTTPS。测试专用 `VQ_MOCK=1` 会返回测试音，**不是语音**，只接独立测试库；`VQ_ONCE=1` 在处理一个任务后退出。`VQ_DEBUG=1` 输出本地 Python 诊断，可能含台词和路径。

### 模型目录（复用原声笺环境）

Worker 已内嵌 [两个模型适配器](engines)，不用运行 Python Web 服务。**不包含模型、第三方源码、Python 环境或 CUDA 驱动**。只安装一种模型也可接单。当前适配原有目录和依赖版本，不是通用自动安装器：

```text
F:\tts\                              # VQ_ROOT
  envs\qwen3\Scripts\python.exe       # qwen-tts / torch / soundfile / safetensors
  envs\index-tts\Scripts\python.exe   # IndexTTS 2.5 独立环境（Python 3.11）
  apps\index-tts\                     # 含 indextts.infer_v2_5 的本地源码及依赖
  apps\qwen3\config.json              # 可选，仅复用 segment_chars 和 idle_seconds
  models\qwen3\{Base,CustomVoice,VoiceDesign}\
  models\index-tts\2.5\               # 含 hf_cache、qwen0.6bemo4-merge 等
  runtime\sox\
  cache\tmp\                           # 可写
```

默认每段约 160 字，空闲 300 秒卸载。Windows 的 Qwen 环境建议使用支持 `backend='pread'` 的 safetensors（实测 0.8.0）；IndexTTS Windows 适配原版单文件 F32 Wav2Vec2-BERT 权重，逐张量载入。若显存或 Windows 提交内存不足，关闭其他占用较大的程序并查看本地诊断。文字情绪会额外加载 QwenEmotion。

旧 `voices/`、`outputs/` **不会自动上传**。如需迁移，登录后在音色库上传有权使用的 1–30 秒 PCM16 WAV（单/双声道，8–96 kHz，≤16 MiB），补充参考原文。仅使用已获授权的声音及文本，独立核对模型和组件许可。

## 3. 异步 API

在主控运行 `docker compose exec server voxquill-server api-key owner` 生成或轮换用户密钥，仅输出一次。把它保存在调用端的 `VQ_API_KEY`，不要把 Worker 令牌发给浏览器或普通用户。

```bash
base=https://tts.example.com
curl -fsS "$base/api/jobs" -H "Authorization: Bearer $VQ_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '[{"model":"CustomVoice","input":"你好，欢迎使用声笺。","voice":"Vivian","language":"Chinese","pause_ms":180}]'
# 返回 202 + 任务数组，用返回值中的 id 查询；state=done 后下载
id=替换为任务ID
curl -fsS "$base/api/jobs/$id" -H "Authorization: Bearer $VQ_API_KEY"
curl -fsS "$base/api/jobs/$id/audio" -H "Authorization: Bearer $VQ_API_KEY" -o out.wav
```

- `POST /api/jobs` 接收 [Request](internal/protocol/protocol.go) 数组；每批 ≤100 条、总计 ≤20000 字；每用户最多 200 条未完成任务。`Base` 和 `IndexTTS` 的 `voice` 填 `GET /api/voices` 返回的音色 ID。`VoiceDesign` 需 `instructions`。
- `GET /api/jobs` 返回最近 250 条和未完成任务；`POST /api/jobs/{id}/cancel` 取消；`POST /api/bundle` 发 `{"ids":["…"]}`，最多 100 条、1 GiB。单个任务结果 ≤128 MiB。
- `POST /api/voices` 为 multipart，字段 `name`、`transcript`、`file` 或 `source`（生成结果 ID）。`PATCH /api/voices/{id}` 更新名称与原文。
- 这是异步接口，不兼容旧版同步 `/v1/audio/speech`。运行中任务取消后节点可能要等到下一次心跳才停止。

## 4. 开发与验证

Linux 构建机需要 Go 1.24+、Node 20.19+ 或 22.12+、npm。先生成 `web/dist`，再由 `go:embed` 编入服务端。

```bash
sh scripts/build.sh   # npm ci、vue-tsc、Vite、Linux 双端及 Windows amd64 Worker
sh scripts/test.sh    # Docker 临时 PostgreSQL，go vet、-race、并发领取、租约、账号隔离、目录外 mock Worker 回传
```

可单独运行 `go test ./internal/node ./internal/wav`。非 Docker 运行服务端时，设置 `DATABASE_URL`、`VQ_WORKER_TOKEN`、`VQ_ORIGIN`、`VQ_DATA`（默认 `data/`）、`VQ_LISTEN`（默认 `127.0.0.1:8090`）；`bin/voxquill-server` 及其子命令与容器相同。首次连接自动建表。

## 运维边界

使用受信任的自有 Worker。当前所有节点共用一个调度令牌，节点能领取不同用户的任务。开放给更多人之前应补充按节点撤销、网络侧限流、存储配额和清理策略。数据库和音频卷必须一起备份，做好磁盘容量监控；默认不自动清理历史文件。`docker compose down` 保留数据，**不要加 `-v`**。目前为单主控、单区域存储，不包含自动关机、跨区复制或分段断点续传。
