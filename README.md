# VoxQuill · 声笺

自托管的中文配音工作台。VPS 管理用户、音色、生成队列与作品；GPU 电脑按需开机，主动领取任务并上传 WAV。VPS 不需要显卡或 Python，家里的电脑不开放端口，也不需要固定 IP。

```text
浏览器 / API 客户端 ──HTTPS──▶ Caddy ──▶ Go Server + 内嵌 Vue 3 工作台
                                            ├── SQLite / PostgreSQL（账号、队列、元数据）
Windows Go Worker ─────HTTPS 主动拉取────────▶ └── 私有音频卷
    └── 本地进程管道 ──▶ Qwen3-TTS / IndexTTS 2.5（Python + CUDA）
```

- Qwen3 预设音色、声音设计、参考音色克隆，IndexTTS 参考情绪、八维情绪和文字描述；双模型 A/B 试听、参数复用、逐行批量、TXT、WAV 和 ZIP 导出。
- 单活跃任务/Worker；按模型能力 FIFO 领取，SQLite 原子更新 / PostgreSQL `SKIP LOCKED` 防止重复领取。空闲轮询 3 秒，约 12 秒续租，90 秒无续租后回收，失联累计 3 次标记失败。取消立即使租约失效，旧 Worker 不能覆盖结果。**恢复粒度是一条任务，不是单个分段**；断线可能重复计算。
- 多账号数据隔离，默认无注册。管理员通过网页创建、停用用户和重置密码。24 小时 HttpOnly 会话、独立用户 API Key、独立 Worker 凭据。任务文本、参考音色和成品保存在主控，只有领取该任务的受信任节点可下载对应参考音频。

## 1. 启动主控（Linux、Docker Compose v2）

### 默认 SQLite，单容器

从 [Releases](https://github.com/ACnoway/voxquill/releases/tag/v0.1.0) 下载 `compose.yaml` 到一个新目录，或执行：

```bash
mkdir -p voxquill && cd voxquill
curl -fL https://github.com/ACnoway/voxquill/releases/download/v0.1.0/compose.yaml -o compose.yaml
docker compose up -d --wait
docker compose exec server cat /data/setup-token
```

镜像 `ghcr.io/acnoway/voxquill:v0.1.0` 支持 linux/amd64 和 linux/arm64。无需 `.env` 或外部数据库。访问 `http://127.0.0.1:8090`，输入上面读取的初始化码，创建管理员。初始化码仅保存在私有卷中，首次创建账号后失效；尚未初始化时，重启会更换初始化码。**不要公开初始化码**。密码 12–72 字节。登录限制为每分钟全局最多 20 次尝试。

SQLite 位于 `/data/voxquill.db`，启用 WAL、外键、10 秒忙等待和版本化建表。音频和数据库共用 `audio` 命名卷，容器以非 root 用户运行。SQLite 只用于单主控本地盘，勿将数据库放到共享网络文件系统。自定义配置见 [.env.example](.env.example)。

### 可选 PostgreSQL

新装可同时下载 `compose.postgres.yaml`，用以下方式生成 `.env`（仅首次，绝不覆盖已有文件）：

```bash
curl -fL https://github.com/ACnoway/voxquill/releases/download/v0.1.0/compose.postgres.yaml -o compose.postgres.yaml
# 在空目录里使用 Bash；已有 .env 请手动合并配置，保留原密码。
(umask 077; set -eC; pw=$(openssl rand -hex 32); echo "COMPOSE_FILE=compose.yaml:compose.postgres.yaml" > .env; echo "POSTGRES_PASSWORD=$pw" >> .env)
docker compose up -d --wait
docker compose exec server cat /data/setup-token
```

若已克隆源码，也可直接用 `sh scripts/init.sh postgres` 创建同样的配置。若 PostgreSQL 已有独立实例，只用 `compose.yaml`，将 `DATABASE_URL` 指向已有数据库即可。不设置或留空使用 SQLite；已指定 PostgreSQL 后若连接失败，服务报错退出，**不会回退到 SQLite**。

**旧 PostgreSQL 版本升级**：先备份数据库和 `audio` 卷；保留 Compose 项目名、目录、`POSTGRES_PASSWORD` 和原卷。拉取两个 Compose 文件，在旧 `.env` 追加 `COMPOSE_FILE=compose.yaml:compose.postgres.yaml`，再执行 `docker compose up -d --wait`。首次启动自动升级表结构。旧账号不会被自动提权，在服务器上执行 `docker compose exec server voxquill-server promote 你的用户名`，然后重新登录并重新签发该用户的 API Key。不要直接用默认 SQLite 启动旧数据库，**切换后端不迁移数据**。使用原来的全局 `VQ_WORKER_TOKEN` 时可逐台换成独立节点令牌，完成后移除该环境变量并重建服务，否则原全局令牌仍可领取任务。

忘记密码时在服务器使用 Bash（`owner` 换成账号名，密码重置将清除其会话和 API Key）：

```bash
read -rsp 'Password: ' pass; echo
printf '%s\n' "$pass" | docker compose exec -T server voxquill-server passwd owner
unset pass
```

**临时自用**：默认仅监听 VPS 上的 `127.0.0.1:8090`。本地运行 `ssh -N -L 127.0.0.1:8090:127.0.0.1:8090 nldev`，浏览器和 Worker 均使用 `http://127.0.0.1:8090`。这只是主控的调试入口，不转发本地模型。浏览器地址须与 `VQ_ORIGIN` 一致。

**正式域名**：DNS 指向 VPS，按 [Caddy 示例](deploy/Caddyfile.example) 将域名反代到回环端口，配置 `VQ_ORIGIN=https://你的域名` 后执行 `docker compose up -d`。仅通过 HTTPS 访问；不要公开数据库、原工作台 7860/8000 或主控 HTTP 端口。代理需允许 128 MiB 结果上传及长时间下载。变更 `VQ_PORT` 时同步修改代理；修改 `.env` 中的数据库密码不会改变已有数据库里的密码。

## 2. 连接 GPU 节点

管理员登录后，打开「账号设置 → 节点管理」，为受信任的 GPU 电脑创建一个节点（例如 `home-pc`）。令牌只显示一次；撤销令牌后相应任务重新入队。无需启动旧的 `启动API.bat`，避免本地工作台与 Worker 同时占用同一显卡。

### Windows 便携版（当前源码，v0.1.0 旧包仅支持命令行）

![声笺 Windows Worker：左侧配置本地环境与主控，右侧查看任务进度与运行记录](docs/worker.png)

**确认运行版本**：带 Git 构建信息的新版 EXE 会在标题栏末尾显示 7 位提交号。拉取源码不会更新已经编译的 EXE，替换文件也不会更新运行中的窗口。如果右侧仍是装饰声波而没有「任务进度」，请等任务结束，关闭旧窗口，确认快捷方式指向新版 EXE 后重新打开。保留同目录的 `worker.json` 即可沿用配置。

主窗口和「模型管理」都可拖动边框调整大小或最大化。窗口按 Windows 显示缩放绘制，放大窗口可查看更多路径和日志。右上角绿色表示已连接，橙色时请查看状态文字与「运行记录」。记录保留本次打开窗口以来最近 50 条消息，不写入配置文件。

右侧「任务进度」显示本机当前任务的模型、阶段和已用时间。合成时显示当前段与总段数，百分比按**已完成分段**计算，不是剩余时间估算。例如正在合成第 2/5 段时为 20%；单段任务在该段合成完之前保持 0%。合成 100% 后仍需上传，请以「任务已上传」为准。完成、取消或停止后清空当前进度，不显示台词、参考原文或令牌。

1. 将新版 `voxquill-worker-windows-amd64.zip` 解压到自己有写权限的目录，双击根目录的 `voxquill-worker.exe`。也可单独使用 EXE，无需安装 GUI 运行库。只构建 Worker：在仓库根目录执行 `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -o bin/voxquill-worker.exe ./cmd/worker`（Bash）。
2. **运行目录**选含 `envs`、`apps` 的受信任目录，例如 `F:\tts`。如果 EXE 在 `F:\tts\voxquill\bin`，可点「查找环境」从程序目录逐层向上查找，确认后填入。若提示缺少 `...\bin\envs\qwen3\Scripts\python.exe`，先检查这里，不必重新下载模型。
3. **模型库**可选其他程序共用的目录（如 `D:\AI\models`），留空用运行目录下的 `models`。点「模型管理」可按模型浏览已有权重或下载，详见下文。「检查模型」分别显示运行环境缺项和每个权重目录；只检查本地文件，不联网、不执行 Python、不验证依赖与 CUDA。
4. 填写主控地址（例如 `https://tts.example.com`，仅回环地址可用 HTTP）、区分大小写的节点名称和节点令牌，**不是登录密码或个人 API Key**。点「保存并启动」，看到「在线，等待任务」即连接成功。点「停止节点」或关闭窗口会中断当前任务并释放模型；工作台离线状态最多约延迟 40 秒。

「保存配置」可只保存、不启动。设置保存在 **EXE 同目录的 `worker.json`**，不依赖快捷方式的工作目录。程序目录及子目录自动存为相对路径（`.` 表示程序目录），外部位置存为绝对路径。要整体搬迁，可将 EXE 放在 `envs` 旁，运行目录填 `.`，模型放在 `models` 下；换电脑后仍须检查 Python 环境、路径和 CUDA。缓存留在运行目录的 `cache` 下。升级时只需替换 EXE。

默认不保存令牌。勾选「在此电脑记住令牌」后，使用 Windows DPAPI 加密，绑定当前用户、主控地址和节点名；换电脑或账号后请重新输入。取消勾选并保存可清除已记住的令牌。不要分享 `worker.json`，不要使用来源不明的配置、Python 环境或模型。

### 共用模型库与按需下载

停止节点后打开「模型管理」。**已有模型不必复制、改名或下载**：在对应行选包含 `config.json`（IndexTTS 为 `config.yaml`）的具体文件夹，例如将 Base 指向另一程序的 `E:\voices\clone`，其余行留空自动查找。点「刷新」查看解析结果，再点「应用设置」→ 主窗口「保存配置」。单独指定的路径优先，找不到也不会偷偷切到别处；清空该行即可恢复自动。`worker.json` 示例片段：

```json
{
  "root": "F:\\tts",
  "models": "D:\\AI\\models",
  "model_endpoint": "https://hf-mirror.com",
  "model_dirs": { "Base": "E:\\voices\\clone", "IndexTTS": "D:\\IndexTTS\\checkpoints" }
}
```

自动模式优先选文件齐全的目录：旧版 `qwen3\Base`、`index-tts\2.5` 等 → `组织\仓库名` → `仓库名` → `Base`、`CustomVoice`、`VoiceDesign`、`IndexTTS` → 模型库自身（Qwen 按 `tts_model_type` 识别，IndexTTS 按 `config.yaml` 和 `gpt.pth` 识别）→ Hugging Face Hub 缓存中的 `models--组织--仓库名\snapshots\<refs/main 指向的版本>`。其他快照可直接指定到具体文件夹。只查上述位置，不递归扫描硬盘。检查与启动使用同一规则，只有运行环境和权重文件都找到的模型才会接单。

**没有权重也可直接下载**，无需先配置 Python、GPU、主控或令牌。在对应行点「下载」，确认来源、目录和所需空间。默认补齐识别到的残缺目录；全新安装按下表落盘。也可在该行选独立空目录。保存的是普通模型文件，可直接供其他兼容程序读取。

| 模型 | 新下载的默认位置（相对模型库） | 约占空间 |
| --- | --- | ---: |
| Base / CustomVoice / VoiceDesign | `Qwen\Qwen3-TTS-12Hz-1.7B-Base` 等，后缀对应所选模型 | 每种 4.6 GB |
| IndexTTS | `IndexTeam\IndexTTS-2.5`，含 `qwen0.6bemo4-merge` 和 `hf_cache` | 8.3 GB |

**切换下载源**：在「模型管理 → 下载源」点「HF 镜像」填入第三方 `https://hf-mirror.com`，或粘贴自建的 Hugging Face 兼容 HTTPS 基地址（可带路径前缀，不带账号、密码、查询参数或片段）。点「官方」清空，默认使用 `https://huggingface.co`。下载立即使用框内地址；要保留设置，点「应用设置」再「保存配置」。命令行单独使用 `HF_ENDPOINT`。这不是魔搭原生 API。

源必须支持 `/api/models/{组织}/{仓库}?blobs=true`（含版本、大小和摘要）和 `/{组织}/{仓库}/resolve/{版本}/{文件}`。清单及文件均从所选源请求，允许 HTTPS 重定向至下载服务，可设 `HTTPS_PROXY`；失败不自动换源。**仅使用可信镜像**，校验依据也由源提供，无法防止源本身篡改。IndexTTS 还会从 NVIDIA、FunASR、Facebook 仓库获取 BigVGAN、CAMPPlus 和 W2V-BERT 配套文件。请先核对各模型许可。每次按仓库版本和[固定文件清单](internal/node/models.go)下载，核对大小及 LFS SHA-256 / Git blob ID。已有同名文件不一致会停止，不覆盖、不删除，请另选空目录。取消或失败保留已完成的文件，重试会校验并跳过它们；未完成的单个文件重新下载。不要将多个模型下载到同一个具体目录，也不要往第三方管理的缓存快照里补文件。

### 命令行与无人值守

```powershell
# 可选：模型不在运行目录的 models 下时指定
$env:VQ_MODELS = 'D:\语音模型'
.\scripts\worker.ps1 -Server https://tts.example.com -Root F:\tts -NodeName home-pc
```

按提示输入节点令牌，Ctrl+C 退出。Windows 使用 `--cli` 或无参数且同时设置 `VQ_SERVER` 和 `VQ_WORKER_TOKEN` 时按原方式无界面运行；`--gui` 强制打开窗口。Linux 始终使用命令行。命令行不读写 `worker.json`，使用 `VQ_SERVER`、`VQ_WORKER_TOKEN`、`VQ_NODE`（字母数字及 `_.-`，各节点应不同）、`VQ_ROOT`（直接运行默认当前目录）、`VQ_MODELS`（默认 `VQ_ROOT/models`）；相对路径按当前工作目录解析。

命令行也可以单独检查或下载，不会启动节点。`VQ_MODEL_BASE`、`VQ_MODEL_CUSTOMVOICE`、`VQ_MODEL_VOICEDESIGN`、`VQ_MODEL_INDEXTTS` 分别指定各模型的具体文件夹，优先于共享库 `VQ_MODELS`，启动时同样有效。例如：

```powershell
$env:VQ_ROOT = 'F:\tts'
$env:VQ_MODELS = 'D:\AI\models'
$env:VQ_MODEL_BASE = 'E:\voices\clone'  # 可选，不再自动拼接子目录
.\voxquill-worker.exe --check-models
$env:HF_ENDPOINT = 'https://hf-mirror.com'  # 可选；Remove-Item Env:HF_ENDPOINT 恢复官方源
.\voxquill-worker.exe --download CustomVoice  # 显式下载一种，不再弹窗确认
```

仅命令行测试用：`VQ_MOCK=1` 会返回测试音，**不是语音**，只接独立测试库；`VQ_ONCE=1` 在处理一个任务后退出。`VQ_DEBUG=1` 输出本地 Python 诊断，可能含台词和路径。

### Worker 报「speech synthesis failed」怎么办？

主控只收到这条通用错误，不接收 Python 堆栈、路径或台词。请查看 **Worker 窗口右下角的运行记录**。新版会保留模型名、失败阶段和脱敏原因，例如 `CustomVoice · 合成 2/5：显存不足…`。老版本已丢弃的异常无法从历史任务还原。

- **加载模型**：先点「检查模型」。若文件齐全，按提示检查 CUDA、Python 依赖、系统内存或 Windows 分页文件。`flash-attn` 未安装的提示本身不代表失败，Qwen3 默认使用 SDPA。
- **处理参考音频**：仅 Base，先用清晰、非静音的短 WAV 验证；参考原文可留空。
- **合成 n/m**：先用同一音色试一句短文本；若报告显存不足，释放其他 GPU 任务，必要时降低 `apps\qwen3\config.json` 中的 `segment_chars` 并重启 Worker。

需要进一步诊断时，先停止图形界面的节点，在 PowerShell 设 `$env:VQ_DEBUG = '1'`，按上面的 `worker.ps1` 示例启动命令行节点，再提交一条不含隐私的测试任务。结束后按 Ctrl+C 并执行 `Remove-Item Env:VQ_DEBUG`。不要直接分享完整日志或令牌。

### 推理环境（兼容原声笺目录）

Worker 已内嵌 [两个模型适配器](engines)，不用运行 Python Web 服务。**下载只提供权重及其配套文件，不安装第三方源码、Python 环境或 CUDA 驱动**。只需准备要用的那种模型及对应环境。以下为旧版布局示例，`models` 部分也可独立放置：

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

### 把已生成的作品存为音色

在工作台打开「音色库 → 新增参考音色 → 从生成历史选择」。可按台词、音色或日期搜索，选择后试听，核对自动填入的参考原文（最多 2000 字），填写音色名称并点「保存并选用」。也可以直接点生成历史中的书签加号或试听台的「存为音色」。切换来源或重选会清空上一次的音频和原文；已有音色仍只能编辑名称与原文。

列表使用当前账号面板中的生成历史（最近 250 条任务中已完成且时长为 1–30 秒的作品）。保存时只提交任务 ID 和音色信息，由主控在服务器上读取并校验音频，无需手动下载再上传。更长的作品请先剪成合适的短 WAV，再用「本地上传」。

## 3. 异步 API

在「账号设置 → 个人密钥」生成、轮换或撤销 API Key；也可在主控运行 `docker compose exec server voxquill-server api-key owner`，仅输出一次。把它保存在调用端的 `VQ_API_KEY`，不要把 Worker 令牌发给浏览器或普通用户。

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
- `POST /api/voices` 为 multipart，字段 `name`、`transcript`、`file` 或 `source`（本人已完成任务的 ID，二选一，音频均须符合参考音色限制）。`PATCH /api/voices/{id}` 更新名称与原文。
- 这是异步接口，不兼容旧版同步 `/v1/audio/speech`。运行中任务取消后节点可能要等到下一次心跳才停止。

## 4. 开发与验证

Linux 构建机需要 Go 1.24+、Node 20.19+ 或 22.12+、npm。先生成 `web/dist`，再由 `go:embed` 编入服务端。

```bash
sh scripts/build.sh   # npm ci、vue-tsc、Vite、Linux 双端及 Windows amd64 Worker
sh scripts/test.sh    # Docker 临时 PostgreSQL，go vet、-race、并发领取、租约、账号隔离、目录外 mock Worker 回传
```

`go test ./internal/...` 默认可直接测试 SQLite。非 Docker 运行 `bin/voxquill-server` 时默认数据目录为 `data/`（`VQ_DATA`），回环监听 `127.0.0.1:8090`（`VQ_LISTEN`），可选设置 `VQ_ORIGIN` 和 `DATABASE_URL`。Linux 发布包已内嵌前端。若不使用 GHCR，可在仓库根目录自行构建镜像：

```bash
docker build -t voxquill:local .
VQ_IMAGE=voxquill:local docker compose up -d --wait
```

长期自建请在 `.env` 设 `VQ_IMAGE=voxquill:local`。`scripts/compose-test.sh` 使用隔离项目、临时数据卷验证两种部署。发布标签触发 [GitHub Actions](.github/workflows/release.yml) 构建多架构镜像、Windows Worker、Linux 主控并发布 SHA256 校验文件。

## 运维边界

使用受信任的自有 Worker。各节点令牌独立，但受信任节点仍可领取不同用户的任务。停用账号会撤销其会话、API Key，并取消待处理任务。对外开放前应补充网络侧限流、存储配额和清理策略。数据库和音频卷必须一起备份，做好磁盘容量监控；默认不自动清理历史文件。`docker compose down` 保留数据，**不要加 `-v`**。目前为单主控、单区域存储，不包含自动关机、跨区复制或分段断点续传。
