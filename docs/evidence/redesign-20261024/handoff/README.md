# MyAPI 接手文档

## 零、最新交接状态（优先于下文历史阶段描述）

Codex 发送前低余量切换和 Astra 接收计时见[当前任务清单](../TASKS.md#当前任务清单)。仅 dev，未部署。历史接收合计不能拆分，后续可按同一请求对照 body_reader_ms、body_read_and_store_ms 和 body_storage。

请求取消、选路错误与分段耗时见[当前任务清单](../TASKS.md#当前任务清单)。dev 功能提交 `acde336` 已通过 Actions，未部署。按请求 ID 关联分发器分类、访问日志和管理员记录。未派发时没有上游耗时，仅凭旧记录缺少计时也不能断定未发送。取消只在转发前拦截，不据此回补历史日志、重放或调整旧账。

渠道分配统计、选路原因和续期历史已按[确认的交互线稿和验收记录](../TASKS.md#当前任务清单)接入路由预览、两个管理员日志详情和 Codex 连接历史。复用日志表，无新迁移。dev 功能提交 `4864722` 的 [Actions](https://github.com/ForceMind/MyAPI/actions/runs/52829501151) 12 项成功，10 项按条件跳过。本批到 dev 验收为止，未启用浏览器实测，未部署。旧记录缺少选路依据时显示未记录，后续观察应选取启用新版本后产生的样本。

Codex 账号和会话隔离见[当前任务清单](../TASKS.md#当前任务清单)。新审计字段 `cache_key_scoped` 仅表明 MyAPI 设置了作用于该账号和会话的缓存键，历史 `prefix_injected` 只说明当时有无文字前缀。仅在 dev 验收。

转发复审 R1–R7 见[当前任务清单](../TASKS.md#当前任务清单)。按协议判定完成，原生 Responses 未完成不得按成功结整次，Gemini 生成请求即使释放拒绝预扣也不能重发。仅在 dev 验收，未授权发布或处理历史账。

转发与预扣 01–08 进度见[当前任务清单](../TASKS.md#当前任务清单)。文本请求已派发后即使收到 HTTP 429 也不换号重发，发送前额度耗尽的选择逻辑保持。失败事件的可信计数仅在转换失败的管理员待核对记录中作为证据，不能代替结算。

Chat 转 Responses 流中失败诊断见[当前任务清单](../TASKS.md#当前任务清单)。转换后的失败事件复用安全错误分类，调用记录的待核对条目沿用 upstream_error_code。HTTP 200 只说明响应已开始，错误终帧和未知用量不能当作成功、零消费或自动退款依据。仅 dev，未变更生产及账务。

管理员渠道亲和性见[当前任务清单](../TASKS.md#当前任务清单)。两个日志详情共用模型路由卡片。Codex Chat 转 Responses 和原生 Responses 在上游返回 HTTP 响应后记录实际渠道、会话绑定及前缀注入。相同渠道可能切换账号，已注入也可能零命中。缺失证据不推断，未开启上游诊断，不涉及生产。

上游缓存倍率选价见[当前任务清单](../TASKS.md#当前任务清单)。在上游价格同步页区分缺项、零价与同价。GPT 模型在 models.dev 中优先 OpenAI 同源完整报价，缺项时沿用原选价。不跨来源拼接倍率。未改生产配置。

缓存倍率与结算显示见[当前任务清单](../TASKS.md#当前任务清单)。仅 dev，入口为模型定价预览和调用记录。缓存未单独配置时按输入价计算，不能根据命中率推断折扣。结算展示只投影日志已有状态，不修改结算或历史记录。

管理员模型一致性见[当前任务清单](../TASKS.md#当前任务清单)。在调用记录和请求正文与 SSE 中按模型一致性查询，打开原详情核对请求、实际发送和上游声明。仅比较发送与返回，不证明供应商内部执行模型。旧记录不回填。该批已上线，后续显示修正另行验收。

CPU 准入与断流待核对证据见[当前任务清单](../TASKS.md#当前任务清单)。本批仅 dev。线上日常排查只用既有观测、带索引的主键点查或小范围增量。先检查查询计划，发现历史扫描就停止，避免排查本身影响请求。普通请求日志记录客户端入站内容，Codex 会话隔离前缀在选定账号后写入出站 instructions，无须为验证前缀记录原文。

最新开发见[当前任务清单](../TASKS.md#当前任务清单)。从 `ee58240` 开始修复 Responses 消息标识。对外名称和升级规则见[品牌审计](../../../BRAND_AUDIT.md#内部协议迁移边界)。只在 dev 验收，未部署。旧节点不认识新令牌，禁止把本次 CI 当作混合版本部署验证。

本轮按[当前任务清单](../TASKS.md#当前任务清单)验收额度查询及发送前重选。Codex 两个入口均以发送前确认耗尽为限，覆盖下文历史 429 重试约定。外部响应、超时及断流不换号重发，保留退款与待核对分支。仅 dev，未部署。

2026-12-20 [Codex 会话绑定、503 与缓存读取](../TASKS.md#codex-会话绑定503-与缓存读取2026-12-20)。仅 dev。未显式配置默认时长时，Codex 新会话与单条响应归属各自保留 12 小时，通用亲和仍为 1 小时。会话随绑定刷新，旧响应归属不随其他请求续期。原有容量淘汰、重启和维护重建仍可能清除内存绑定。再次出现选路 503 时按请求关联服务日志中的 `distributor.*` 分类。

2026-12-20 [重复处理收敛](../TASKS.md#重复处理收敛2026-12-20)。本批仅 dev。Key 复制在读取前检查当前登录，旧缓存标识在有覆盖规则时仍可作为中间值。Chat 共享解析结果，续接请求保留归属校验。价格同步复用批量反馈。验收记录见任务清单。

2026-12-19 [Full 会话亲和上线](../TASKS.md#full-会话亲和上线2026-12-19)。生产源码 `050cb463`，新会话模式已开启。检查结果、回退及自然请求复核范围见任务清单。

2026-12-18 [Codex 亲和诊断与界面修复](../TASKS.md#codex-亲和与界面回归2026-12-18) 已在 dev 代码提交 `39e9880` 通过常规、双端与浏览器 Actions。设置 → 模型 → 渠道亲和，可核对 JSON 草稿、模板与缓存计数。旧版本生产日志缺少 Chat 会话关联，不能以同 Key 多渠道认定同一请求重发。dev 新会话模式默认关闭，启用条件、切换与缓存边界见任务清单。

2026-12-18 当时 Full 生产源码为 `07804816`，含价格同步、Key 额度管理及定价页修复。镜像与回退、未决记录的核对范围见 [Full 合并上线](../TASKS.md#full-合并上线2026-12-18)。历史待核对项仍按原流程保留。

2026-12-18 定价同步修复见 [任务清单](../TASKS.md)。模式、表达式共用已有批量设置事务。单项写入也禁止产生新的无表达式阶梯模式。此前恢复已移除指定异常模式，未改价格。

2026-12-18 三条渠道已独立绑定，正常采样。3 号提前恢复额度但仍被迁回时间拦截，d0de955 已通过验收。合并版 ed9694a 已上线 Full，含 API Key 列表复制认证修复。三个账号已迁回，无需重迁。复核时只观察自然转发、续期和正常采样，不主动探测或强刷。未通过独立验收前保留旧服务。进展见 [任务清单](../TASKS.md)，迁回操作和恢复边界见 [第二阶段计划](../PLAN_PHASE2.md)。

### Codex 反向同步

[执行方案](../PLAN_PHASE2.md#codex-反向同步)说明双端配置、合成验证及停止条件。功能默认关闭，已在既有双端生产实例为三个指定账号启用。最新[生产回执](../TASKS.md#双端生产同步更新)记录自然解限后的采样结果及模型转发验证范围，下方为历史版本。

### 定时额度采样

dev 增加排队后的渠道与凭据启用复核，验收范围见[任务清单](../TASKS.md#定时额度采样与渠道启停)。生产仍为下述版本。渠道开关与迁移回执分别生效，启用渠道不会解除旧端转发和刷新保护。

### 2026-12-15 · Full 生产更新完成

在役源码已从 `de1d7169` 更新至 `0c868fc3`。见[生产更新与核账记录](../TASKS.md#full-单实例生产更新--2026-12-15)。后续已授权的空闲单实例更新可按[服务器侧排空流程](../PLAN_PHASE2.md#full-单实例空闲更新--2026-12-15)执行，无需人工操作后台。下文“未切换生产”仅描述演练结束时的状态。

### 2026-12-15 · Full 真实镜像隔离演练

[Actions 49566566368](https://github.com/ForceMind/MyAPI/actions/runs/49566566368/job/152620305360) 已从原镜像 `de1d7169` 切到候选 `0c868fc`，再用旧镜像读取同一合成 SQLite。三条接管保护、私有同步入口、排空和账务证据见[任务清单](../TASKS.md#full-原镜像升级和回退演练仅-actions)。临时草稿、工作流及中转文件已清理。未切换生产。若后续获准部署，先按 OCI、配置及数据现状复核，不以旧容器标签或同名版本认定镜像。

### 2026-12-15 · GitHub 预发布

[beta.79](https://github.com/ForceMind/MyAPI/releases/tag/v0.2.0-beta.79) 标签指向 `0cab7cd`，与下方 `0c868fc` 候选仅差两份记录。四个原生服务程序及三个校验文件已发布，见[发行清单](../../../RELEASE_MANIFEST.md)。本次没有部署，现网状态仍需单独核对。

### 候选验收补充

见[当前任务清单](../TASKS.md#当前任务清单)。`0c868fc` 已通过 [Docker 六项](https://github.com/ForceMind/MyAPI/actions/runs/49495995857) 和[双平台候选打包](https://github.com/ForceMind/MyAPI/actions/runs/49499937353)。从 Key 详情进入 Playground 可验证 Full 两种写入模式，归档身份和到期日见同一清单。`ef8196c` 教程、词表和公开验签向量已通过。保留原有签名与发布门禁，桌面实装、生产均排除。

### 2026-12-14 · 备份复核

从[当前任务清单](../TASKS.md#当前任务清单)追踪停服扫描与 Full 备份选择的首次失败。保留未知时拒绝操作的规则，`269be52` 已在受控描述符复用下复现两类现象，原运行没有足够字段锁定原因。Full、Lite 临时恢复与 Full 原包 API 已通过，`b50b3b4` 已核对同一原包对 `d14371a` 历史基线的隔离切换，未核对现网，未签名或发布。Desktop 两平台打包已在 `6bdc03d` 通过，证据见当前任务清单。按维护者决定暂缓实装，未验证 GUI 和 Windows ACL。

### 2026-12-13 · dev 任务不重放与原生 Chat 断流

从 [当前任务清单](../TASKS.md#当前任务清单) 接手。首批候选由 OpenAI Chat 适配器判定精确终止符和扫描状态，异常中断交回已有派发收尾，公开 API 与 Playground 共用流内错误输出。验收入口为 `controller/stream_terminal_settlement_test.go` 和 `relay/channel/openai`，首轮 `672f45a` 单帧断流回归失败。`fe45103` 已通过完整常规 CI，仅提前写出首个可透传的纯文本帧，控制帧、转换和用量尾帧沿用旧流程。该改动不证明生产延迟收益。旧任务在 `relay/relay_task.go` 区分发送前失败、明确拒绝及结果未知，`controller/relay.go` 对未知结果保留预扣并停止重试。仅保护单次请求，不能替代跨请求幂等。`dac2993` 常规 CI 已通过，包含旧任务回归及三库同账号刷新互斥。`0ba66c3` 浏览器首轮及复验见清单，320px 下模型范围操作底沿 944px 超过导航顶沿 895px，窄屏补底部间距，保留几何断言并核对可点击性。沿用七种语言偏好，按现行简中与英文显示查找元素，凭据和历史模型先通过页面控件展开。常规 CI 通过再以同一提交手动开启 Chromium。`e43637b` 的[隔离凭据单项复验](https://github.com/ForceMind/MyAPI/actions/runs/49234008679/job/151482053430) 成功。两轮五分钟构建等待均超时，获准调整手动浏览器作业时限，常规时限不变。`507a733` 的备份中断、凭据和角色验收已通过。`dd951e8` 已走通额度与路由的短桌面详情。下一步见当前清单，价格来源面板、工作台及个人调用记录各自核对；`0ca6e2e` 常规 CI 已通过，随限定列序修复合验。仅在已确认个人模式的桌面表格将详情放在模型之后，保留“详情无需横向滚动”条件。`554de17` 暴露表格单独请求状态导致的分页回归，改用页面已有的资金模式，独立表格不读取额外接口。保护原检出的分叉和草稿，禁止将历史部署状态当作当前读数。

**2026-12-14 验收**　`c399d6e` 的分页与个人桌面列序、`762763f` 的工作台与 Key 预算入口、`faa5c8a` 的移动预算滚动均已通过。以应用候选 `faa5c8a` 和[当前清单](../TASKS.md#当前任务清单)中的三份 CI 为准。Full 与 Lite 已在临时 Docker 环境验证备份恢复，Desktop 两平台已验证原生后端。备份观测和清理计划各有首次失败，单项复验通过，具体原因未证实。保留拒绝策略，若再现先核对安全错误码和受保护的归档。现阶段未部署，后续真实流量、安装、GUI、签名与发布须按各自授权接手。

### 2026-12-09 · Codex Chat 选路回归

现网 beta.79 Full 源码为 `d14371a3`。两条 `default / gpt-6.2-sol` 的 `503 model_not_found` 已对齐现网日志，发生在转发前，未发现扣费。渠道仍启用并有剩余额度。现有日志没有保存逐次 SQLite 原始错误。

开发候选仅恢复共享额度资格事务的主写连接。该事务需要锁定账号门禁并可能更新共享额度投影。普通快照与身份检查继续走 SQLite 只读池。用既有 CI 的 Codex Chat 作业验证文件型 SQLite 和假上游，覆盖旧调用被只读池拒绝、连续两轮成功且分别结算一次，以及未获分额的请求不转发、不记账。以候选提交的 Actions 结果为准。

现网导出 socket 仍关闭。发布前以候选完整提交在 Actions 打包 Full，再用同一原包按 containerd + SQLite 模式演练。核对镜像身份、停服后数据库完整性、外键、独立备份和最新账务，等待维护者确认后再切换。

### 2026-12-07 账务收尾

现网运行 beta.79 Full，应用源码为 `5b0b9e34`。带 Chat 转发前分段计时的 `048b6018` 上次切换在排空阶段中止。账务收尾以提交区分开发候选，验收入口为同提交完整 CI 的三库用量核对作业。

本批给新接纳的旧版计费请求标记恢复资格。后台只用已生效的结算事实关闭匹配预扣。有已保存的完整用量时，通过同一计费事件补一次消费明细。未知用量沿用待核对记录。历史请求 `9a0e90a4f1eb` 的扣款已生效，历史账务修复需单独核对。

后续先处理升级排空和上线分段计时，再补渠道首次分配、会话复用和显式指定的统计。后台收尾的验收包括重复执行、并发写入去重、异常金额停止和历史记录隔离。

### 现网基线

2026-12-03（PST）上线 `0.2.0-beta.78 Full`。应用源码 `a7691b76fe9cb9fc3baaf66cd5b81dc69a479b86`，源码树 `bbde877bd58afb50eb628e382acd2748a0c82e41`。生产 containerd 运行 OCI 为 `sha256:434fa4555dbd6303b8c4e77680c8056d3b36642bd8f4e1c29c875f922128aff9`。两条公网入口的 `/api/status` 均回读到 HTTP 200 和 beta.78 Full。

- Full 原包通过 20 项 API 检查，并在 containerd overlayfs + SQLite WAL 演练镜像身份、外键、完整性、停服备份及最新账务。[应用 CI](https://github.com/ForceMind/MyAPI/actions/runs/47265214110) · [原包](https://github.com/ForceMind/MyAPI/actions/runs/47280412401/artifacts/15815840612) · [API 报告](https://github.com/ForceMind/MyAPI/actions/runs/47280412401/artifacts/15816091176) · [切换演练](https://github.com/ForceMind/MyAPI/actions/runs/47280412401/artifacts/15814962946) · [切换提交 CI](https://github.com/ForceMind/MyAPI/actions/runs/47280412314)
- 生产旧实例正常退出，61.644 秒后新版健康。原库和独立备份完整性检查通过，外键违规 0。在线预检后新增 2 条消费全部保留，回读重复扣费为 0。原配置、开关、角色和访问策略已核对。
- 宿主机采样器已单独接入并验证读取，同时以隔离的合成 503 验证过载留存。22:48 至 23:16（PST）的首次只读核查中，两份 beta.78 容器日志未轮转，未发现 CPU 过载或模型请求，SQLite 未新增请求日志。10 分钟平均 CPU 最高 17.52%，这个粒度无法定位秒级尖峰。自然流量的 CPU 归因及超时关联仍缺证据。

### 当前开发候选

2026-12-05 的 `0.2.0-beta.79` Codex Chat 修复按两批推进。429 换账号后重建自动会话身份已通过完整 CI。独立的账号亲和开关默认关闭，第二批 `f1113076` 已通过完整 CI。真实供应商缓存命中率仍需自然流量证据。 [修复验收](../TASKS.md#beta79-codex-chat-修复) · [实施边界](../PLAN_PHASE2.md#codex-chat-会话修复) · [修复前证据](../TASKS.md#codex-chat-双假账号验证)

生产 Full 应用源码为 `a7691b76fe9cb9fc3baaf66cd5b81dc69a479b86`，树为 `bbde877bd58afb50eb628e382acd2748a0c82e41`。三版本资格以 `2faf09c13c5774787a34c9b5fcb05def998d219b` 运行，相较应用源码只增加 beta.78 Full 切换工作流及其演练脚本。两次构建产生的制品分别登记。 Full、Lite 和 macOS ARM64、Windows x64 Desktop 原生后端资格均通过。详见[构建身份和验收证据](../TASKS.md#beta78-三版本非浏览器验收)。

接手续读[当前执行方案](../PLAN_PHASE2.md#当前执行方案)和[当前任务清单](../TASKS.md#当前任务清单)。浏览器、Desktop 实际安装与 GUI、Windows ACL、正式签名，以及自然流量的过载与首响关联仍分项验收。

2026-12-04 的 Chromium 首轮和凭据复验未通过。取证已区分制品等待、已变化的入口和待查的页面行为。先读[beta.78 核心流程浏览器验收](../TASKS.md#beta78-核心流程浏览器验收)中的各脚本失败位置和报告，再按同一已确认交互修正测试范围。生产基线仍沿用上方部署证据。

### 历史现网基线 · beta.72

2026-12-02（洛杉矶），服务器任务「查看状态并更新部署版本」已回读 beta.72 Full。应用源码 `a856f3c186e90890f2d153aa5a7baf374c1393c8`，源码树 `2ed1d1d9dc70b3a78a54645d1311df0c6236ceec`。实际运行 OCI 为 `sha256:6d3ba7516579cbc1b51a316366a7dcf949f8281c657d5eef16244643ee7aa3a4`，与原包在 containerd 装载、重导出的结果一致。

- **构建与演练**　Full + SQLite 验收 20/20。演练提交 `4dec5e44` 复用同一原包，演练和完整 CI 均通过。完整 CI 有 12 项成功、10 项跳过。[应用 CI](https://github.com/ForceMind/MyAPI/actions/runs/47027212474) · [Full 原包](https://github.com/ForceMind/MyAPI/actions/runs/47035748789/artifacts/15685643184) · [打包与 API 验收](https://github.com/ForceMind/MyAPI/actions/runs/47035748789) · [切换演练](https://github.com/ForceMind/MyAPI/actions/runs/47037700852) · [完整 CI](https://github.com/ForceMind/MyAPI/actions/runs/47037700908)
- **生产回执**　旧实例正常退出，59.6 秒后新版健康。本机和两个既有公网入口的 `/api/status` 均返回 200。原 SQLite 和独立备份的完整性检查通过，外键违规 0，15 张账务与配置表摘要一致。在线预检后新增的 3 条消费均纳入备份，核验窗口内未见重复扣费。配置、开关及原数据卷已核对。逐项记录见服务器任务的 `cutover-readback.json`。
- **产品入口**　性能页的实时监控、过载保护、缓存与维护已随 Full 上线。手动开始采样，切出实时监控时停采并保留快照。整台宿主机的监控接入仍单列。[已确认的设计](../ui-design-v2/mockups/3-flow/live-monitor-v2.md)

接手先读[当前执行方案](../PLAN_PHASE2.md#当前执行方案)和[当前任务清单](../TASKS.md#当前任务清单)。beta.73 开发候选已统一 Full、Lite 和 Desktop 内置 Lite 的中英文入口。验收入口为本提交的前端 Actions 作业及完整 CI。语言检测、账号偏好、双菜单与日期数字格式回归在 `web/src/i18n/__tests__/`。beta.74 开发候选记录了连接、额度、Key 与请求详情的版本和权限证据，并补了权重与优先级加减按钮的中文无障碍名称。详见[第二批核对记录](../PLAN_PHASE2.md#第二批核对记录)。连接、Key 与请求的浏览器夹具已对齐旧语言回退，真实浏览器尚待验收。首响计时和读数方法见下方当前开发候选。原八批沿用已有验收。

beta.74 已在同一源码完成 Full / Lite 的 Docker + SQLite 验收，以及 macOS ARM64 / Windows x64 的 Desktop 原生后端资格。四份摘要、权限和账务验证范围见 [beta.74 三版本独立验收](../TASKS.md#beta74-三版本独立验收)。[最终 CI](https://github.com/ForceMind/MyAPI/actions/runs/47099351454/attempts/2)

beta.75 仅增加概览页停用连接提醒的关闭入口。它是浏览器内的显示偏好，保留渠道状态和待核对请求权限。核对范围见[任务清单](../TASKS.md#beta75-概览页的停用连接提醒)。

### 历史开发候选 · beta.77

beta.77 源码 `68923daa` 已通过完整 CI，以及同源码的 Full、Lite Docker + SQLite 和 macOS、Windows Desktop 原生后端资格。镜像 ID、二进制 SHA-256、权限、写入回读和账务结果见 [beta.77 三版本非浏览器验收](../TASKS.md#beta77-三版本非浏览器验收)。beta.76 的 Chat 流式首响计时随候选保留，默认关闭。同请求 ID 的假上游验证及 DSH 离线读数方法见[首响计时](../PLAN_PHASE2.md#beta76--chat-流式首响计时)。

接续点为维护者确认更新范围。现网事实沿用上方部署回执。部署前核对原包身份、实际存储模式、SQLite 完整性、外键、备份及最新账务。浏览器、Desktop 实际安装和正式签名各自留证。

### 2026-12-02 · beta.71 Full 合并更新

应用源码 f66cb4604eb0ff0dc8641e47f63ac197bd0e611d，树 2448b9275bd7adfc5d6f74ddea21168c7e3640a9。包含监控中文格式、渠道额度误报与重置倒计时、渠道文案补齐。候选与现网均显示 beta.71，必须核对源码、树和原包的运行 OCI。现网起点为 acf5f1af 的 Full 原包。保持同一 SQLite/WAL、配置和开关，排空旧写入后验证完整性、外键、账务和独立备份。切换失败保留现网数据和停止点，禁止回灌旧快照或调用模型重放。

[源码 CI](https://github.com/ForceMind/MyAPI/actions/runs/46853300784) · [Full 打包与 API 验收](https://github.com/ForceMind/MyAPI/actions/runs/46870245750) · [Full 原包](https://github.com/ForceMind/MyAPI/actions/runs/46870245750/artifacts/15597854248) · [同存储演练](https://github.com/ForceMind/MyAPI/actions/workflows/beta71-full-cutover.yml)。演练和生产结果分别以对应回执为准。

### 2026-12-01 · beta.71 Full 更新交接

候选源码为 `acf5f1af028e060b211a70249ca71450f1ff8524`。以现网 beta.69 Full `8128753419e9d482c8bfd17a77b52755b57ef26c` 为演练起点。候选原包先通过 Full + SQLite 临时验收，再在 containerd 演练中核对镜像身份、配置和账务。生产按同一原包及演练报告核验后切换。

[源码 CI](https://github.com/ForceMind/MyAPI/actions/runs/46657435081) · [打包验收](https://github.com/ForceMind/MyAPI/actions/runs/46665849350) · [候选 Full 原包](https://github.com/ForceMind/MyAPI/actions/runs/46665849350/artifacts/15496583142) · [升级演练](https://github.com/ForceMind/MyAPI/actions/workflows/beta71-full-cutover.yml)

### 2026-12-01 · API Key 编辑内可直接进入模型范围

在「更新 API 密钥 → 高级设置」点「编辑模型范围」。有未保存的改动时，选择「保存并继续」或「继续编辑」。从模型选择窗口退出后返回同一个 Key，重新读取已保存的详情。模型范围继续走现有专用接口，沿用权限、版本校验、禁止全部模型二次确认和保存后回读。

beta.71 的验证以对应提交的 Actions 为准。beta.70 Full 原包与演练仍以 [监控候选交接](../ui-design-v2/mockups/3-flow/live-monitor.md#beta70-full-候选) 为准。

### 2026-11-29 · beta.69 Full 同存储模式升级演练通过

应用改动定稿于 `72477e1164a90f5443c17707a94180c830d89f3f`，Full 原包由 `93e3ee1f1f04e97ca05eea956a9eef2273c07985` 构建，两提交仅相差交接文档。复用 [Actions 原包 15266091479](https://github.com/ForceMind/MyAPI/actions/runs/46150815366/artifacts/15266091479)，原包到期时间为 2026-12-05 13:44:50 UTC。切换候选身份以演练报告为准：

| 核验项 | SHA-256 |
| --- | --- |
| ZIP | `241602f09f5a30f3314b130b57c1aa0a2dc2a025cd083a22f9b05c5cde2b2c9a` |
| 包内清单 | `7d62a1bd3e6fbb5524d46b25abdb4eec26cd3016d343c2c46f4bb0fa3dcf377c` |
| TAR | `39e8a47ff7fe8a21a6c868cab34e53d88e9080464a481877f4907925c675df89` |
| Buildx OCI 清单 | `149a58336332ab9d08f443d90526bdec25c63617869f5340368fc3afe5cc34a5` |
| TAR OCI 清单 / containerd 加载后的镜像 ID | `6b58ae7336c2d64edb02de1a54a069513b142b89eb6db932a55f452d3a74c613` |
| 镜像配置 | `51bba586c98a33eeac4e90a1bf826b0c1a4b2df6f8236b4e248f0b11db826b5d` |

[升级演练](https://github.com/ForceMind/MyAPI/actions/runs/46285814061)在 Docker 29.4.2 的 `overlayfs / io.containerd.snapshotter.v1`、cgroup v2 上核对两个原包和各自的五层。beta.67 停止后校验原库并读回独立备份，再在同一卷启动 beta.69。5 条配置全量一致，预检后新增的 29 单位合成账务在原库、停服备份和新版库中各出现一次。最终 2 条、合计 46 单位。验证了 WAL 中未写回主文件的记录可备份。锁冲突、完整性、外键和账务不符均阻止候选启动。合成停服到健康为 1.305 秒，实际生产窗口需现场评估。常规 CI 12 项通过，10 项按条件跳过。[JSON 报告](https://github.com/ForceMind/MyAPI/actions/runs/46285814061/artifacts/15319712545) · [完整 CI](https://github.com/ForceMind/MyAPI/actions/runs/46285814152)

生产待维护者明确确认。先以只读方式重新核实现网版本、存储模式、数据卷、现有配置和开关，并核对原包、已加载镜像和未启动候选的身份。排空并确认旧服务退出和无其他写入者后，用最新 SQLite 做完整性、外键、账务和独立备份核对。全部通过才用原配置与原数据卷启动，回读健康、版本和切换基线账务。任一门禁失败即停止。保留原容器、镜像和备份。出现新写入或状态不明时冻结自动回切，禁止旧快照回灌或重放请求。演练未触及生产，全程未运行浏览器或调用真实模型。

### 2026-11-27 · beta.69 源码验收收口（SSE 错误帧、SQLite 并发锁与只读诊断 API）

`0.2.0-beta.69` 应用源码定稿为 `72477e1164a90f5443c17707a94180c830d89f3f`（五处版本文件 `VERSION`、`package.json`、`docker-compose.yml`、`deploy/docker-compose.yml`、`deploy/.env.example` 均为 `0.2.0-beta.69`），包含三项已分别通过完整非浏览器 CI 的后端改动：

1. **Chat Completions SSE 终止错误帧与原始客户端取消判定**（`4e80473fb1b41ba12cf6c5159f95bc68d4002f98` · [完整 CI 45949872765](https://github.com/ForceMind/MyAPI/actions/runs/45949872765) · [cache-compat 45949872816](https://github.com/ForceMind/MyAPI/actions/runs/45949872816)）：在 `service.BeginRelayFailover` 前捕获原始客户端 context，修正内部超时误判为客户端断开的问题；假 Codex 上游 10/10 回归与原 Failover 回归全通过。
2. **SQLite `SQLITE_BUSY` 并发锁修复**（`f60360b807447658e34a7db5f2a2e15acc9c66d6` · [完整 CI 46037542641](https://github.com/ForceMind/MyAPI/actions/runs/46037542641)）：在 `model/main.go` 打开 `glebarez/sqlite` 时将 `_busy_timeout` 规范化为驱动生效的 `_pragma=busy_timeout(30000)` 并对非内存/非只读文件库启用 `_pragma=journal_mode(WAL)`（保留默认 `synchronous=FULL` 与外部 `SQLITE_PATH` 合同），SQLite 未显式配置连接池时默认收敛为单连接（`1`/`1`）。
3. **ManagementKey 第 1 阶段只读脱敏诊断 API**（`72477e1164a90f5443c17707a94180c830d89f3f` · [完整 CI 46096853924](https://github.com/ForceMind/MyAPI/actions/runs/46096853924)）：复用现有受限管理密钥体系，扩展 `GET /api/log/` 白名单 `diagnostics` 投影、`GET /api/channel/` 与 `GET /api/channel/:id` 的 `status_time`/`channel_info` 投影，新增只读 `GET /api/channel/quota/events`；继续严格隔离原始密钥、请求正文与错误原文。

上述三轮完整 CI 均为 Attempt 1 `success`（12 执行通过 / 10 可选跳过，0 失败 / 0 `DATA RACE`，浏览器未运行）。本交接提交仅更新文档，镜像与部署源码绑定 `72477e1164a90f5443c17707a94180c830d89f3f`；尚未打包 `beta.69` Docker 归档、未合入 `main`、未发布或动生产。[任务清单](../TASKS.md#2026-11-27--beta69-源码验收收口)

### 2026-11-25 · Chat Completions 流中错误帧

beta.69 源码候选修正公用 Chat Completions 流已提交时的错误格式。采用已提交 SSE 的终止错误帧，首帧前保留 HTTP 状态，取消不再写入。通过现有 Responses→Chat Actions 假上游回归及完整 CI 核验。该改动修复错误呈现，现网两条远端取消的触发方仍待客户端和边缘记录核对。[任务清单](../TASKS.md#2026-11-25--chat-completions-流中错误帧)

### 2026-11-25 · C1 动态文案核对

beta.68 基线的七语清单在同提交完整 CI 13 个作业通过、9 个跳过。动态引用按基线逐条入档，共 389 条。核心范围 171 条，其中 154 条固定来源字典可查、5 个调用定位到缺词条、12 条含运行时输入。下一轮从渠道测试端点下拉、Codex 新增渠道凭据提示及余额查询路由校验补译继续。外围尚有 152 条需穷举来源。报告及分类口径见 [任务清单](../TASKS.md#2026-11-25--c1-动态文案引用核对)。[beta.68 完整 CI](https://github.com/ForceMind/MyAPI/actions/runs/45743626643)

### 2026-11-25 · beta.67 Full 已上线，继续 C1

服务器已按停服后核验 SQLite 的顺序部署 beta.67 Full。回读为健康、HTTP 200，121 条预检后新增消费记录保留。应用源码为 `ed419430`，`6d96ec36` 为演练和交接提交。[切换演练](https://github.com/ForceMind/MyAPI/actions/runs/45671710078)

本轮续项 C1 使用 beta.68 源码候选补齐渠道和连接重置状态的五种语言。余项集中在任务清单，包含动态引用核对、母语审读及新候选的 C2、C3。正式签名发行、Desktop 实际安装及浏览器验证各需进一步取证。[任务清单与边界](../TASKS.md)

### 2026-11-25 · beta.67 Full 的 SQLite 切换演练

服务器上 beta.67 候选在旧容器退出前的第二次在线 SQLite 完整性检查遇到锁冲突而停止，候选从未启动。故障期没有持锁进程或事务的记录。只读回查时 beta.66 仍健康、HTTP 200。

本批批准在 GitHub Actions 使用 beta.67 Full 原包（打包运行 45610270551，构件 15018789555），在原有 OCI 和 containerd 验证后用 beta.66 Full 初始化合成 SQLite 数据。首次在线检查保留。旧服务退出后、候选启动前，检查最新原库完整性、外键、账务和备份。锁冲突、完整性失败、外键失败和账务不符用独立合成副本验证候选没有启动。成功场景核对首次在线预检后新增的一笔消费，在最终基线、备份和启用后的原库各出现一次。运行结果以 GitHub Actions 作业摘要和对应提交的完整 CI 为准。

[演练脚本](../../../../tools/operations/rehearse_beta67_sqlite_cutover.py)仅供 CI 合成演练。生产调整与重新部署仍待维护者单独确认。


**2026-11-09最新应用beta.56 / 84c76ee9已通过非浏览器CI，未部署或视觉验收。** [完整CI42513976744](https://github.com/ForceMind/MyAPI/actions/runs/42513976744)12成功/9可选skip，20141行全日志/12 checkout/全部步骤已核；前端421文件3452测试，受影响drawer 5例、model-source 8例及原Root/独立relaykit/386/三库/race/分发过，原断言未改。附带两静态网站430/381行全日志同SHA通过，无浏览器。局部抽屉改三组双列顶部对齐/FormItem内容排列，正常控件与Switch/模型子操作/帮助的视觉和热区作用域分开；字段/权限/确认/草稿/保存防重/返回焦点/ARIA及通用控件保持。尺寸与不重叠仅源码推导，浏览器/线上实际几何未验，不能宣称视觉对齐已验收。本轮只更新源码，未新打镜像/Desktop包、生产/真实模型/发布/main，本机无依赖/项目测试构建或产物下载。旧beta.55包仍属202d01c9，不含本修复；后继仅四份文档，修复应用源仍84c76ee9，接手读文档提交自己的CI。当前服务器仅有11月7日beta.36记录，今天实际版本未查询。详细范围/证据集中TASKS，下文候选为历史。

**2026-11-09渠道编辑局部对齐已获批准，beta.56已源审待自身CI。** 服务器任务最近记录为11月7日beta.36/f46f19c7，今天线上未复现；核心编辑器/Form/高级区外壳与当前无差异。沿connection-edit既有线稿，只改抽屉一文件：三组grid顶部对齐/FormItem内容顶部排列，正常控件与Switch/模型复制删除/帮助尺寸分开、预留热区，长说明错误自然增长，不新增截断。主审与独立限定复核无确定阻塞；不把代码尺寸推导当实际触控/像素验收。五版本与两交接合8文件，字段/业务/权限/ARIA/确认/草稿/保存防重/返回焦点/通用控件/断言保持。须Actions完整types/lint/原drawer回归/全量测试/build过才验收；浏览器未授权不跑，不本机依赖/测试构建/产物下载，不生产/真实模型/发布/main。旧beta.55包仍绑定202d01c9不重标。范围与后继证据集中TASKS，以下已验批次不重做。

**2026-11-09本轮两项已验收，产品安装接线仍未授权。** A6 7f79a1cf / [CI42502209064](https://github.com/ForceMind/MyAPI/actions/runs/42502209064)13成功/7可选skip、21459行全日志/13 checkout已核，获准10文件1665行已删，活跃方向/分页、依赖/锁/locale/权限/断言保留。T1最终44ccb88c / [完整CI42506496493](https://github.com/ForceMind/MyAPI/actions/runs/42506496493)13成功/8可选skip、20758行全日志/13 checkout/全部步骤已核；前端421文件3452测试与全部原门禁过。专项490行、10合同/0skip、7次实际cosign：2真接受/5精确安全拒绝，原文摘要绑定/篡改不同、历史证书可信时间与输入/工具保全均过；MyAPI制品信任及安装接线恒false，公开向量不当MyAPI受信发行证据。[safe报告13628066038](https://github.com/ForceMind/MyAPI/actions/runs/42506496493/artifacts/13628066038)摘要/期限、原始pin、两轮红证均集中TASKS，未下载。本轮无产品下载/安装/签名/Secret/tlog写入、浏览器/生产/真实模型/发布/main，本机未安装依赖、执行项目测试构建或下载产物。应用beta.55与现有候选构件仍绑定202d01c9；后继仅三份交接说明，读取其自身CI，不重标构件。原生安装与最终统一质量仍为后续计划，本轮不新开BUG专项；下文候选/待准为历史。

**T1第二轮已获真实密码学证据，尚未验收。** 80b0f440 / CI42505420014已取证并正常取消：6成功/1失败/6取消/8可选skip，11365行全日志/13 checkout已核；10合同全过、固定输入下载校验过。实际3次cosign：两正例真exit0、篡改原文真exit1 signature，后四未跑；工具/输入保全true，MyAPI信任/安装接线仍false。官方原始字节路线先验签再比摘要，主会话已亲读源码；后继固定单一signature拒绝，新增基准SHA256等于bundle digest、篡改SHA256不同两个必须为真的绑定标记，保原始字节真验签与所有其它门禁，不放宽为任意非0。详细红证/源码链接见TASKS，后继自身完整CI与七场景仍待验。A6已验收状态不变。

**T1首轮红证已取，后继仅修本工具的时间分类边界。** d7cb50b9 / [CI42504894358](https://github.com/ForceMind/MyAPI/actions/runs/42504894358)终态cancelled：8成功/2失败/3取消/8可选skip，11361行全实际日志/13 checkout已核；专项10合同9过1失败，分发同一失败。超时正则误匹配time outside证书有效期短语，下载与真实验签尚未执行。后继只补词边界，原断言、精确安全类别、产品未接线和2接受/5拒绝目标不变；尚待自身完整CI与实际crypto。A6仍已按7f79a1cf全绿验收，下段T1候选不是完成声明。

**2026-11-09 A6已验收，T1仅只读前置候选。** 7f79a1cf / [CI42502209064](https://github.com/ForceMind/MyAPI/actions/runs/42502209064)13执行成功/7可选skip，21459行全日志、13 checkout/全部步骤已核；前端421文件3452测试及原Root/独立relaykit/386/三库/race等过。获准10个ui文件已删1665行，当前方向管理/分页、依赖/锁/locale/权限/断言保持；清单1356行、Knip两模式exit0，实际files/exports/types分别4/372/174与5/417/176，10路径不在记录，不扩大删其它候选。用户本轮也明确批准T1仅验签前置：固定官方校验器/root/公开向量只在Actions获取，预期2接受/5按类安全拒绝，独立工具/CI默认关闭manual-dev，safe报告不输出原文且MyAPI制品信任/安装接线恒false。只读审阅/语法轻查不算真实验签，尚须自身完整CI与专项。产品下载/安装、签名/Secret、生产/真实模型/浏览器仍不授权；不新开BUG专项。详细pin、范围与门禁见TASKS。应用仍beta.55，旧候选构件仍绑定202d01c9，不重标为源码清理或工具提交；下文待准/候选按历史时点理解。

**2026-11-09两项已获明确授权，当前先验A6清理。** 维护者批准T1仅只读验签前置及清单10个旧UI文件删除；不接产品下载/安装，不新增签名或Secret，全部构建测试仅Actions，不浏览器/生产/真实模型/本机依赖或产物下载。A6候选仅删除ui/下aspect-ratio、button-group、carousel、context-menu、direction、item、menubar、navigation-menu、pagination、resizable十个tsx及两份现有交接；1665行，删除前SHA均匹配旧CSV，当前无已识别消费，活跃方向管理和分页保留。依赖/锁/locale/权限/断言未改，145未知项不动。须自身完整CI和cleanup inventory通过才验收，T1独立WIP不混入。内部清理仍beta.55，应用与既有候选构件继续绑定202d01c9；上一交接90d6d921 / CI42494134078已完整12成功/8可选skip、20083行日志核证。下文待准描述为历史，本轮产品安装接线仍未授权。

**最新已验应用为beta.55 / `202d01c9cfc6f0b4045955ad726879114f3677bf`，完整计划尚未结束。** [完整CI42487543625](https://github.com/ForceMind/MyAPI/actions/runs/42487543625) attempt1 success，14执行成功/6可选skip，21202行全实际日志、14 checkout/全部步骤已核；前端421文件3452测试、Root/独立relaykit/386/三库/race/分发等过。清单359行/8合同：七语7890键、缺键/extra/占位符/词法缺键0，动态未知388、母语未验；教程754行/24原命令及后置检查全过。Go/模块自4a9d4b6d未变，原金额三库证据不重标源码。

**同SHA三版本候选构件已在Actions打包验证，未下载到本机。** [Docker42489190681](https://github.com/ForceMind/MyAPI/actions/runs/42489190681)5作业成功/6867行，Full/Lite各19项、LAN安装器8项、历史handoff8项过；保护性拒绝有结算历史的旧库不等于任意旧版可平滑升级。Full包[13620611900](https://github.com/ForceMind/MyAPI/actions/runs/42489190681/artifacts/13620611900)、Lite包[13620651963](https://github.com/ForceMind/MyAPI/actions/runs/42489190681/artifacts/13620651963)，实际image ID、GitHub归档摘要、大小及UTC期限集中[TASKS](../TASKS.md)，不得用安装器另建的f434镜像代替Lite交付包。[Mac42489194257](https://github.com/ForceMind/MyAPI/actions/runs/42489194257)1993行、[Windows42489929687](https://github.com/ForceMind/MyAPI/actions/runs/42489929687)1975行，各151合同，均1构建成功/1发布skip，按Mac→Win顺序；实际checkout/VITE_BUILD_ID完整匹配202d、beta.55及arm64/x64目标已核。Mac包[13620767707](https://github.com/ForceMind/MyAPI/actions/runs/42489194257/artifacts/13620767707)、Win包[13621485445](https://github.com/ForceMind/MyAPI/actions/runs/42489929687/artifacts/13621485445)没有独立source manifest，安装/GUI/开发者签名公证未验，不是受信任正式发行。Native Go/HTTPS限定资格仍绑定e06c252a，Win优雅flush、两版账务和真正外部视点仍未验。

**下一步不能越过待准项。** A6的10个UI整文件删除、B3/T1执行接线仍未获具体授权；原生实际安装/升级/回退/卸载尚缺。不新开BUG专项，C2统一质量审查留在版本功能之后。当前仅更新既有说明，应用与构件仍绑定202d；接手须读文档提交自己的CI，不拿文档SHA当镜像/安装包来源。Root Docker Full/Lite备份、B6评估、A2–A5按原证据保留，不因旧数量重做删除或新架构。浏览器未验证；未生产、真实供应商请求、main/发布/tag或默认开关改动。下文“候选”和“旧包beta.40”按历史时点理解，最新构件以上述beta.55为准。


**beta.55补译仅源码候选；B5 e06c252a / [CI42485203085](https://github.com/ForceMind/MyAPI/actions/runs/42485203085)已验收。** B5 attempt1 success、14执行成功/7可选skip，24000行全实际日志、14 checkout/全部步骤已核；前端421文件3452测试及原Root/独立relaykit/386/三库/race/分发过。Mac1947/Win1949行各155合同，原9+新增8检查及实际proxy/backend各4次、自有清理均通过；Windows flush/两版账务/GUI及真实外部视点仍未验。报告摘要/期限与严格范围集中TASKS，未下载。当前C1候选396已有键、1827处值，16文件、无键增删或变量漂移；规定writer已删除，两项旧词保留待判断，尚须自身完整CI/清单/24教程，不借B5绿灯。T1接线/10整文件删除待准、完整三版本Goal保持，不新开BUG专项；浏览器/母语未验。下文候选为各自历史时点。


**B5真实Go/HTTPS联动资格仅源码候选，应用仍beta.54。** 只扩原helper/NativeHost/workflow三工具及四已有说明；原9项保持，新增8项和实际proxy/backend各4次，测试内受控DNS/CA/loopback、真实Go状态转发、精确取消/旧记录失效、独立清理；不改产品或字典，不重升版本。主审/只读复核和语法轻查已过，须自身完整CI+Mac→Win实际资格，不能借上游绿灯。beta.54 C1自身结果见紧邻下段；T1接线/旧文件删除边界与完整Goal保持。


**beta.54 C1已验收：0d170518 / [完整CI42482319377](https://github.com/ForceMind/MyAPI/actions/runs/42482319377)。** attempt1 success，14执行成功/6可选skip，21072行全实际日志、14 checkout/全部步骤已核，无失败/race标记；前端421文件3452测试、Root/独立relaykit/386/三库/race/分发等通过。清单367行/8合同，7890键、缺键/extra/占位符/词法缺键0、动态未知388，母语未验；教程750行、24命令与后置检查及Full/Lite beta.54启停/status/清理通过。安全报告身份/摘要/期限集中TASKS，未下载。beta.53 / 7b781ac8的限定Native两平台资格仍按原SHA，不把本批skip当重验。上段B5工具候选须自身完整CI与两平台真实联动，浏览器/GUI/外部视点/账务仍未验。后继C1机器稿仅临时文件，尚未应用；T1接线/10整文件删除仍待准，不新开BUG专项，完整Goal保持。下文“候选”为历史时点。

**当前新候选是beta.53公网入口分层检查，尚待自身Actions，不是已验收。** 复用既有效果图，只细化desktop-tray原单视图及两SVG；原四步保留，已保存入口下默认折叠，明确点击后固定无凭据公共状态检查，可取消，DNS/地址、TLS、响应分别有来源/时间/未知。Main/专用IPC严格绑定origin/revision/checkId/服务身份，旧结果失效，不占服务操作锁、保stop/quit确认与全部草稿/焦点。新安全模块/真实Main-IPC-renderer合同、owned TLS/代理正控、33条原生中英文案/229键与资源白名单已写，仅源审/语法轻查，新增测试和Native两平台均待自身SHA验证。Web字典未动，C1主审188键仍机器稿未应用；T1与10整文件删除待准、完整Goal保持。

**Windows URI兼容与限定Native资格已验收：4a9d4b6d / [完整CI42476571858](https://github.com/ForceMind/MyAPI/actions/runs/42476571858)。** attempt1 success，14执行成功/7可选skip，23056行全实际日志、14 checkout/全部步骤、失败/race0已核；前端421文件3452测试及Root/独立relaykit/386/三库/race/分发等过。相同四叶Win从c820全部连接红到4a9四绿，Mac/Linux也全绿；Mac1599/Win1651行与各9check真实Go配置/secret/owned lifecycle/cleanup回执已核。Windows graceful flush与两版accounting/GUI仍false，不扩大范围。原writer真实三库2291行通过；原金额[CI42476575996](https://github.com/ForceMind/MyAPI/actions/runs/42476575996)1420行、Go exit0、三库12PASS/0skip/0fail及源码身份已核。报告digest/期限和全部红绿集中TASKS，未下载。自动42476570056只有31行可用取消日志，11无steps job日志404，不造测试。以下旧候选/失败按原时点理解，不覆盖最新状态。

**Windows只读URI已获四叶真红；当前6行兼容候选待自身绿。** `c820f60f` / [CI42475202656](https://github.com/ForceMind/MyAPI/actions/runs/42475202656)终态cancelled，11成功/1失败/2取消/7跳过，16153行全实际日志/14 checkout已核；Linux/Mac四叶实际PASS，Mac Native9过，Win job128716848932完整488行四叶在独立建库完成后的reader.Conn全报SQLite out of memory (1)，非编译/夹具红。后继仅共享sqliteReadOnlyURI对Windows绝对ASCII盘符做ToSlash+/，保mode=ro/immutable/调用者/所有门禁测试与其它路径；未验最终效果，不称已修。ci.yml补原writer三库接线，复用原R4金额三库工作流须Go exit0和12叶全PASS；四叶/Native9/原三库及完整CI都须同SHA过。不改版本仍beta52资格迭代，不发布/生产/浏览器/本机构建。公网产品/C1稿WIP排除；B4有效绿灯34b47daf及T1授权边界保持。自动42475200431的186行可用取消日志已读，6无steps job日志404保持未知。

**Windows精确问题码已取证；当前仅新增四叶只读合同，不修产品。** `322697d1` / [CI42474117810](https://github.com/ForceMind/MyAPI/actions/runs/42474117810)终态cancelled，10成功/1失败/3取消/7跳过，15752行全实际日志/14 checkout已核。Win job128711821941完整1637行：NATIVE_HOST_LITE_UNVERIFIABLE_DATABASE_UNAVAILABLE，phase restart二代exit1，原因尚不能分到URI/WAL；Mac成功。后继5文件只新model/sqlite_readonly_uri_test.go、2workflow及2交接：原生独立DELETE小库、普通/中文空格#%路径×两immutable值，验实际共享URI精确读取、SQLITE_READONLY拒写、全目录字节/模式/类型不变。生产代码/门禁不动，Linux/Mac/Win同入口，真实红绿待GHA；不能把编译失败当URI红，不强开immutable/切Full/删WAL/跳过。自动42474115399全部12取消job无steps且日志404，明确日志不可用、不造测试。公网产品/C1主审141键仍未提交未验，T1授权边界及完整Goal保持，B4有效绿灯仍34b47daf。

**Windows已定位为Lite配置门禁拒绝，具体state/issue仍待下一轮。** `ea876331` / [CI42472594609](https://github.com/ForceMind/MyAPI/actions/runs/42472594609)终态cancelled，11成功/1失败/2取消/7跳过，17479行全实际日志/14 checkout已核。Mac成功，Win job128707267321完整1640行：第二代NATIVE_HOST_SERVICE_UNREADY_LITE_CONFIGURATION_CHECK、phase restart退出1，7checks过；不是完成资格。后继仅fixture按main最后完整FATAL严格提取固定state及9issue白名单，输出安全枚举/MULTIPLE/UNKNOWN，不输出原文、不改产品/门禁/生命周期/9checks，尚待GHA。自动42472591867的273行可用日志已读，7个无steps取消job的日志404明确不可用，不造测试结果。公网Main/UI/33条原生文案/单视图线稿及C1主审141键稿仍独立未提交；B4有效完整绿灯34b47daf、T1待授权与完整Goal保持。

**Desktop隔离构建已过源码关，macOS真实资格通过，Windows重启仍失败。** `3a5b9c3c` / [CI42471098431](https://github.com/ForceMind/MyAPI/actions/runs/42471098431)终态cancelled，12成功/1失败/1取消/7跳过，20140行全实际日志和14 checkout已核（Win git.exe另核）。Mac job128701792048完整1623行、109合同/0skip及9项资格通过，2代Go正常exit0、配置/secret保留、cleanup全true；不证明GUI/账务。Win job128702241733完整1638行，首次运行/配置/停止等7项过，第二代Go exit1，phase restart、原因未知，不能算资格成功。后继仅为native-host加有界按代输出分类，只报固定安全error_code，不输出原日志，不改产品/等待/停止/9checks；须下一GHA取证。自动42471095728的459行取消日志已读，不作绿灯。公网产品WIP排除，B4有效完整绿灯仍34b47daf。

**Desktop源码身份首个差异已取证；后继隔离前端构建，资格仍待验。** `63bad881` / [CI42469536540](https://github.com/ForceMind/MyAPI/actions/runs/42469536540)终态cancelled，10成功/1失败/2取消/8跳过，18055行全实际日志/13 checkout已核；macOS job128696888520完整1460行明确唯一改动`web/src/routeTree.gen.ts`，source gate仍拒绝、未启动后端、Windows跳过。从配置看是路由生成文件；候选把前端放在仅Actions的同SHA detached临时工作树，原Lite参数不变，只复制生成dist回原检出，再原位Go构建/资格，原检出前后tracked clean断言全保留。无忽略/还原/放宽、无本机worktree/构建。仅语法轻查，后继必须自身完整CI和mac→win真实资格。自动42469533957取消的497行日志已读，不当通过。公网产品WIP继续排除；B4有效绿灯仍34b47daf，下方未知原因按原历史时点理解。

**Desktop原生资格首轮未通过；当前后继仅补失败取证。** `42f0b84f` / [CI42468386156](https://github.com/ForceMind/MyAPI/actions/runs/42468386156)终态cancelled，10成功/1失败/2取消/8跳过，16273行全实际日志/13 checkout已核。macOS job128693160000完整1506行：真实ARM64/Node合同/Lite前端/Go编译成功，source阶段DESKTOP_SOURCE_IDENTITY_MISMATCH，尚未启动后端，Windows跳过。报告无具体改动路径，原因未定；后继仅让原源码检查在失败时仍输出tracked状态和路径，保差异非零拒绝，不清理、不忽略、不放宽helper断言。自动42468383376的703行取消日志已读，不作绿灯；公网检查Main/界面/字典/线稿WIP不纳入本提交。B4最新有效绿灯仍为下方34b47daf，整个Goal保持。

**当前新候选是Desktop非浏览器原生后端资格，应用仍beta.52。** 新默认false开关run_desktop_backend_qualification；仅五份CI/测试工具及五份已有说明，不改应用功能或版本。各自同SHA真实Lite/Go构建与hash、loopback设置/登录/配置及secret两代复读、owned child停止/退出和自有清理，macOS arm64先于Windows x64，尚待自身完整CI。Electron外壳为夹具，不启动GUI；Windows优雅flush和两版账务明确未验，不把该资格当整个B5或真机安装通过。独立公网检查模块/Main/IPC/UI/原生字典/线稿WIP全部不含本提交；C1主审100键未应用、另41待审，T1与10文件删除的待授权边界不变。

**B4 root Docker Full/Lite已验收：34b47daf2919e0eb4690eaa440f43dbae70d3afe / [CI42465372403](https://github.com/ForceMind/MyAPI/actions/runs/42465372403)。** attempt1 success、14执行成功/6可选跳过，23449行全部实际日志、14 checkout/所有步骤已核，失败/race标记0；前端421文件3452测试及原Root/独立relaykit/386/三库/race门禁通过。Full job128683550466完整2164行、Lite/lan job128683550558完整2150行/各18检查；真实备份/隔离恢复、只删1保2、源新增17单位调整正常停止后保留、业务哈希一致、所有源fake2/恢复0及清理通过。报告身份/摘要/期限集中TASKS，未下载。仅Root Linux amd64 Docker Full/Lite SQLite，非其它形态/在线/灾难/生产资格；完整Goal保持。自动42465369795 cancelled的439行已读、12取消/7跳过且未checkout，不当通过。下方首轮红灯与候选按原时点理解。

**beta.52首轮尚未验收，后继仅修资格夹具。** `977d0a68` / [CI42464782011](https://github.com/ForceMind/MyAPI/actions/runs/42464782011)的Full/Lite均在prune-live-source-marker失败，已停止剩余重复作业、终态cancelled，9成功/2失败/3取消/6跳过，17733行全实际日志与14 checkout已核；两份失败日志2155/2171行已读。从代码看Python业务快照仍绑定旧无edition目录，与JS新目录错配。候选只补full/lan枚举和edition/SHA/run/attempt精确路径绑定、增加重启后的业务快照阶段；原产品/17单位新增账务/不重放/保留源与归档断言均不改。仅Node/Python语法检查，须后继自身完整CI及两种真实往返；不把取消、null错误字段或已构建当资格通过。自动42464753750 cancelled的5297行日志已读，不作全绿。

**当前独立B4 beta.52候选，待自身完整Actions：Linux root Docker Lite/lan SQLite备份专用来源校验与Full/Lite资格矩阵。** 新validateBackupContainer固定用途接受匹配族，旧Full-only运维入口/原错误和全部机械检查不改；engine仅两处backup接线，不改manifest/intent/COMMITTED或旧源恢复/prune边界。六组metadata合同、Full/lan fail-fast:false当前SHA真实build/load矩阵及edition/status/receipt观察已写，原账务/17单位新增调整/fake2+恢复0/精确清理断言保留。主审和独立只读审阅完成，但只有Node/YAML/Python语法及diff轻查，尚无真实Lite资格，不能称完成。BACKUP_RESTORE已对齐旧beta47 Full实证与新Lite候选；不扩其它形态/远端库/非root，不真实数据/生产/供应商/浏览器/发布/本机项目测试构建。

**最近已验beta.51：2fb6114631838a42268a34a53591271f1b8b3d7b / [CI42460806192](https://github.com/ForceMind/MyAPI/actions/runs/42460806192)。** attempt1 success，14执行成功/5可选跳过，20487行全实际日志、14 checkout与全部步骤已核，失败/race标记0；前端421文件/3452测试及原Root/独立relaykit/386/三库/race门禁通过。清单job128669485567完整364行/8合同，七语7890键、缺键/extra/占位符/词法缺键0、动态未知388、translation_accepted=false；教程job128669485727完整749行/24命令，实际Full/Lite beta.51启停/status/清理通过。报告身份/摘要/期限集中TASKS，未下载。它只含C1，不含B4候选；备份专项skip，不拿其绿灯作新备份资格。Native/真机GUI/TLS/跨机/浏览器/母语未验，完整Goal不关闭。

**独立后继WIP不含本B4提交。** Desktop四个新资格文件仅源码候选，macOS先于Windows；真实Go后端的配置/secret往返待Actions，不启动Electron/GUI，Windows优雅flush及账务未验。C1后继70键仅已审未应用机器草稿。Native/T1新增真实只读验签前置仍等维护者明确答复，不自行解冻。下方beta51候选与已验beta50按各自SHA理解。

**以下为C1第四批beta.51候选时范围，现已通过上方完整CI。** 渠道34+总览/系统信息/个人上游67，en/zh不变无键增删；遵循渠道/连接现词表，保模型配置非支持证据、保存/草稿/删除确认、运维批准≠执行/不重放/精确身份、总览只本次返回/近期非实时/未知及全部变量。仅五字典/必要版本与已有说明交接14文件；不改功能权限/价格/真实配置，不本机依赖/同步/lint/test/build或产物下载，不浏览器/生产/真实模型/发布。另有B4 Lite备份source verifier/engine/test与资格矩阵独立WIP，全部排除本提交，尚无真实Lite备份资格；Native/T1真实验签新增前置方案仍等维护者答复，不自行解冻。完整三版本Goal与最终统一质量阶段保持。

**最近已验收beta.50：c550ea73487f93b1972608a6512bc73cce9833aa / [CI42457619159](https://github.com/ForceMind/MyAPI/actions/runs/42457619159)。** attempt1 success，14执行成功/5可选跳过、20053行全日志/14 checkout/全部步骤已核、失败/race标记0；前端421文件/3452测试及全部Root/独立relaykit/386/三库/race/分发门禁通过。清单job128659912284完整369行/8合同，7890键/缺键/extra/占位符0、动态未知388；教程job128659912295完整749行，24原命令/后置检查、Full/Lite实际beta.50启停/status/清理过，不发布GHCR。报告artifact13608641667/13609015337大小/digest/到期见TASKS本节，未下载。备份专项skip，不能称新备份重验；Native/桌面真机/TLS/跨机/浏览器/母语仍未验。以下旧候选按原时点记录解释。

**以下为beta.50候选时范围，现已通过上方完整CI。** 合并设置16、钱包/订阅/用户36、个人资料/管理Key/安全验证45、正文/SSE与请求详情69；en/zh保持、无增删键，预期七语仍7890。保草稿≠持久保存、付款未知/不重付、Root/资源ID/既有授权与升级审批、撤销未知不重放、UI一次性secret展示；保SSE结束非业务成功/结算、空/缺失/未知、事件顺序非时刻、1 MB/16 MiB范围和重新读取非请求重放。仅五字典/必要版本与现有说明交接14文件，不改功能/权限/请求/价格/真实配置。临时脚本只写源码并已删除，全部sync/lint/test/build只Actions，不本机依赖或产物下载、不浏览器/生产/真实供应商。母语/视觉/三版本语言运行覆盖未验，整体Goal及最终统一质量阶段不变。

**最近已验收beta.49：cf7d43360d11feb2e4cc666dbdc5d250ec9e24a5 / [CI42455126920](https://github.com/ForceMind/MyAPI/actions/runs/42455126920)。** attempt1 success，14执行成功/5可选跳过、20040行全日志/14 checkout/全部步骤已核、失败/race标记0；前端421文件/3452测试和全部Root/独立relaykit/386/三库/race/分发门禁通过。清单job128652405768完整372行、8合同，7890键/缺键/extra/占位符0、动态未知388；教程job128652406086完整749行，24原命令/后置检查、实际Full/Lite beta.49启停/status与清理过，不GHCR发布。安全报告artifact13606799646/13606984728的大小/digest/到期集中TASKS本节，未下载。Native/真机/TLS/跨机/浏览器/母语仍未验；不拿该SHA绿灯替代新候选验收。下方旧候选按原时点记录理解。

**以下为beta.49候选提交时范围；现已通过上方完整CI。** 授权18键恢复en原文并修另外五语中文克隆，模型目录/详情/元数据22键补五语，共40键/218处源值更新（en18/zh0/其余各40），七语预期仍7890键、无增删。保变量/品牌/URL、localhost回跳、配置非支持证据、权限/确认/未知含义，不改组件逻辑、价格计算或真实配置。规定临时脚本只写源码并已删除；六字典加必要版本/已有说明与交接15文件，尚未本SHA CI验收。所有同步/构建测试只Actions，浏览器/母语/生产/真实模型不执行。整体三版本Goal、其余能力与最后统一质量阶段不变；设置16键和钱包/订阅/用户36键只是未应用机器草稿。

**最近已验收应用beta.48：46eadb5302380db480ade3c23b316fa87a763bb0 / [CI42451649080](https://github.com/ForceMind/MyAPI/actions/runs/42451649080)。** attempt1 success，14执行成功/5可选跳过，20712行全日志、14 checkout/全部步骤已核、失败/race标记0；前端421文件/3452测试及全部Root/独立relaykit/386/三库/race/分发门禁通过。翻译job128641961812完整373行/8合同，7890键、缺键/extra/占位符均0、4登记缺英文键归零，动态未知388保留；不称全七语母语或全运行覆盖。教程job128641962097完整749行，24原命令/后置检查和Full/Lite实际beta.48启停/status/清理通过，不GHCR发布。报告artifact13605353145与13605224239的大小/digest/7天期限在TASKS本节，未下载。Native/桌面真机/TLS/真实跨机/浏览器/生产仍未验，源已通过不等于已部署。以下旧候选阶段文字按原时点理解。

**以下为beta.48候选提交时范围；现已通过上方完整CI。** 已通过规定临时脚本写入78键/382处语种条目：70已有键补五语、4登记缺键补七语、日语3处PH占位及越南语LinuxDO误插修正；原有en/zh值保持，实际预期缺键/占位符归零仍待Actions。连接与Key的未知、权限/确认、模型限制、保存证据和不重放相关copy含义保留；只字典/版本标识/现有说明与交接16文件，不改应用逻辑或实际生产配置。脚本仅用于源码编辑并已删除，自身同步、测试和Full/Lite构建均只Actions，浏览器/母语未验；没有依赖安装或产物下载/发布/生产/真实供应商动作。工具313f2c0c / [CI42449299756](https://github.com/ForceMind/MyAPI/actions/runs/42449299756)已完整通过，13执行成功/6可选跳过、19573行全日志/13 checkout/全部步骤已核，前端421文件/3452测试和全部Root/独立relaykit/386/三库/race/分发门禁通过。清单job128634883496完整381行/8合同与真实sync副本/source保持已核；安全报告artifact13604654116（428277 bytes、SHA256 74715d6601ed84bdcf9a0dccc2e68284de036b1a4a5ba049fb4a690747076de1、到期2026-11-15T05:07:37Z）未下载。不拿工具SHA结果覆盖新补译候选；0ce旧第二轮取消、12490行/13 checkout已读，取消不算通过。完整Goal及C1后续、版本能力、最后统一质量阶段保持，未重开BUG专项。

**C1第二轮仍因自身lint失败，当前仅一行等价修正候选。** `0ceacc6539a51357c31c4e8ed6a881e3dbc7bd4a` / [CI42448678659](https://github.com/ForceMind/MyAPI/actions/runs/42448678659)：前端job128633935395完整333行及annotations/checkout已核，4个旧lint错误消除，`Array.from()`触发prefer-spread（26警告/1错误）；候选仅换成同样字符串迭代的`[...value]`，不改范围、断言或规则。清单job128633935386已success但回执仍待读；最终完整CI须重跑，不提前验收。首轮ec取消后11113行/13 checkout已核，7成功/1失败/5取消、6可选跳过，不能当绿。原版本主线与历史BUG统一审查边界保持。

**C1首轮清单通过但完整CI未通过，当前为自身lint最小修正候选。** `ec9156d4b35b38c3f407ebb195cd1b1978498b81` / [CI42448319640](https://github.com/ForceMind/MyAPI/actions/runs/42448319640)：清单job128631936078完整382行、8合同/0skip与真实canonical副本/原源码保持回执已核；七语各7886键，静态登记4个缺英文键候选、日语3/越南语1个占位符差异，英文同值只是候选，不作翻译验收。前端job128631936031完整341行及4条lint annotation已核，新脚本两嵌套三元/两控制字符正则违规，已请求取消剩余作业，不称绿。候选改为等价显式排序和字符码拒绝，保C0/DEL/C1范围并增加拒绝边界合同，不改规则/字典/产品。自身完整CI待重跑，历史BUG仍留最后统一阶段；下方C1初始“尚待”按当时记录理解。

**最新已验为B7源码教程命令与完整门禁。** `5b05eea42edc15ba6a9d87a1e704e0827efaa87a` / [CI42446080862](https://github.com/ForceMind/MyAPI/actions/runs/42446080862) attempt1 success：13执行成功/5可选跳过、19908行全部实际日志已读，13 checkout/全部步骤已核，失败/race标记0；前端421文件/3452测试及Root/独立relaykit/386/三库/race/分发/串行Root合同通过。教程job128625189803完整748行与安全回执已核，24原命令exit0且全部后置检查true，Full/Lite真实build、启停、状态与精确自有清理均过；临时local别名使用但未GHCR发布。Native仅help/plan/render、Desktop仅Node合同，HTTPS入口/真机GUI/真实跨机LAN/浏览器仍未验。安全报告artifact13603359096（1979 bytes、SHA256 9783b07498983125430dc326be2cbb4abaebb7231dd54d8aabea382f422d57c2、到期2026-11-15T04:23:44Z）未下载。旧首轮最终cancelled，14571行可用日志全读，取消不是绿；Root串行通过不代表已确定旧unknown原因。完整Goal/B3B4B5后续能力与授权边界不变，下方早前候选按历史时点理解。

**当前继续C1七语言清单候选，尚待自身Actions。** 新增只读`report-i18n.mjs`/8组纯合同与默认关闭的`run_i18n_inventory`：仅manual/dev/本仓库精确SHA，先读取原始字典和词法引用，再在Runner私有副本执行canonical sync，核对原7字典/脚本/源码及Git身份保持；动态引用未知，英文同值只列候选。清单`passed`不代表翻译验收，固定`translation_accepted=false`/`analysis_only=true`/`deletion_authorized=false`；不删键、不写locale、不用旧报告冒充当前数量。连接/Key12键补译仍是未应用草稿。版本beta.47不变，全部执行只Actions，无本机依赖/测试/构建/sync/产物下载，无浏览器/生产/发布/模型动作；历史BUG留最后统一阶段，不缩小完整Goal。

**B7首轮未通过；当前为Actions门禁修正候选。** `3c8a8dfeced8a01b7512a235c77e4b82eb01293f` / [CI42444890601](https://github.com/ForceMind/MyAPI/actions/runs/42444890601)：教程job128621644090完整746行已读，Full build原命令exit0、后置镜像读取失败，前4命令及清理已核；后续命令没有执行到。分发job128621644137完整3748行已读，private-map关闭后的扫描返回unknown而非observed，原日志没有安全错误码，尚不能确定原因。候选为教程builder加`default-load=true`，Root全局`/proc`合同文件改串行，关闭后原断言仅附安全错误码，保留产品逻辑、未知时拒绝、无重试及全部镜像/状态断言。跨文件竞态只是猜测；等本提交实跑，不称B7完成。已请求取消旧轮剩余作业，取消不是绿。只处理当前验收阻塞，不重开历史BUG专项；版本主Goal及生产/浏览器/发布授权边界保持。

**最新beta.47实际门禁已核：81ab6c4867ad1247800928727f0aaf7324dc6df3 / [CI42442205783](https://github.com/ForceMind/MyAPI/actions/runs/42442205783) attempt1 terminal success。** 13执行作业success/4可选skip，21466行全部实际日志已读，13 checkout匹配、失败/race标记0；前端421文件/3452测试，Root/独立relaykit/386/三库/race、Root合同与真实backup/restore/prune作业均过。真实资格精确删1/保2、restore引用/latest保护、一次性确认和trigger、原source新增17单位调整保留、每个实际netns fake累计2且recovery0、清理均已核。步骤API曾滞后，不能写“步骤元数据全部同步”：后端全部原run命令与无continue-on-error、S1和A2实际PASS日志已逐项复核；A2三库20叶场景PASS/0skip，job终态success且日志已完成清理，API仍可能显示旧in_progress/pending，保留该异常。未重跑成功作业，不把浏览器/生产/真实供应商或发布算验收。

**本提交为B7教程候选，待自身Actions。** 沿现文档增量补Full/Lite/Native预览/个人电脑/Desktop中英任务教程，24个唯一marker绑定原Bash文本/source行/含LF哈希；GHA helper只manual/dev/精确SHA，真实CLI两次local image build和串行固定my-api启停/状态、临时私网绑定，保持镜像ID/项目labels/bind/secret内存一致性。私网参数当前会改写myapi-lan坐标，CI临时local alias仅本daemon，无pull/push/发布、不替换生产镜像。Native只有plan/render/help、Desktop只有Node合同，本批不宣称实际安装/GUI/HTTPS ingress/真实跨机LAN。仅safe报告7天artifact，构建/env/DB不上传，fixture只留一次性Runner。新入口run_deployment_tutorials默认false，未在本机执行命令，语法检查不是实际资格。完整Goal的其余范围与未授权删除/浏览器/生产边界仍保留。

**最新已验收为B4a beta.46：`b9c4dcd4ce72fea5679b2da0a7d394039a003f23` / [完整CI42439207854](https://github.com/ForceMind/MyAPI/actions/runs/42439207854) attempt1 success。** 13执行成功/4可选跳过，主会话读取20680行全部日志，13 checkout与所有步骤已核、失败标记0；前端421文件/3452测试、Root/独立relaykit/386/三库/race和root合同通过。真实CLI资格job128604632216完整2094行及报告已核：plan/confirm备份、WAL与原目录/权限保全、隔离新目录restore、错摘要/重复确认/原及既有目标拒绝、账务精确复读、原fake2+恢复fake0=2、精确网桥规则/本机canary/host健康与清理全部通过；浏览器/生产/真实供应商未执行。

安全[资格报告](https://github.com/ForceMind/MyAPI/actions/runs/42439207854/artifacts/13600832096)为1585 bytes，SHA256 f90df8a037ead5503820e166aa32d1ed612c65c045c2820c9b9f2a500eccddea，到期2026-11-15T02:39:37Z，未下载。默认keep-all，完成范围仅Root Docker Full/SQLite停机备份与隔离恢复，不是整个B4或全部三版本；旧红灯/取消不当绿。

**beta.47首轮90cb0f6c / CI42441559549未验收。** Root合同job128611690844完整3804行已读：7个prune场景均在同一fixture建库Python内嵌引号处SyntaxError，尚未执行这些场景断言。候选仅将两条fixture SQL改为参数化，原断言及产品逻辑不变；Node和内嵌Python仅语法检查。真实资格job128611690523已success，2123行与报告已核：精确删1/保2、引用和latest保留、错摘要/重放确认/trigger复用拒绝，新增17单位调整与原Key/消费日志精确保全，所有实际netns fake计数2+0+0+0和recovery0，cleanup true。该单项成功不能覆盖Root合同失败，须后继SHA完整重跑。

**本提交为B4b beta.47候选，待自身Actions验收。** 数量/天数并集与最新/引用/占用保护、具体plan-confirm及一次性trigger、完整manifest/root/FD/mmap/cwd/全部容器挂载重验后精确清理；未知/部分失败留现场不重试，默认仍keep-all。新primitive/root合同和真实CLI清理资格源码已集成，实际仍待Actions；必须证明原source新增合成账务+17保留且所有fake累计2、不能靠断开的上游伪证明不重放。现仅源代码/语法检查；未来仅Actions运行，不本机依赖/构建测试/分析/Docker/产物下载，不动生产/浏览器/真实供应商/main/发布。以下历史候选状态按原时点理解，完整Goal与未授权10文件删除仍保留。

**B6已验收，完整CI通过。** dev/`0f7d98260010c0d88bbcdf58c16603a47507aece` / [完整CI42433123893](https://github.com/ForceMind/MyAPI/actions/runs/42433123893)。job128586211061完整2662行与结构化报告已核：0755/0700均为实际UID/GID10001应用拒绝、exit1，无OOM；拒绝阶段全树bytes/owner/mode保持，root业务精确复读、各fake2→2/0新增、停止源不变、cleanup true。镜像image.Size=92005247 bytes；未创建传输tar，registry压缩量未测，两者null。默认USER未改，也无切换授权。attempt1 success，13执行成功/3可选跳过；主会话读取20674行全部日志、13个checkout和所有步骤，失败标记0，前端421文件/3452测试及原Go/独立relaykit/386/三库/race门禁通过。浏览器未运行。安全[报告构件](https://github.com/ForceMind/MyAPI/actions/runs/42433123893/artifacts/13598572847)为2942 bytes、SHA256 eb83621d7cc575589fff954259ddc8235fd805b0bc6b3dacf84a2e3108c5f181，到期2026-11-15T01:15:00Z，未下载。

**B4a首轮 `e18822b8` / CI42436085982未验收。** 主会话已读取21157行完整实际日志，13 checkout均绑定e188，终态9成功/2失败/2取消/4跳过。root合同job128596131466的唯一错误是symlink先被owner/mode归类而未到type拒绝；候选只将type/link检查移到owner/mode之前，原全部断言与权限门禁不变。实际CLI资格job128596131567在backup-plan以HEALTH_BINDING_MISMATCH拒绝，未进入停机/复制；不改现有validateContainer门禁，当前修正候选仅为CI自有normal bridge+固定接口精确DROP规则，新增规则添加/读回/删除、gateway自有canary的异步负向探针及host published健康检查；未知或清理缺证仍非零，未探测外网。此候选还未运行，须后继SHA重验。两项静态网站42436083531/42436083619分别381/430行已核且成功，不能代替B4产品资格。原自动42436083629为12取消/5跳过，metadata证明未checkout；Native作业日志API不可用，未称全部日志已读或已测试。

**B4a修正轮 `487ce8ac` / CI42438501082尚未验收。** Distribution/root合同job128602513332已success；资格job128602513409完整2096行已读，在network-isolation以B4_GATEWAY_INTERFACE_MISMATCH退出、cli_failure和cleanup_failure均null，尚未创建source。依据[libuv接口过滤源码](https://github.com/libuv/libuv/blob/v1.50.0/src/unix/linux.c#L1832-L1844)，从代码看新bridge未有carrier时Node枚举会过滤；候选改用固定iproute2内核地址JSON，精确核iface/index/IPv4与owned gateway，仍在所有容器启动前完成阻断规则，不放宽任何产品/账务断言。待后继SHA实际资格与完整CI。

**本提交为B4a beta.46候选，待自身Actions验收。** 首批交付本地root Docker Full/SQLite的真实`myapi backup/restore`计划与确认：同注册/全局flock/实例锁，确证正常停机、root本地FS和可见FD/shared-writable mmap停写；whole-tree manifest、两阶段COMMITTED、DB/WAL/SHM同盘私有副本完整性校验，保全部bytes/UID/GID/mode。默认keep-all，restore只新隔离目录，先验源自备份后未变，不覆盖、不自动启动、不重放；未知结果保null，失败冻结并留现场。原重启策略另存计划/journal，关闭自动重启后保持停机，恢复服务须另行人工决定；不回灌旧账务。

涉及CLI、tools/operations注册/锁/journal/copy/guard及独立backup引擎、两份新资格workflow/helper、原五处版本与[说明](../../../BACKUP_RESTORE.md)。主会话已亲读关键源码、精确对照legacy三个Python action正文不变；Node/Python/YAML/Bash仅轻语法检查，未运行项目入口或测试。新合同与实际产品CLI Docker往返全部待Actions：source假上游2次/恢复假上游0次、辅助未checkpoint WAL、原始与既有目标拒绝、原数据/备份元数据和账务复读及完整CI；不能用unit或源码代替实际资格。无本机依赖/构建/项目测试/分析/Docker/产物下载，无浏览器/生产/真实模型供应商/发布/main。

完整主Goal仍保B3余项、B4后续（数量/天数保留、恢复/安装形态扩展）、B5b后续、B7及C1/C2/C3；A5/A6原已验片段不重做，145未知保留、10整文件删除仍待明确授权。R4保持关闭，不另开BUG专项，历史问题最后统一质量阶段处理。

B6红灯过程已保留证据：7a3eb2ff / CI42431111672为就绪失败（16182行实际日志已读）；3f38e0a4 / CI42431898229为同一宿主端口路径差异（14819行已读）；776d33d0 / CI42432457165的0755通过、0700阶段预判不符（15459行已读）。这三轮均因后继候选替代而最终cancelled，各10成功/1失败/2取消/3跳过，不当全绿；自动42431094719/42431895654/42432454726/42433120963也已回读，分别3167/0/0/0行，后三次未执行任何作业，不能称已测试。b7自动42425102725补读4199行，2成功/10取消/3跳过，仍不当绿。

**2026-11-08最新已验收：A6a及重绑清单，`b7abb2bf88e2d2bb39e732c9f4e4f1d06563c436` / [手动完整CI42425121214](https://github.com/ForceMind/MyAPI/actions/runs/42425121214) attempt1 success。** 13执行成功/2跳过，主会话亲读19568行全部日志、13checkout及所有步骤，0 error；前端3452、Go/独立relaykit/386/三库等原门禁通过。自动42425102725 cancelled已补读4199行，2成功/10取消/3跳过，不当全绿。scan job128561699305的1346行已读：Go1576 files/5872 short/422 manual；configured files/exports/types=2/372/174、ui-inclusive=13/417/176，恰少1个私有wrapper及4处type修饰符，其余计数不冒充全已用。

[6200959c复核CSV](../cleanup-review-6200959c.csv)仍绑定旧baseline，不重标b7abb2bf。145未知项保留，10个UI整文件授权尚无回复，禁止删除。以下A6a/common“候选/待CI”等按原历史时点理解，不覆盖本段最新验收；应用仍beta.45，没有新发布。

**当前新候选是B6容器评估，不是切换默认USER。** 仅既有ci.yml的默认false `run_container_assessment`、新container-hardening callee及helper/test；manual/dev/精确SHA，两个source-bound镜像只Runner build/load、push=false、不打包发布。主会话已读源码并做node --check/YAML/内嵌Bash轻检查；10组Node和真实Docker尚未CI跑，仍须本批自身完整CI，beta.45不升。

成功标准：独立Full/SQLite/fake上游中，0755及0700 root旧卷的账务/metadata原样clone，不修owner/mode；预期权限拒绝后无损，root精确业务复读，fake计数2→2、无请求重放。0755须真实UID marker→exec；0700若OCI预执行拒绝，UID=null而非0；metadata缺失、误分类或保全失败必须非零。source/root与Recovery保实际/proc UID证，拒绝阶段按marker或OCI拒绝证分类：拒绝阶段全字节保持，root复读可能写会话，不能外推整流程字节不变。有效完成也只报告compatibility=false/default_user_changed=false，不构成可切USER结论。image.Size为精确bytes，history仅human、diffids非大小，未测tar/registry压缩量为null。

完整Goal保B3余项、B4、B5b后续、B6/B7和C1/C2/C3，A5/A6未知/待授权项不自动关闭；B4只读writer方案不代表备份恢复已实现。所有运行验证只Actions，本机不测、不装依赖、不构建、不跑Docker或下载artifact；不新开BUG专项，不操作生产、真实模型/供应商、浏览器、发布或main。详情集中[TASKS当前节](../TASKS.md)。**原历史记录保留，以本段解释当前状态。**

**2026-11-08最新已验：A5b common `05088cbbd70b2fc13c6b8c74342bbed381d8551a` / [完整CI42422805505](https://github.com/ForceMind/MyAPI/actions/runs/42422805505) attempt1 success。** 12成功/3可选跳过，18111行全部日志、12checkout和所有步骤已核，失败/race标记0。新公共Render6场景包含于实际common包全量通过，未打印逐例日志；原根main/独立relaykit/386/三库/race及前端3452门禁过。仅去私有encode转交，帧算法和版权头不变；旧清单/CSV仍绑定6200959c，不重标新源。

**当前A6a候选：三内部工具文件仅去四处类型export，待自身CI，仍beta.45。** SavedSseMarker/Event、SuccessRateLevel、JsonParseResult只收修饰符，定义/字段/运行逻辑/原测试未变；主会话文本核对除四处外字节一致。推送后在Actions重读typecheck/lint/test/build及两模式当前清单，不在本机执行。10整文件授权仍未回复，禁止删除；145未知项保留。B6独立评估的workflow/helper WIP不含此次提交，不改默认USER；完整主Goal剩余及边界见TASKS最新节，历史候选按当时源码解释。无生产/模型/浏览器/发布/main或本机依赖/构建测试/产物下载。

**2026-11-08最新已验收：清单工具与证据绑定`6200959c5ec5148c74b3b629c589245db97515bf` / [手动完整CI42419812845](https://github.com/ForceMind/MyAPI/actions/runs/42419812845) attempt1 success，应用仍beta.45。** 13执行成功/2跳过，主会话亲读20142行全部日志、13个checkout及全部步骤，0 error。清单job128545672516的1347行已读，Go 10组/Node 15组通过；Go 1575文件/5873短函数/423 manual，前端configured files/exports/types=2/372/178、ui-inclusive=13/417/180，工具实际exit0。自动42419777489 cancelled的实际日志已读，仅部分执行，不计绿。此结论只验收分析清单，不是全部A5/A6或安全删除授权。

[证据artifact13592982829](https://github.com/ForceMind/MyAPI/actions/runs/42419812845/artifacts/13592982829)为584252 bytes，SHA256 `4400708028dd5f549d2cecd3090f92f0d9894da3c44ea9ecbaa5cda166557677`，到期`2026-11-14T22:17:08Z`，未下载。本轮逐项判断统一见[1033项复核CSV](../cleanup-review-6200959c.csv)：Go 423=422 keep/1 inline；前端610=451 keep/145 unknown/4 modifier/10 wholefile待授权。每项保身份/hash/理由和实际readscope，部分保留项只读定义签名，不能外推未读调用链或间接覆盖；`analysis_only=true`、`deletion_authorized=false`保持。

**当前待提交/验收的是A5b common小批，不是修饰符清理。** 仅`common/custom-event.go`的私有encode→Render原位展开，加`common/custom_event_render_test.go`的6个公共SSE场景；原协议、writer适配和完整版权头保持，源码已写但6场景尚未CI运行。与本交接合批后再读该提交自身完整CI，beta.45不升；6200959c绿灯不覆盖这个新候选。前端3文件4个type export removal仍是独立WIP，不含本common提交。10个UI整文件删除已按旧约束9异步询问、尚无回复，禁止删除。

剩余主线仍为A5/A6后续、B3余项、B4、B5b后续、B6/B7及C1/C2/C3，详细范围集中[TASKS当前节](../TASKS.md)。不新开BUG专项，不操作生产、真实模型/供应商、浏览器或发布；项目测试/构建只CI。**以下“当前候选/工具未执行/待验”等均按原历史时点保留，以本段最新状态为准。**

**2026-11-08已验收：B3a `34ad42acf14ce72aecacc7c96657528d6c0eabba` / [完整CI42415882062](https://github.com/ForceMind/MyAPI/actions/runs/42415882062) attempt1 success，beta.45源码与非浏览器合同。** 12执行作业成功/2可选作业跳过，18695行日志、全部步骤与12个checkout已核对；失败/race标记0。Linux合同6/6及system/user/复杂路径实际systemd解析通过，Desktop105/前端3452/额度历史三库12与根main/独立relaykit/386/原有race通过；lint26 warnings/0 errors未扩展。两次红灯/取消证据未当绿，过程集中TASKS。实际安装/升级/回退/卸载、EnvFile加载、MyAPI/manager生命周期、浏览器和生产未实现或未验，不把B3a称完整B3。

**当前续办A5/A6清单工具候选，不改产品，版本仍beta.45。** Go AST/XML与前端Knip6.27 files/exports/types reporter绑定Git SHA、文件哈希和实际来源，未知不补0，仅分析、无删除授权；新manual/dev开关run_cleanup_inventory默认false，复用完整CI入口，原门禁不减。Go工具不导入业务、不改JSON例外；UI-inclusive只用Runner临时config，不改有效配置或locale。10组Go/15组Node及实际扫描待Actions，本机未运行；旧数量不作为当前事实，拿到证据再逐项审阅。源文件范围、调用来源局限及剩余完整三版本主线集中[TASKS最新节](../TASKS.md)，整文件删除仍须具体范围确认；R4保持关闭，历史BUG最后统一处理，无生产/模型/发布或本机依赖/构建测试/浏览器/产物下载。

**B3a第二轮：7dc5eeee / CI42414561122的lint与6/6合同已过，unit仍未验收。** native作业268行日志/步骤已读；systemd在user WorkingDirectory外引号处拒绝，复杂路径步骤未执行。候选只按实际字段解析修raw路径/EnvFile glob编码，保原全部字面路径、PID/环境/退出码/数据保全断言，并加强字段decoder与glob路径；不改已有功能或版本号，仍beta.45待最终完整CI。真实EnvFile加载/manager生命周期继续未验证，详细源码依据与红灯边界见TASKS。

**B3a首轮未验收：d3b89d16 / CI42414107174在新native脚本lint失败。** 失败作业183行日志/步骤已读；功能合同和systemd校验均未执行。候选只修CDPATH空赋值写法与literal systemd dollar的定域说明，保全部断言与校验命令，仍beta.45，待后继SHA完整CI；详细红灯与静态网站两项成功的精确边界见TASKS最新节，不将其称安装或运行通过。

**已验证基线：A5a `679ceee0f5e91162b1cffbc7becbbd0632955306` / [完整CI42411676577](https://github.com/ForceMind/MyAPI/actions/runs/42411676577) attempt1 success。** 11执行作业成功/2可选作业跳过，18494行日志、全部步骤及11个checkout已核对，失败/race标记0；三库12、Native105、前端3452与根main/独立relaykit/386/原有race通过。A5a仅controller机械内联，整个A5仍有后续；应用当时beta.44未发布，下面beta.45是新候选，不能混用证据。

**2026-11-08当前候选：B3a Linux路径预览与服务模板，beta.45，待Actions验证。** 复用system/XDG已确认路径和T1只做合同/合成、不接线下载安装边界；新入口仅plan/render-unit/stdout，中英明确未查既有配置和健康、不可据此接管/替换。system固定专用用户与受限写目录，user安全渲染且不依赖namespace；必需配置可覆盖SQLite缺省，停机未确认不允许继续。特殊路径经固定exec位置参数传入，保全部literal字符，严格argv/PID/环境/退出码和数据保全合同待Actions，不在本机跑测试。

两代理完成owner候选、主会话已亲读并集成；新native CI检查6组Node合同、shellcheck和systemd-analyze两scope/复杂路径，源码包清单包含新入口/模板，版本仅既有五处beta.45。语法/差异轻检查不等于运行通过；实际安装、manager生命周期、配置加载与生产仍未验证，不将本批称完整B3。详情、官方语义依据、权限/路径/转交合同和剩余计划集中[TASKS最新节](../TASKS.md)。所有构建测试只Actions，浏览器/生产/真实模型/供应商/main/发布不动；R4保持关闭，其余历史BUG最后统一处理，完整三版本Goal继续。

**2026-11-08当前：A4完整CI已通过，继续A5a controller机械内联；应用仍beta.44。** dev/`3df6dd05ef16098a2bf6741f1f271829d0eca9a6` / [完整CI42408737566](https://github.com/ForceMind/MyAPI/actions/runs/42408737566) attempt1 success：11执行作业成功/2可选作业跳过（A3分析、浏览器真实API），18578行日志、全部步骤与11个checkout已核对，失败/race标记0。三库12场景、23个原test的race逐名PASS、保留分析解析test的普通全量、前端3452、Native105及根main/独立relaykit/386/原有race均通过；前端lint26 warnings/0 errors未扩展处理。两项同SHA静态网站作业也成功，没有浏览器、生产或真实模型/供应商验收。

A5a只内联controller/model_sync.go中单调用coalesce，保空白回退、非空图标原值及原vendor行为；原断言不改，不删文件或公开API，不按旧数量凑清理。两代理窄查保留业务/权限/审计/配置/回调与测试边界，其它同包候选与未覆盖部分集中[TASKS最新节](../TASKS.md)，不能称A5全部完成。本批源码待自身完整CI，beta.44未发布/部署；全部构建测试仍只Actions，本机仅源码与轻检查，无依赖/项目编译测试/Docker/浏览器/产物下载。R4保持关闭，历史BUG最后统一处理；完整三版本Goal及A5后续/A6/B3/B4/B5b后续/B6/B7与收口继续。


**2026-11-08当前：A3b完整CI已通过，继续A4额度历史分层；beta.44候选。** dev/`1378d4ac1557aeb36cfd97718db45de8937c68d8` / [manual完整CI42404468288](https://github.com/ForceMind/MyAPI/actions/runs/42404468288) attempt1 success：14执行作业成功/1浏览器真实API跳过，22194行日志、全部步骤和14个checkout亲读；前端3452/Native105、根main/独立relaykit/三库/386/原有race通过。三目标构建与9扫描actual_exit=0，17个private候选已精简、当前private人工候选0（不是公开API删除授权）；同SHA两静态网站工作流也成功，自动CI取消未执行不计绿。证据与边界集中[TASKS最新节](../TASKS.md)。

A4只迁移controller里的额度历史业务到service，不改行为或另开BUG排查。29函数机械迁移、15纯测试及3分桶断言按符号映射原样保留已做主会话文本对照；HTTP权限/参数/错误/返回壳留controller，changes/codex共享符号同步。service无Gin/controller依赖，原完整范围/源预算/点预算/身份/失败不补零/读取只读契约与相邻算法保留。主会话新增三库专项复用B2隔离服务与现有CI，版本五处beta.44；实际受影响包、三库及完整CI按最终SHA待验，当前不提前称完成。

只Actions构建测试，本机仅源码与格式/轻语法，无依赖安装/编译/测试/分析/Docker/浏览器/产物下载。无生产、真实模型/供应商、main或发布；R4保持关闭，历史BUG最后统一处理。完整三版本Goal及A5/A6/B3/B4/B5b后续/B6/B7与收口保留，浏览器未验证；下文旧“候选/待验”按各自历史时点理解。

**2026-11-08当前：A3a当前证据已通过，继续17个私有函数精简；beta.43候选。** dev/`7e6d3fa452aa89462da83903ee690f2dbcb5c9c4` / [manual完整CI42401193288](https://github.com/ForceMind/MyAPI/actions/runs/42401193288) attempt1 success：14执行作业成功/1浏览器真实API跳过，21759行日志、全部步骤和14个checkout亲读，失败/race标记0。三目标root/relaykit构建与9扫描实际exit0，各分类合同17/17，17个private人工复核候选集合与文件hash一致；原有前端3452/Native105/三库/386/race通过。被替代自动CI42401192003取消/未执行已留档，不计绿。证据构件/摘要和完整边界集中[TASKS最新节](../TASKS.md)。

本轮只处理这17个已复核的private函数定义：controller14/model3，另唯一无用time import/失效注释；不删整文件、导出API、response类型、GORM钩子或relaykit API。活动配置快照、Epay quote/严格额度、付款签名-provider-epoch-幂等及退款DB时钟/主体JOIN/提醒传入时钟全部保留，不放宽断言或改价格/表达式。主会话已重新核对当前hash匹配源证据，候选版本按既有5处统一beta.43；实际源码/重新分析和完整CI都按最终SHA验，不提前称完成。

只Actions构建/测试/三目标分析，不本机依赖/编译/测试/分析/Docker/浏览器或下载产物；无生产/真实模型/供应商/main/发布。R4保持关闭，版本功能后才统一BUG审查；其它A/B阶段和收口仍在完整Goal。下文A3a/A2“待验收”等为历史，不覆盖本节。


**2026-11-08当前：A2已通过源码/非浏览器验收，继续A3a当前可达性清单；应用仍beta.42。** dev/`77fed01ef38081cdbab1d22a9506f892b2f4e40c` / [完整CI42396095331](https://github.com/ForceMind/MyAPI/actions/runs/42396095331) attempt1 success：11成功/1浏览器真实API跳过；17688行完整日志、步骤和11个checkout已亲读。根main定向5个Test及3状态子场景全部PASS，A2三库20叶场景、CLI181、Native105、前端3452与原有独立relaykit/386/race等门禁通过。首次f308bfcd漏root main覆盖的过程保留，不将其整体绿冒充主程序已验；产品源f308与后继77的产品树一致，77只补CI/交接。真实登录、大库、平台GUI/安装、浏览器和生产未验证/操作。

A3历史37项原始scratchpad名单未保存在主检出或旧c916 Git树，且部分旧“不可达”概括已随当前引用漂移。先在Actions固定版本工具生成当前prod/test/独立relaykit及三Go目标清单，不编造名单，不按根模块分析删除库公开API。当前新增manual-only dev可复用分析工作流与报告工具；为不合main，借既有ci.yml的run_reachability默认false手动输入调用，所有记录analysis_only=true/deletion_authorized=false，关闭遥测；测试引用、导出函数/方法、GORM/JSON接口、init/生成/测试源/独立模块有明确人工保护。详情与分工/门禁见[TASKS最新节](../TASKS.md)。本批不是全部A3清理，也未删除代码。

只在Actions安装分析工具、构建/分析/测试，本机仅代码/轻语法/差异；无本机依赖/编译/测试/分析/Docker/浏览器/CI构件下载，无真实模型/供应商、发布/生产或main。R4保持关闭，历史BUG留到版本功能完成后统一处理，完整三版本Goal继续。下文A2“待验收”等为历史，不覆盖本节。


**2026-11-08当前：B5b1源码已完整CI通过，继续A2 Lite配置兼容预检，beta.42候选。** dev/`65325d7926d706fe66aaac3c5e1cdd52c686a40f` / [完整CI42385209689](https://github.com/ForceMind/MyAPI/actions/runs/42385209689) attempt1 success：10成功/1浏览器真实API跳过；17305行全部日志、步骤与10个checkout已亲读。Native105/105/0skip、前端3452/3452、根/独立relaykit/386/三库与全部既有race通过；同SHA两静态网站工作流也已全文核对成功，未浏览器/部署。beta.41无新安装包，beta.40包保原13eedad9身份。完整公网B5b外部验证仍待，不把保存入口或格式校验称公网可用。

A2首产品源`f308bfcd` / [CI42392877229](https://github.com/ForceMind/MyAPI/actions/runs/42392877229)虽整体success（11成功/1浏览器真实API跳过，18414行及11个checkout亲读；A2三库20叶场景、CLI181、Native105、前端3452通过），但最终命令核对发现make test排除root main，新增5个主程序Test尚未执行，故不提前称A2完成。本次仅CI增加根目录定向入口和这两份交接，不改产品/断言、不重升beta.42；按后继精确SHA重读完整CI和主程序专项，详情见TASKS最新节。

本轮沿PLAN_PHASE2 A2，复用已有账务/登录/安装来源保护：新model只读facts、service配置兼容判定、main迁移前Lite门禁及独立`--edition-check=lite --json`，CLI `doctor --target-edition lite`与普通up/upgrade/installer实际容器来源核对。只读flag先于普通初始化，不启动DB迁移、日志、Redis、HTTP或worker；未知保null与不可确认，不自动改订单/密码/绑定或切版。配置密码/Passkey候选不等于登录已验证；正常Full路径与现有同版升级/初装规则保留。原金额预检/R4不改，不新开BUG专项；详细范围、分工、严格门禁和历史证据集中[TASKS最新节](../TASKS.md)。

当前为源码候选，三库专属与完整CI必须按最终SHA读结果，不提前称完成。不新增页面或重画现有设计，本机仅源码/格式/轻语法，无依赖安装/项目编译测试/Docker/浏览器/产物下载；无生产/真实供应商/模型/main/tag/GHCR/NPM或部署。全部版本计划仍未完成，后续A/B阶段与统一质量保留。下文B5b1/B5a“当前候选”等为历史，不覆盖本节。


**2026-11-07当前：B5a已完成源码及双平台非浏览器打包，继续B5b1已有HTTPS反代向导，beta.41候选。** dev/`13eedad93b365f1a00f45da27faf05e18409af9d` / [完整CI42379188640](https://github.com/ForceMind/MyAPI/actions/runs/42379188640) attempt1 success：10成功/1浏览器真实API跳过，16195行全部日志、步骤与10个checkout已亲读；前端3452/3452、Native59/59/0skip及根/独立relaykit/386/三库/全部既有race通过。该SHA的[macOS42379249054](https://github.com/ForceMind/MyAPI/actions/runs/42379249054)和[Windows42379624002](https://github.com/ForceMind/MyAPI/actions/runs/42379624002)均成功，分别arm64 DMG+ZIP、x64 NSIS+portable；两平台Native59/59/0skip、完整1381/1400行日志与实际源码/版本/minimal身份均已核对，release跳过。包链接、摘要、失效时间和历史失败边界集中于[TASKS最新节](../TASKS.md)。beta.40包始终绑定13eedad9，不能重标为本批beta.41。

B5b1已先出[效果图](../ui-design-v2/screenshots/desktop-public-access-concept-20261107.png)，再细化既有desktop-tray两SVG/单对象/article，仍329视图，其余328保持。候选实现四步已有HTTPS反代向导：真实监听与用户声明分开、确认保存/清除固定本地入口、准确复制已存/v1并复用本机控制台选Key，始终显示用户提供/未验证；原服务/权限/确认/数据与LAN/public-bind门禁保留。不自动改监听/反代/防火墙或外部设施，不读Key、不发模型/外部探测。源码候选按最终SHA读取自己的完整CI；当前不提前称验收，未替代完整B5b外部验证或其余版本计划。

本机无依赖安装/项目测试构建/lint/typecheck/Docker/浏览器/CI构件下载；无生产/服务器/真实供应商模型/main/tag/GHCR/NPM/部署，自动更新关闭。浏览器、实际安装/托盘与公网均未验证；R4保持关闭，历史BUG到版本功能后统一处理。下文B5a/M2“当前候选”等保留为历史，不覆盖本节。


**2026-11-07当前：UI-M2已完整源码CI通过，进入B5a Desktop，beta.40候选。** dev/`4601139a` / [CI42367969543](https://github.com/ForceMind/MyAPI/actions/runs/42367969543) attempt1 success：10成功/1浏览器真实API跳过，15918行完整执行日志、步骤与10个checkout已亲读，失败/race标记0；前端3452/3452、节点5/5、真实路由13/13及根/独立relaykit/386/race/三库等过。M2模型保存配置展开、0/未知、routing原页及严格返回合同已源码交付；浏览器未验证，非三版本全量完成。R4继续关闭，其余历史BUG没有扩展。

B5a先做[本机服务效果图](../ui-design-v2/screenshots/desktop-service-concept-20261107.png)与既有desktop-tray两SVG，再实现独立本地服务面板/托盘双语/owned-child controller/严格file IPC和构建对齐；旧HTTP preload不加服务权限，旧数据/密钥/显式SQLite路径与LAN/private门禁保留。关窗、仅停止、退出分开，停止未知不得假停/重启第二进程。当前候选未验收，完整CI/Node VM与GHA合成child、macOS再Windows无发布构建都按最终精确SHA读取；不启动Electron GUI或浏览器，不把mock当实机托盘证明。细节、分工、必要文件、严格门禁和剩余项集中于[TASKS最新节](../TASKS.md)。

B5a不等于B5：独立公网向导B5b仍待，当前公网仅未配置/未验证说明，不自动开端口/防火墙/NAT或选择第三方费用；B3/B4/B6/B7及结构/质量仍继续。无本机依赖安装/项目测试构建/lint/typecheck/Docker/浏览器/CI产物下载，无生产/服务器/真实上游/main/tag/GHCR/NPM/部署/签名操作；自动更新保持关闭，已部署beta.36不变。


**2026-11-07当前主线：UI-M1源码交付已完整CI通过，续做M2 Full节点工具，beta.39候选。** M1真实源码dev/`de4ee4d2` / [CI42362321291](https://github.com/ForceMind/MyAPI/actions/runs/42362321291) attempt1 success：10成功/1浏览器真实API跳过，16542行完整执行日志/步骤与10个checkout已亲读，失败/race标记0；前端3434/3434、首页44/44、平台流程16/16及根/独立relaykit/386/race/三库等通过。三条新增首页返回场景在专项/全量均明确PASS，先前夹具/误判过程保留在TASKS，不把取消算绿。R4仍关闭，其余历史BUG没有扩展审查。

M2沿同一效果图与overview两张既有线稿，候选增加Full保存模型计数展开、优先级/权重0与未知、同ID routing快捷入口；保筛选/权限/手机和准确返回，旧详情编辑/确认复用，首页没有新API、密钥读取、供应商请求或写入。Lite保持M1，Desktop原生控制仍B5；当前候选未验收，按最终提交精确SHA读取完整CI。线稿仍329视图，仅一个对象/article和两SVG增量；具体文件、验收和剩余范围集中在[TASKS最新节](../TASKS.md)。

构建测试仅Actions，不在本机安装依赖、项目测试/构建/typecheck/lint/Docker/浏览器或下载CI产物；只有源码与格式/JSON/XML轻检查。无生产/服务器/真实上游模型/发布/main，已部署beta.36不变；浏览器未验证。持续Goal仍覆盖完整三版本计划，不能把本批当全部版本完成。


**2026-11-07当前主线：R4已通过三库及完整CI，进入三版本首页/接入增量，beta.38候选。** 基线dev/`09be9f7a` / [CI42355744255](https://github.com/ForceMind/MyAPI/actions/runs/42355744255) attempt1 success，全部16517行执行日志、步骤与10个checkout已亲读，10成功/1浏览器真实API跳过，前端3417/3417及根/独立relaykit/386/race/三库门禁过。R4三库12/12/Go exit0，原断言保留，专项关闭；不再追其它历史BUG，持续Goal仍覆盖完整Full/Lite/Desktop计划。

本轮沿已入仓效果图，细化既有overview/connections/key-delivery三视图6SVG，目录329对象与其它326对象保持；候选首页实现Full紧凑中性核心、Lite三任务+真实BaseURL/有限保存窗口摘要/高级统计键盘展开，失败/未知/风险保外显，准确请求返回保URL筛选/滚动/焦点。已有管理/交付页复用，Desktop只已有关窗/托盘引导，原生控制仍属B5；不把设计图当已实现或视觉验证。当前源码/版本/i18n与交接同批提交，完整范围/剩余清单集中于[TASKS最新节](../TASKS.md)，最终按该提交精确SHA读取自己的完整CI，不提前称完成。

没有本机依赖安装、项目测试/构建/typecheck/lint/Docker/浏览器或CI产物下载；只源码写入与格式/JSON/XML轻检查。无生产/服务器/真实上游模型/发布/main操作。beta.38仅候选，已部署beta.36不变；浏览器未验证。


**2026-11-07最新：R4修复的三库目标已真实转绿，beta.37候选；最终交付还须完整CI回读。** 产品源码`2795b70c672613cebd5e8f68be29474d98b578c1` / [三库专项42354605593](https://github.com/ForceMind/MyAPI/actions/runs/42354605593) attempt1 success，全部1447行日志/步骤/checkout与完整报告已亲读：SQLite3.50.4、MySQL5.7.44、PostgreSQL9.6.24的12case全部pass、Go exit0；合法扣额后启动金额预检现通过，非法负收费拒绝、幂等与预检只读对照保留。仅修改金额预检及对应测试，新增38个边界场景随完整CI验证；原R4断言与checker未改，报告固定product_fixed=false不作生产整体证明。从代码看窄例外要求字节精确direct_token/token/direct、requested=applied非零且均在原signed单笔界内；NULL/缺失/未知身份、越界继续原拦截，旧非负历史表兼容。

版本与分发示例已按既有体系同步beta.37，没有发布镜像或更新生产。三库绿、构件身份与本批范围集中在[TASKS最新节](../TASKS.md)；本批最终交付须按最后提交精确SHA亲读完整CI，不以首推42354593006的进行中或取消算绿。所有项目构建测试在Actions，本机无依赖安装、构建测试、Docker、浏览器或产物下载，无服务器/真实模型操作。下一主线已给[三版本首页概念效果预览](../ui-design-v2/screenshots/three-editions-home-concept-20261107.png)，这是imagegen示例设计，未改产品UI，非实机截图/视觉验收；后续顺序沿TASKS，不另建状态体系。

**维护者已要求修完此BUG回版本主线，停止扩展找BUG。** R1–R3/R5–R8保留历史待办，到版本计划完成后统一质量阶段处理，不顺带取证/修复。沿已确认方向3“流向图”与Full/Lite/Desktop计划继续，复用现有成果，设计按“效果图→线稿→实现→验收”；先展示当前迭代的任务入口和版本差异，不重建已完成页面，也不把尚未浏览器验证的UI称视觉验收。小白交互与全部功能/权限保留。






**2026-11-07最新：R4三库合成已复现，产品逻辑未修。** 维护者确认先Actions合成取证，再确定最小修复范围；新增专项/测试/报告checker，无产品代码变化。真实专项源码`5455efdfdad872e154149f47ebeb4822fbfb3c36` / [Actions42346062834](https://github.com/ForceMind/MyAPI/actions/runs/42346062834) attempt1 success，主会话亲读1445行完整日志、步骤/checkout与完整JSON：SQLite3.50.4/MySQL5.7.44/PostgreSQL9.6.24均复现。12case中3个真实合法扣减NoError红、9对照绿，所有基线/幂等/数据不变控制成立；Go exit1保留，evidence_valid=true不等于修好，product_fixed=false。

小白结论：正常扣100后Key从500剩400、已用100都正确，重复同key不多扣；错误出在随后启动金额检查，把正常的负增量记录当非法负收费拒绝。只关闭测试连接后调用真实预检，没有完整服务/容器重启、没有查生产writer状态，不认定线上已触发。正常增加额度/普通预扣结算/非法负收费拒绝对照均过，预检不改三库行或SQLite字节。

[完整证据与最小修复方案](../TASKS.md)保持单一记录：拟仅细分`model/quota_amount_preflight.go`的回执类型金额规则并补测试，普通负charge/越界/未知或缺类型负记录仍拒绝，不能普遍放宽为signed；产品修改尚待维护者确认。首次6f4bd971 workflow因上下文误用422、42345893786=0 jobs failure已保留，修5455efdf仅调整step env；被替代主CI取消不计绿，收尾文档提交仍读自身完整CI。构件13563123017的摘要/有效期见TASKS，本机未下载。

维护者新增“小白能看懂”作为后续交互验收规则，已写TASKS：结果/下一步先讲人话，读取保存记录与查上游分清，未知不补零，写入不明先查结果不重放，权限/高级功能/返回上下文保留。本轮没有改页面或翻译，也未运行浏览器。本机无依赖/项目构建测试/Docker/产物下载，无生产/服务器/真实模型/供应商、main/tag/GHCR/NPM/部署操作；beta.36镜像身份保持，不能把测试/文档SHA当已修复镜像。

**2026-11-07当前续办：A1剩余只读审查覆盖已收口，未改产品。** 基线dev/eea2634e干净、同步无分歧，[基线完整CI42327110195](https://github.com/ForceMind/MyAPI/actions/runs/42327110195) attempt1仍success（上轮已亲读10份日志与checkout SHA）。维护者明确要求补完剩余账务、工具和部署资产；沿用[architecture-review-v2第三批](../architecture-review-v2.md)，前两批结论不重做。2名gpt-6.1-sol/high只读代理与主会话分工，持久账务/订阅/预算/任务/计价及全部目标资产归档；资产192项F/K/T/I/G明确分级，主会话抽查超过10条关键源码。新增23条账务、16条资产结论与后续门禁；四个A1结构缺口都有交付，测试全文/真实平台/供应商和新反例未验，不称产品全量验收。

优先候选R4是signed direct_token回执与启动amount preflight非负范围的源码差异，已复核创建/扣额/启动调用链，但未在Actions运行重启反例，未查生产writer值。R5退款事实首次未持久化、R6邀请聚合跨库边界、R7桌面构建入口、R8备份提示，以及原R1–R3均保留未复现/未修复。建议下一步先给R4最小Actions三库取证范围，再按证据提修复，禁止普遍放宽金额校验。A2–A6/B3–B7/C1–C3仍分项执行；B1/B2/P1-9/既有Ops不重做，历史死代码/翻译键数量不生成删除授权。

当前仅更新本README、TASKS和现有报告，提交后读自身完整CI，绿灯不替代新候选复现。所有实际构建测试在Actions；本机没有安装依赖、执行项目构建测试/Docker/浏览器或下载产物，无服务器/生产/真实模型/供应商、main/tag/GHCR/NPM/网站操作。beta.36镜像身份和既有部署记录保持，不能把本次文档SHA当镜像来源；下方A1未完成描述均为前两批历史时点。

**2026-11-07当前续办：P2-A1第二批异步恢复与任务账务只读审查已落文档，未改产品。** 基线dev/4e42f493干净、同步无分歧，[完整CI42259867386](https://github.com/ForceMind/MyAPI/actions/runs/42259867386) attempt1仍success（上轮全部日志/checkout已亲读）。维护者“好的，继续按照计划”沿原A1授权继续，主代理独立完成本批源码阅读。既有[architecture-review-v2第二批](../architecture-review-v2.md)补17条文件/行号结论、状态/责任图和明确覆盖：真实系统任务调度、意图/预扣/发送CAS、未知不重发退款、终态证据/人工核对、回执/SQL/缓存/日志投影分层；均标“从代码看”，不是新的运行验收。

R1排队后gate复核、R2日志批次success语义、R3人工审核并发回查差异是3个待合成验证点，不是已复现生产故障；最小反例方案见报告，不改产品、不放宽断言或补零。A1账务/任务其余分支及tools/website/deploy覆盖仍待；全量A1未完成。当前只更新本README、TASKS与既有报告，提交后读自身完整CI，CI通过不证明这3点已复现/修复。没有本机依赖/构建测试/浏览器/Docker/产物下载，没有生产/服务器动作、真实模型/供应商、main/tag/GHCR/NPM操作；下方已部署beta.36精确身份保持，不能重标成这次文档SHA。

**2026-11-07最新：beta.36 Full+SQLite已通过Actions打包验证，服务器任务已回报生产更新成功。** 镜像真实source/head `f46f19c71dbf6954620feb43c01b8d8aa87bb1d5`、tree `9f12fcbf1b544736f973dc96f265644eeaf6ac07`；源完整CI42207405306已通过，[Docker smoke42256473767](https://github.com/ForceMind/MyAPI/actions/runs/42256473767) attempt1 success，2成功/1LAN跳过，api_only=true/run_browser=false/personal=false；全部步骤/2份执行日志/实际checkout与完整20项qualification已亲读，20/20全true，browser=not_run。镜像包[13523545793](https://github.com/ForceMind/MyAPI/actions/runs/42256473767/artifacts/13523545793)、报告[13521909250](https://github.com/ForceMind/MyAPI/actions/runs/42256473767/artifacts/13521909250)；精确config ID、manifest/ZIP摘要和有效期集中在[TASKS最新节](../TASKS.md)，部署不得混用旧包或文档SHA。

维护者已明确回复“授权发送并执行部署”；主聊天已向既有服务器任务发送精确包与边界，并亲读其本轮completed/error=null及11条命令全部exit0（含单次deploy.py和最终readback.py）。服务器任务最终回报：`my-api-beta36-f46f19c7-live`健康，版本/首页/7静态资源、双摘要/5层/RootFS/完整配置、SQLite完整性/外键/账务与日志连续性通过，切换约26秒；原配置和开关保留（缓存会话/正文日志开启、诊断关闭），旧容器/镜像/备份保留，未回灌或重放。完整远端记录在`/root/myapi/docs/evidence/beta36-deployment-20261107/README.md`；它由服务器任务负责，不冒充已提交到本仓库的文档。主聊天未独立读取其全部JSON或现场测量，运行结果按来源明确标记；准确任务turn及证据局限见TASKS最新节。

本轮没有改Docker、装运维服务、开诊断、跑浏览器或发真实模型/供应商请求；工作流附带kit不等于安装授权。本机无依赖/构建测试/Docker/产物下载，无GHCR/NPM/tag/main操作。此后生产动作仍须对应授权，不将本次更新扩为持续运维许可。

P2按原计划推进A1首批只读审查，新增[architecture-review-v2.md](../architecture-review-v2.md)，本次只核对Lite支付回调和仅外部登录账户：11条结论均有文件/行号，均从代码看，没有新行为验证或产品修复。Full→Lite路径/订单与本地登录风险不能混作Full→Full发布阻塞；Pancake保签名/资金门禁。账务/异步恢复及tools/website/deploy其余覆盖仍待，A1整体未完成，不重做已有UI或P1-9。收尾只本README、TASKS与该增量审查文档；接手仍读最新提交自身完整CI；首次交接9f003130/CI42257544099被最终部署结果收尾替代，取消不计完整绿。

**2026-11-06最新：P1-9来源规则对齐已通过源码与完整CI。** 产品代码`e0699bd9730212d3219881c621845d60661a6811` / [完整CI42202296214](https://github.com/ForceMind/MyAPI/actions/runs/42202296214) attempt1 success，10作业成功、1浏览器/真实API跳过；全部步骤、10份执行日志及实际checkout SHA已亲读核对，失败/race标记0。CLI147/147、LAN新增24条预检合同、前端3417/3417，以及根/独立relaykit/386/race/三库/Redis/ClickHouse/分发/Desktop门禁通过；lint26警告0错误。红测9f806f13/CI42201604018先证明12项公网HTTPS被旧CLI错误放行，后续推送使该运行整体取消，不计完整绿。

按维护者“好”授权，仅修CLI受限来源回退和隔离LAN合同：lan/lite拒绝公网HTTP/HTTPS，拒绝前零Docker命令、.env原字节不变，合法本地/私网及Full原规则保留。未改安装器、已有部署配置或镜像/Lite策略，未放宽断言；范围与红绿集中在[TASKS最新节](../TASKS.md)。本轮沿用未发布beta.36候选，UI/正文分段不重做；没有新增镜像包或生产更新。所有构建测试在Actions，本机无依赖/构建测试/浏览器/Docker/产物下载，未动生产/真实模型/main/发布。浏览器和真实部署未验证；接手读最新文档提交自身完整CI，后续镜像另核对真实构建身份。


**2026-11-06最新：原计划3.6完整逐段读取已通过源码完整CI，beta.36候选；浏览器/真实环境未验。** 产品代码31960fd412b81ff5c4a071a72323a7a21382bdac / [完整CI42160794199](https://github.com/ForceMind/MyAPI/actions/runs/42160794199) attempt1 success，10作业成功/1浏览器与真实API跳过，全部步骤及10份原始执行日志已亲读，实际checkout SHA一致、失败/race标记0。前端419文件3417/3417、分段专项65/65、日志/返回483/483，同步/构建/types/lint过（26警告0错误）；根/独立relaykit/原生386/两模块全量/全部既有race、三库/Redis/ClickHouse/分发/Desktop通过。

3.6按维护者“继续按原来的计划进行”实施：同原AdminAuth+DisableCache新增只读segments GET，每段解码正文最多1MiB（base64/JSON表示有开销），decimal offset不丢精度；同目标记录和actor/SID版本绑定、两遍复核，不整段拼接、不全量前端累加/下载。支持前后/首段/字节跳转、同part预览切换与关闭恢复状态/焦点，返回后仅明确动作恢复位置。UTF8/base64、缺失/null/0、损坏/过期、同inode同长度中途改写、权限/关闭/身份变化与当前GET正常续期均经Actions验证。旧collector裁切后标记丢失已先红复现再最小修正；旧预览及16MiB/SSE结构化局部搜索保留，不推定生成成功、缓存命中、用量或账务。

完整红绿、字段/错误码、文件范围和总账见[TASKS最新节](../TASKS.md)。纯测试5cb71ede/CI42154060719先复现flag假false/新route404/缺UI入口，旧3363例仍过；首产品a529d61e仅单子节点Fragment lint错误，修正后才有最终绿。官网静态42160115031/静态打包42160115101已读成功、绑定a529的相同官网内容，不替代主CI或浏览器证明。

已批准UI第0–8步的源码/非浏览器部分现已收口，77项总账继续区分复用/源码/规则，不把数量当视觉验收。下方beta.35“3.6待契约”是历史。浏览器、中英明暗/宽度/弹窗实际渲染、真实认证/供应商/支付/生产、真实大日志性能与后续P2/独立质量/七语言母语仍分别待验或待办；common JSON元数据64层/5万节点边界保留。未知付款跨硬刷新强恢复的旧边界未变。本轮只有dev源码，没有beta.36镜像发布、合main、生产/诊断开关或真实模型请求；本机无依赖/构建测试/浏览器/Docker/产物下载。收尾仅现有TASKS、本README与线稿说明，产品代码截至31960fd4；接手读最新文档提交自身完整CI，未来镜像核对其真实构建身份。

**2026-11-06 UI 整体衔接与精简已完成本批源码/非浏览器收口，候选beta.35；未整体验收。** 产品代码`63ac3acb4600b77c8e4a557508b216265eb59d98` / [完整CI42099102382](https://github.com/ForceMind/MyAPI/actions/runs/42099102382) attempt1 success：10作业成功、1浏览器/真实API跳过，全部步骤与10份原始执行日志已亲读；各作业实际checkout SHA精确一致，失败/race标记0。前端416文件3363/3363、同步/构建/types/lint（24警告0错误），根/独立relaykit、原生/386、全部既有race、三库/Redis/ClickHouse/分发/Desktop通过。第1步`46d786c2` / CI42077445265完整success也保留，不重做；详细功能总账、实际删除/合并/保留映射及红绿过程集中在[TASKS最新节](../TASKS.md)。

维护者已确认第0–8步总计划，沿原329视图线稿连续实施。新卡片/真实表格/详情共用权重/优先级，/connections卡片、/channels真实表格，旧卡片与内层切换迁移后删除；Key期限、准确创建ID交接、唯一复制/导入、允许手填模型和地址闭环；请求→Key/连接→返回保原tab、筛选/OnlyMine/滚动/焦点；账号刷新不借别的对象；价格/用量/成功率/榜单缺失不伪零、不生成虚假限流；钱包/订阅/系统信息保身份隔离、精确金额、原确认和不重放。当前法务状态未确认时不派发认证，订单失败同时保任务语义及真实原因。只删除职责已完整迁移的旧channel-card、无引用旧日期控件及重复展示入口，不删业务/字段/数据库。

**beta.35当时边界（3.6已在上文beta.36补齐）：** 3.6完整逐段正文读取待后端契约方案；上屏正文仍1MiB预览（原始复制含已加载内容），明确读取最多16MiB并用于扩展SSE解析/搜索，不能称任意原文都完整可读。API取消上限的0参数不用，现详情无准确原文件映射，不猜文件。浏览器仍须单独授权，中英文/明暗/宽度/弹窗的视觉与交互未验证；真实认证设备、供应商、支付和生产亦未验证。未知付款锁仅当前actor+SID的SPA内存，跨硬刷新/新会话/新tab强恢复未实现；历史GET不自动解锁，原有同request_id/同code的明确业务恢复保留，不冒充已取消或已恢复。

本批只在dev；没有发布beta.35镜像、合main、生产更新或真实模型请求。本机无依赖安装、构建测试、Docker或产物下载；七locale键同步，实际新增文案只要求en/zh，其余五语言英文回填。收尾仅TASKS与本README，产品代码截至63ac3acb；接手读取最新文档提交自身完整CI。未来打包/部署须另按实际构建SHA/CI和镜像身份核验，不能把旧beta.34等镜像与本批UI混用。下方部署记录属于各自历史范围，不代表本轮生产授权或最新服务器状态；P2、完整视觉/母语与独立质量审查沿原待办。

**2026-11-05 beta.34 已在 Actions 打包验收并交接服务器先给方案，尚未授权生产更新。** 镜像真实构建源码 `08e44520a0958711c96321bf8804d062880783e1` / 完整CI41975976001 success；[Docker smoke41980838279](https://github.com/ForceMind/MyAPI/actions/runs/41980838279) attempt1 success，Full+SQLite、linux/amd64、api_only=true/run_browser=false/personal=false，2作业成功/1LAN安装跳过，报告20/20全true，全部步骤及原始日志已读。鉴权、合成用量/权限、7静态资产HTTP、原容器重启及同镜像SQLite/WAL恢复通过；browser=not_run，不代表生产兼容性或真实供应商验收。镜像包[13394106401](https://github.com/ForceMind/MyAPI/actions/runs/41980838279/artifacts/13394106401)与报告[13393727830](https://github.com/ForceMind/MyAPI/actions/runs/41980838279/artifacts/13393727830)有效至11月12日，完整SHA/ZIP摘要/精确时间见[TASKS最新节](../TASKS.md)。

已向现有服务器任务「查看状态并更新部署版本」发送完整身份和本轮仅预检/方案边界：维护者确认前不下载/加载镜像、不写备份/配置、不改或启停容器/服务，不装运维kit、不改Docker、不重标tag或放宽身份门禁。该任务上次beta.33因containerd/OCI loaded ID与config ID不同停止，未部署；不可沿用beta.31等价授权或把Actions成功当生产兼容。目标app ID须精确为 `sha256:03474e78120630f20aaf9ba3ec5522858633d02be3bfc0bf471a115c6f6dba5a`；未来获准切换须保全部配置/开关和当时最新账务，故障保全不回灌旧快照、不重放。工作流附带kit不等于本次安装授权。本机无依赖/构建测试/Docker/产物下载，无浏览器/真实模型/生产/发布/main操作；收尾只两份文档，镜像始终绑定08e44520/41980838279，接手读取收尾提交自身CI。

服务器任务已提交方案并等待维护者确认。其只读回报现网beta.31仍健康，未下载/加载新包、未改生产；确认后先保持旧服务运行完成严格身份核验，通过才排空并备份最新SQLite/WAL/配置/日志，再以最新数据副本单次切换并只读验收。任何加载ID不符即停，containerd兼容性目前未证明；新增账务不自动回灌旧快照，具体方案及服务器估算见TASKS最新节。本消息和历史beta.33授权都不构成执行许可。

**2026-11-05 连接能力与 Key 客户端配置已通过完整源码 CI，候选 beta.34。** 应用 `a3ad44acaf843e40f84493730c23ab2e0d0c6268` / [CI41972253884](https://github.com/ForceMind/MyAPI/actions/runs/41972253884) attempt1 success，10作业成功/1浏览器与真实API作业跳过，全部步骤及执行作业原始日志已读。前端399文件3130/3130，Key交付56、保存证据38、原Key420/连接268/日志410均通过；同步/构建/types/lint通过（24警告0错误）；根模块/独立relaykit、原生/386、全部既有race与三库/Redis/ClickHouse/分发/Desktop通过。红绿、范围及必要修正集中在[TASKS最新节](../TASKS.md)。

连接卡片/表格/详情复用保存状态，余额查询与原生窗口分开：有效自定义配置缺BalanceRoute为unsupported/quota_not_configured，坏配置和真实失败不改成功、不改历史。保存证据核验完整性，超过2000系列或元数据不足明确“不完整”，保已读故障，未知不补零；表格必须明确点击读取，进入/切actor或ID/返回不自动读重证据，卡片原只读保存刷新保留。Key交付串起地址/候选/复制/原CC导入，按显式限制筛选且保手输ID；空/null限制保守拒绝，目录失败保真实错误/重试和已打开草稿，展示与实际导出地址一致，凭据仅明确操作读取。原字段/权限/确认/返回上下文与不重放断言保留，未改转发、计费或数据库结构。

本批沿既有线稿，不新增路由或重做页面；新增33键en/zh、其余五语言英文回填。所有依赖/构建/测试只在Actions，浏览器、真实尺寸与交互尚未验证；本机没有安装依赖、构建测试、Docker或产物下载。未动生产/运维服务/实际配置，未发真实模型请求，未合main或发布GHCR/NPM/tag，也没有新服务器镜像。收尾仅两份文档，应用仍绑定a3ad44ac；接手读取最新文档提交自身CI，不能把文档SHA当镜像身份。下方beta.33运维及“无查询能力策略待办”为其历史范围，本次仅修上述已确认边界，其余供应商查询能力仍不能凭类型或历史失败猜测。

**2026-11-05 独立运维真实验收已通过，等待最后文档/日志提交完整CI。** 服务bc669df6 / [真实Ops41900763817](https://github.com/ForceMind/MyAPI/actions/runs/41900763817) attempt1 success已读全部步骤：真实TLS、GitHub制品身份、Docker Full SQLite切换、配置/开关、WAL备份、新增17 units、daemon重启/桥接、错误身份拒绝、SIGKILL冻结、启动后故障保账务和不重放均有严格断言。应用/通用镜像仍绑定0489f1c2、完整CI41892349765与Full包41895639097；服务测试提交不是镜像SHA。精确证据见[TASKS](../TASKS.md)最新节。后续仅安全报告日志与交接，自身完整CI通过才结束本批。没有生产安装/升级、真实模型/供应商请求、浏览器、本机依赖/构建测试/Docker/产物下载、GHCR/NPM/tag/main操作。首次服务器安装更新另行确认。

**2026-11-05 第二批独立运维候选 beta.33。** 基线0489f1c2 / CI41892349765完整success已亲读，10作业成功/1浏览器跳过；前端3084/3084、Node运维31/MCP11、全部既有后端/三库/独立relaykit/386/race通过。Full SQLite41895639097已成功，绑定同0489与精确镜像，只作为独立Ops真实测试目标；后续服务/测试小修不把此包重标为新SHA。独立Docker/TLS/SIGKILL/新增账务验收仍需手动operations-smoke.yml实际跑，未完成前不称运维交付验证完成，更不称已部署。完整权限/审查修正/制品身份与CI过程集中在[TASKS](../TASKS.md)最新节；操作与安装合同见[REMOTE_MANAGEMENT](../../../REMOTE_MANAGEMENT.md)。全部本机安装/构建/测试/浏览器/Docker/产物下载与生产/真实模型调用仍禁止；当前仅实现与Actions验收授权，首次服务器安装/更新另行确认。


**2026-11-05 管理 Key 与远程工具新增批次。** 维护者已批准第一批实现与dev推送；操作范围、两轮审查修正、首轮CI证据和最终源码验收要求集中在[TASKS](../TASKS.md)最前节。候选版本beta.32，第一批为独立管理凭据、个人资料入口和固定MCP工具目录；不包含服务器升级执行。首轮cd14e6d8 / CI41867247766仅实例大整数精度断言失败，其余9作业成功、1浏览器作业跳过；三库管理Key与工具通过。修正与新增面板必须读取其对应源码的完整CI，不能拿此前beta.31的全绿或首轮局部通过代替。产品合同、接入方式与第二批**尚未实施**的升级方案见[REMOTE_MANAGEMENT](../../../REMOTE_MANAGEMENT.md)。所有构建测试仅Actions，本机无依赖安装/构建测试/浏览器/Docker/产物下载，不动生产、不发真实模型请求。下方UI历史全绿仍有效，但不是新增管理功能的验收证明。


**2026-11-03 本轮UI源码与完整CI收口，最新应用0c51b733 / beta.31。** 应用 `0c51b733a1e10db49329ac2117624a39c0d6e707` / [CI41655135543](https://github.com/ForceMind/MyAPI/actions/runs/41655135543) attempt1 success，10作业成功/1浏览器与真实API作业跳过；全部作业/步骤及前后端原始日志已亲读。模型来源/弹窗23、钱包/权限/OAuth42、凭据/预算/分组49、设置795、资金315、模型175、公开35、账号85、Key391、连接251、日志410，全量392文件3017/3017通过；同步/构建/早期及构建后types/lint通过（24警告0错误）。根模块/独立relaykit/原生386/全部既有race/三库/Redis/ClickHouse/分发/Desktop通过，38618父项/55条/5包0skip/fail，后端失败/race标记0。

模型来源已先在b5cf0c6a / CI41642659748完整绿：去掉全局目录/前缀Fill，按当前渠道明确获取，目录绑定ID/参数/会话/权限，保手输、旧ID、预设原合并和映射；普通编辑改连接需先保存/恢复，不暗用旧连接或读Key。真实供应商当前返回哪些最新模型没有请求验证，不承诺真实缓存命中。本轮用户订阅/部署详情和后续8处钱包、权限/绑定、分配访问、OAuth、凭据/预算/用量说明、分组关系均沿既有线稿收口；12个既有视图24SVG更新，仍329视图/658SVG/66路由，不把视图数当新增路由或视觉验收。具体源/测试、所有红绿与必要修正在TASKS最新节。

自审和交叉只读审查补护包括：换渠道同地址掩码不混目录、外部关闭不自动获取、同actor撤权禁旧结果；确认关闭生命周期和准确对象回焦；未知额度/价格/日期不伪0，已知字段不因另一字段未知丢失；坏JSON可见且原文/保存准入不变；未知目录或非Root资料保存不发空权限矩阵，原Root资格/normalize/元数据准入保持。原转发/计费计算/数据库/后端API未改，全部关键断言与nonce/proof/phase/retry边界保留。新增文案共57键en/zh、其余五语言英文回填，不称七语言母语验收。成熟的轮换阶段/CC Switch/默认Bound Only/冲突确认表等保留，未为凑覆盖重做。

浏览器/真实尺寸与滚动尚未验证，全部浏览器依赖/Chromium/真实API作业跳过；官网静态41649572014与静态打包41649572292全部步骤成功，绑定83af4ada，相关官网源码/工作流/package至本应用无差异，未重标记构件。无本机依赖安装/构建测试/工具链/浏览器/Docker/产物下载；本轮未操作生产、实际.env/实例、真实模型或供应商，未发布NPM/GHCR/tag或合main，没有新服务器镜像。后续仅4份最终交接提交，应用源码仍绑定0c51b733；接手读取交接提交自己的完整CI，不能拿文档SHA当镜像。当前UI源码/非浏览器验收清单已收口；浏览器、P2、发布部署与后台无查询能力的采样策略不自动执行。下文“候选待验/最近b5”等为历史取证，不覆盖本节。

**2026-11-03 渠道整页源码收口，最新完整绿 eeb5f0de / beta.29。** 应用 `eeb5f0de0a5ebb8de934834fe0dea44b6bc8479e` / [CI41621188497](https://github.com/ForceMind/MyAPI/actions/runs/41621188497) attempt1 success，10作业成功/1浏览器与真实API作业跳过，全部作业/步骤与前后端原始日志已亲读。渠道/权限37、原连接251、日志410、全量385文件2980/2980通过；同步/构建/types/lint通过（24警告0错误）。根模块/独立relaykit/原生386/全部既有race/三库/Redis/ClickHouse/分发/Desktop通过，38618父项/55条/5包、0skip/fail，后端失败/race标记0。

渠道按库存、额度证据、全部渠道事件、显式路由预览四任务整理；监控/选路/自定义列隔离保存，筛选、手机卡片、已选ID/整标签/全库操作、四区编辑与高级错误定位同步收口。保原字段、权限、敏感确认、URL搜索/返回位置/焦点、未知值及失败可见性；目标渠道无证据不借用其他账户，路由切换不自动提交。32项新增回归及三轮失败/最小修正集中在TASKS，未放宽原断言。线稿329视图/658 SVG/66路由/57模式/205页面源为归属覆盖，非视觉验收。

浏览器/实际尺寸与滚动尚未验证，所有浏览器依赖与Chromium步骤跳过。官网静态检查41615395919/静态打包41615395980全步骤成功，绑定eb06d098；官网源码/工作流/package到本应用无差异，复用证据，未运行官网浏览器。本机仅代码/JSON/XML/Git轻量检查，无依赖安装、构建测试、工具链/浏览器/Docker或产物下载；未发布NPM/GHCR/tag、合main、部署、改实际.env/实例或发真实模型请求。采样能力策略不在本批，不把历史失败改成功。后续仅4份交接提交，应用源码仍绑定eeb5f0de，接手须读取最新交接提交自身完整CI；不得把文档SHA当镜像身份。下文“候选未验”和此前最近绿均为历史取证。

**2026-11-03 信息层级源码收口，最新完整绿e3db228e / beta.28。** 应用 `e3db228e31b62fb0a187ace71d46571ff7baccf9` / [CI41594615317](https://github.com/ForceMind/MyAPI/actions/runs/41594615317) attempt1 success，10作业成功/1浏览器与真实API作业跳过，全部作业/步骤及前后端原始日志已读。认证180、新摘要/展开28、设置/分析/公共790、用户/资金297、模型173、公开35、账号85、Key388、连接221、日志410、全量382文件2948/2948通过；同步/构建/types/lint通过（24警告0错误）。根模块/独立relaykit/原生386/全部既有race/三库/Redis/ClickHouse/分发/Desktop通过，38618父项/55条/5包、0skip/fail，后端失败/race标记0。

已按确认方案先改12视图/24 SVG，后改连接卡片/详情、渠道发现、Key名单/窗口分配与份额、Flow、内容预览、模型目录/榜单的摘要展开。当前故障、跨窗口/身份未确认恢复、超分额、暂停、Unknown、待归因仍外露，明细/草稿/权限/原API与全部关键断言保留。具体17呈现源/14测试文件、20补键、版本模板、取消/定位修正和范围边界集中在TASKS最新节。仅剩4份交接提交，应用源码仍绑定e3db228e，接手须读取交接提交自身完整CI。

浏览器/实际卡片高度与滚动尚未验证；所有浏览器依赖/Chromium跳过，官网只静态绿。没有本机依赖/构建测试/工具链/浏览器/Docker/下载产物，没有发布NPM/GHCR/tag、合main、部署或改实际.env/实例，没有真实模型请求。后台“无额度查询能力”策略仍单列未实施，不以本批UI折叠假装修复采样，也不将历史错误改为已解决。下文信息层级“候选未验”、最近fffb2ef0等均为历史取证，不覆盖本节。

**2026-11-03 新批信息层级收口进行中，尚未产品验收。** 维护者根据连接卡片截图确认模型/分组数量摘要、点击完整展开及同类交互收口，授权持续完成。已先更新12视图/24 SVG线稿并提交69e7dd2f；候选复用BaseUI Disclosure，覆盖连接/渠道/Key窗口、Flow、内容预览、模型目录和榜单，完整清单/跨窗口故障风险修正/原断言保留在TASKS最新节。当前应用绿仍为下文fffb2ef0，候选beta.28未完整CI通过不能部署；后台采样能力策略仍未实施，本批不把未知或真实错误隐藏、补零或改成功。构建测试只Actions，本机无依赖/工具链/浏览器/产物下载，生产/真实模型/发布/main不动。

**2026-11-03 剩余UI源码与非浏览器CI收口，最近完整绿fffb2ef0。** 应用 `fffb2ef0ae3b46c9721896d5c47641e31c2be959` / [完整CI41539150203](https://github.com/ForceMind/MyAPI/actions/runs/41539150203) attempt1 success：10作业成功/1浏览器与真实API作业跳过，全部作业/步骤及前后端原始日志已亲读。认证180、剩余设置/分析/公共786、用户/资金297、模型173、公开33、账号85、Key388、原连接209、日志410、全量378文件2929/2929通过；同步/构建/types/lint通过（21警告0错误）。根模块/独立relaykit/原生386/全部既有race/三库/Redis/ClickHouse/分发/Desktop全部通过；38618父项/55条/5包，0skip/fail，后端失败/race标记0。

UI1–18沿既有线稿与成熟页面收口，完整范围、必要NoReplay、类型/模块修正、每轮失败及fixture纠正集中在[TASKS](../TASKS.md)最新节。326视图/201页面源/54模式/138弹层仅为归属覆盖，浏览器视觉与真实交互未验证；原生Desktop与第三方iframe只保既有边界。46补键en/zh，其他五语言英文回填，不称七语言母语验收。官网两个静态绿/两个浏览器整作业skip证据可复用，源码一致性已核对；官网与主CI浏览器均默认关闭且需显式授权。

候选版本beta.27只同步VERSION/package及三个仓库分发模板；没有发布NPM/GHCR/tag、合main、部署或改运行配置，没有发真实模型请求。本机无依赖安装/构建测试/浏览器/Docker/构件下载。后续仅4份交接提交，应用源码仍绑定fffb2ef0，需读取交接提交自己的完整CI。下文“UI14候选”“UI15–18未验”“最近bed/a085”等均为历史取证，不能覆盖本节。剩余浏览器验收、P2与既有高级配置/特殊组名待办不自动执行，不把本轮说成上线验收。

**2026-11-03 最近完整绿为UI14源码a0854607**：[CI41523884159](https://github.com/ForceMind/MyAPI/actions/runs/41523884159) attempt1 success，10作业成功、1浏览器/真实API作业跳过，全部作业/步骤与前后端原始日志已读。认证/个人资料180/180、全量354文件2658/2658及同步/构建/typecheck/lint通过（18警告0错误）；根模块/独立relaykit/原生386/全部既有race/三库/Redis/ClickHouse/分发/Desktop通过，38618父项/55条/5包、0skip/fail，后端失败/race标记0。精确SHA与各专项在TASKS。后面的bed703最近绿、UI14“候选待验”是历史阶段；当前f6b4f042是剩余UI的测试基线，不作为可部署产品。浏览器、线上与真实供应商未验证。

**剩余UI集中收口尚未验收**：维护者已授权持续完成全部批次，不逐批确认。UI15–18、可达调用NoReplay与共享表单交叉修正已备齐，集中验证以避免重复Actions；具体112生产路径/28测试文件、原载荷与权限不变、46补键、既有版本候选beta.27及全部限制见TASKS。f6b4f042仅测试与CI门禁，不是可部署版本。已有成熟页面与326视图线稿继续复用；浏览器/生产/发布/main仍未授权。当前已验证基线以本节后续实际完整CI证据为准，不以工作区候选或归属覆盖代替验证。

**UI14候选待验**：2e02c062 / CI41523236626专项152通过/28失败原始日志已读；18认证重放、Reset秘密toast、忙状态Escape已有合成红。修复保原协议/Proof/轮换/倒计时/自动与手动copy，19新键及实际Profile卡片/认证UI范围见TASKS。UI15–18/55补护仍WIP，不混入。当前明确最近全绿应用仍bed703aa / CI41518426080，后续测试红与未验源码不得部署。


**2026-11-03 最新完整绿：UI13源码bed703aa。** 源码 `bed703aa3dd037ea01fc3057e1f72c04b722b51c` / [完整CI41518426080](https://github.com/ForceMind/MyAPI/actions/runs/41518426080) attempt1 success：10作业成功、1浏览器/真实API混合作业跳过，全部作业/步骤及前后端原始日志已读。用户/访问策略/资金专项29文件297/297、模型164/164、公开33/33、账号85/85、Key388/388、原连接209/209、日志410/410、全量347文件2585/2585通过；同步/构建/typecheck/lint通过（18警告0错误）。根模块/独立relaykit vet/build、原生/386、两模块全量、既有race、三库/Redis/ClickHouse/分发/Desktop门禁通过；386定向18父项/55条/5包全通过、0跳过，原始后端失败/race标记0。浏览器依赖与全部Chromium跳过；本机未安装依赖、构建测试或下载产物，未改生产/发真实模型与资金请求/发布/main。

主Goal仍进行中，后续UI14–18代码及审查补护是未验证WIP，按TASKS继续、不等逐批确认。下面UI13“候选未验”、最近绿321f等是历史取证阶段；当前以本段、git log和真实CI为准。仅测试提交可能红，不当作可部署源码。


**2026-11-03 UI13候选准备验证**：aceab899 / CI41505306749专项215通过/82失败已读取，37种写入401自动重放及用户草稿/双submit/配额读回问题已取合成证据；兑换workspace8例mock漏了真实query-string URL，已按原合同纠正，不冒称产品红。候选覆盖用户/访问策略/钱包/套餐/兑换，保全部原金额/权限/确认/请求标识与未知恢复；26新键、共享确认壳与各页完整字段/分页/回焦。尚未完整绿，UI14/15代码仍WIP，具体边界在TASKS。最近已完整验证应用仍为下文321f0551，不能部署测试红或未验WIP。


**2026-11-03 最新已完整验证：UI10–12源码321f0551。** 源码 `321f05510d00af45d82da165f4f03475c9bda976` / [完整CI41494046963](https://github.com/ForceMind/MyAPI/actions/runs/41494046963) attempt1 success：10作业成功、1浏览器/真实API混合作业按授权跳过，全部作业/步骤及前后端原始日志已读。模型23文件164/164、公开8文件33/33、账号11文件85/85、Key45文件388/388、原连接19文件209/209、日志47文件410/410、全量334文件2423/2423通过；新增渠道合同在全量中通过，不把原连接专项209误写成新增73项也在专项执行。同步/构建/typecheck/lint通过（17警告0错误）；根模块/独立relaykit vet/build、原生/386、两模块全量、既有race、三库/Redis/ClickHouse/分发/Desktop全部通过。386定向18父项/含子项55条/5包通过、0跳过，原始后端失败/数据竞争标记0。浏览器依赖安装与所有Chromium步骤跳过，未部署、未调用真实模型/供应商，本机无依赖安装/构建测试/产物下载。

全UI主Goal仍进行中，不逐批询问。UI13/14/15后续WIP与此源码隔离，详见TASKS唯一主清单；后续仅测试提交可能红，部署只能参考明确全绿源码。下面“尚未验证”“2dfa最近全绿”等是取证时的历史阶段，当前以本段、git log和实际CI为准。


**2026-11-03 当前候选补充**：UI12全部已列组件已备齐，仍未完整CI通过。4fc48763的Key383通过/5失败为必填标签精确空格；ddffc5c0的模型151通过/3失败证实请求原凭据绑定不满足。必要修正仅把既有前端认证头拦截器同步执行，另补同步弹层实时身份守卫，不改后端/请求正文/全局重试或生产。详细红证据、剩余四弹层与高级编辑器范围、既有未知扩展限制统一见TASKS。UI13仅下一轮WIP，不混入当前验证声明。


**2026-11-03 当前主线：维护者已授权自主完成剩余全部 UI 批次，不再逐批等待确认。** 主清单与边界集中在 [TASKS](../TASKS.md) 最新节；沿用326视图的已有线稿和UI1–9成果，不重新搭建。主目标仍进行中，浏览器未授权，本机不安装依赖/构建测试/下载产物，生产、真实供应商、main和发布不动。

UI10模型缺失/同步/冲突、UI11部署与UI12第一组Key/渠道敏感任务正在联合收口，尚未验证通过。修复前证据：e2521323 / CI41478820059 前端81通过13失败；扩展3c5b68b8 / CI41480666648前端93通过30失败，原始日志已读，详见TASKS。已复现相关写入401重放、预览取消后继续提交、草稿刷新覆盖和删除确认提前关闭；部分布局用例只在新增标签处失败，不把它们写成更深行为已复现。f7d1335e前端2326/2326通过但type/lint失败，已做最小修正；6df65b63的Key原377通过/新增11失败，渠道新合同因前置失败尚未执行。完整证据集中在TASKS。最后已完整验证的应用仍为下文UI9的2dfa732d，不能部署红基线或未验证工作区。



**2026-11-02 最新：供应商创建与预填分组维护源码/完整CI通过**。源码 `2dfa732d1e945d71769838e107e808d8fda00bb1` / [完整CI41452879262](https://github.com/ForceMind/MyAPI/actions/runs/41452879262) attempt1 success：10作业成功、1浏览器混合作业跳过，全部作业/步骤及前后端原始日志已读。13文件75/75维护工具、8文件33/33公开定价、11文件85/85账号、43文件377/377 Key、19文件209/209连接、47文件410/410日志、313文件2250/2250前端全量及同步/构建/typecheck/lint通过（17警告、0错误）；根模块/独立relaykit vet/build、原生/386构建、两模块全量、全部既有race、三库/Redis/ClickHouse/分发/Desktop合同通过。386定向18父项、含子项55条Test记录、5包全通过且0跳过，后端失败/数据竞争标记0。RUN_BROWSER=0，浏览器安装与全部Chromium步骤跳过。收尾仅4份交接，应用源码仍绑定2dfa732d；接手读取最新文档提交自身完整CI，不把文档SHA当镜像源码。维护者授权自主多智能体：2名实现智能体分别负责供应商/预填，主线程集成入口、焦点、四写封装、七语言及全部CI回读。仅可达供应商创建，不新增管理列表/编辑/删除入口；预填桌面手机共用完整条目摘要/操作，保留三类型、独立删除确认、临时草稿、原数组/JSON字符串及false/0，返回保留搜索/页码/焦点。四个实际写封装局部加skipAuthRefresh:true，401不自动重放；供应商重复提交与跨类型草稿均先取真实红证据再修，原载荷/权限不变。原价格编辑器、全局客户端、同步/冲突/缺失与Go/转发/生产未改。27新键en/zh、其余5英文回填。早期红/取消、装饰Spinner名称与测试类型/lint修正集中在TASKS最新节；不放宽断言或时限。本机无依赖安装/构建测试/产物下载，浏览器与线上未验证，不发真实模型请求，不自动打包/发布/部署或合main。


**2026-11-02 最新：后台模型元数据UI源码/完整CI通过**。源码 `6773332e6964a62d66961fe45eb0d7ef0514923d` / [完整CI41413213608](https://github.com/ForceMind/MyAPI/actions/runs/41413213608) attempt1 success：10作业成功、1浏览器混合作业跳过，全部作业/步骤及前后端原始日志已读。7文件38/38后台模型、8文件33/33公开定价、11文件85/85账号、43文件377/377 Key、19文件209/209连接、47文件410/410日志、307文件2213/2213前端全量，以及同步/构建/typecheck/lint通过（17警告、0错误）；根模块/独立relaykit vet/build、原生/386构建、两模块全量、全部既有race、三库/Redis/ClickHouse/分发/Desktop合同通过。386定向18父项、含子项55条Test记录、5包全通过且0跳过，后端失败/数据竞争标记0。RUN_BROWSER=0，浏览器安装与全部Chromium步骤跳过。应用源码仍绑定6773332e；收尾仅4份交接，接手读取最新文档提交自身完整CI，不把文档SHA当镜像源码。沿既有models/model-edit/描述线稿完成列表完整手机字段、共享分页、原批量/删除确认、表单分区导航、全文单滚动与返回焦点；保留全部原字段及Root价格权限。readPricingConfig/onSubmit逐字核对未变，价格换算、写入顺序、确认与高级内部流程不改。详情刷新确实覆盖草稿已取Actions红绿证据，仅加打开任务的首次元数据初始化保护；早期缓存先更新的假阳性和URL默认页码错误期望均明确记录在TASKS最新节，未放宽可达性/字段/权限/时限断言。新增3键en/zh、其他五种英文回填。部署内部流程与已完成公开目录不重做。本机无依赖安装/构建测试/产物下载，浏览器与线上未验证，不改生产、不发真实模型请求、不打包发布部署或合main。


**2026-11-02 最新：模型目录与详情源码/完整CI通过**。源码 `cc78b6a2f03ec7f11e99b371075fd24332a2abc3` / [完整CI41398009702](https://github.com/ForceMind/MyAPI/actions/runs/41398009702) attempt1 success：10作业成功、1浏览器混合作业跳过；已读取全部作业/步骤及前后端原始日志。8文件33/33模型专项、11文件85/85账号窗口、43文件377/377 Key、19文件209/209连接、47文件410/410日志、305文件2204/2204前端全量及同步/构建/typecheck/lint通过（17警告、0错误）；根模块/独立relaykit vet/build、原生/386构建、两模块全量、全部既有竞态、三库/Redis/ClickHouse/分发/Desktop合同通过。386定向18父项、含子项55条Test记录、5包全通过，0跳过；原始后端失败/数据竞争标记为0。RUN_BROWSER=0，浏览器安装和全部Chromium步骤跳过。收尾仅4份交接，应用源码仍绑定cc78b6a2；接手读取最新文档提交自身完整CI，不把文档SHA当镜像源码。沿既有线稿统一目录筛选/分页、身份与价格展示，保留原字段、计算、权限及三页签/返回上下文。真实定价DTO无数字ID与公开返回名含引号/换行两项均有Actions红绿证据，改用模型名及单独DOM标记编码；原名/URL/复制值不变。前轮图标/类型/lint与两次综合分页5000ms超时记录集中在TASKS最新节；最终只拆独立行为测试，45条数据、全部断言和时限不变，未改产品来迁就测试。本机无依赖/构建测试/构件下载，浏览器与线上未验证，不改后端/计费/生产、不发真实模型请求、不自动打包/发布/部署或合main。

**2026-11-02 最新：账号窗口与分额展示源码/完整CI通过**。源码 `04c17b5830076c58dddd6f2998f4d37a647173cf` / [完整CI41338563368](https://github.com/ForceMind/MyAPI/actions/runs/41338563368) attempt1 success：10作业成功、1浏览器混合作业跳过；已读取全部作业/步骤和前后端原始日志。11文件85/85账号窗口/分额专项、43文件377/377 Key专项、19文件209/209连接专项、47文件410/410日志专项、301文件2182/2182前端全量及同步/构建/typecheck/lint通过（16警告、0错误）；根模块/独立relaykit vet/build、原生/386构建、两模块全量、全部既有race/三库/Redis/分发/Desktop通过，386定向18项/5包全通过。RUN_BROWSER=0，浏览器安装与全部Chromium步骤跳过。应用源码仍绑定04c17b58；收尾仅4份交接，接手读取最新文档提交自身完整CI，不把文档SHA当镜像源码。 沿既有线稿补限定返回范围的筛选/统计与稳定返回链路，窗口证据和当前Key分额/估算分区；分额弹层固定标题/动作区、内容单独滚动、关键近似说明始终可读。保留所有字段、确认、百分比精度和写入状态机；同SID降权旧Root读缓存回显已先合成取证、再加角色维度隔离并通过负向用例。前轮名称/可读性/解析/类型/lint及取消记录完整保留在TASKS最新节。本机无依赖/构建测试/构件下载，浏览器和线上未验证；不改后端/计费/生产，不发真实模型请求，不自动打包/发布/部署或合main。

**2026-11-02 追加交互回归已验证**：0060631e / [红证据CI41322661402](https://github.com/ForceMind/MyAPI/actions/runs/41322661402)的合成Key专项372通过、1失败，明确展开凭据后Full API Key内容即消失；新增同一用例还覆盖30秒列表时间刷新后保持展开且不重复读Key。334087de仅将凭据字段改为稳定React框架渲染组件，未改读取协议/状态机/权限；[完整CI41323019462](https://github.com/ForceMind/MyAPI/actions/runs/41323019462) attempt1 success，Key专项373/373、全量2158/2158通过，全部作业/步骤和前后端日志已读。前一07331605 / [CI41318459312](https://github.com/ForceMind/MyAPI/actions/runs/41318459312)全绿仍为事实，但未覆盖该新增状态保持用例，不再作为最终应用基线；8ea2b7a5交接CI41321275381与红证据运行被追加修正替代后终态cancelled，不计全绿。最终应用绑定334087de，收尾仅4份交接，仍读取其自身完整CI；浏览器与线上未验证。

**2026-11-02 最新：API Key工作区最终补修/完整CI通过**。源码 `334087de491eed0ef725f2c8c549487f0ab5fa6e` / [完整CI41323019462](https://github.com/ForceMind/MyAPI/actions/runs/41323019462) attempt1 success：10作业成功、1浏览器混合作业跳过。已读取全部作业/步骤及前后端原始日志：42文件373/373 Key专项、19文件209/209连接专项、47文件410/410日志专项、298文件2158/2158前端全量、同步/构建/typecheck/lint通过（16警告、0错误）；根模块/独立relaykit vet/build、原生/386构建、两模块全量、全部既有race/三库/Redis/分发/Desktop通过，386定向18项/5包全通过。RUN_BROWSER=0，浏览器安装和全部Chromium步骤跳过。收尾仅4份交接，应用源码仍绑定334087de；接手读取最新文档提交自身完整CI，不把文档SHA当镜像源码。 沿已有列表/详情三个页签线稿复用分页和单元格，保留稳定ID选择/手机批量入口/权限/全部高级字段及返回上下文，归组范围/预算分额/交付；菜单不预取完整Key，敏感确认与状态机不改。前两轮fixture与lint问题保持原安全断言已修正，记录集中在TASKS最新节。本机无依赖/构建测试/构件下载，浏览器与线上未验证，不改后端/计费/生产，不发真实模型请求，不自动打包/发布/部署或合main。

**2026-10-31 最新：连接工作区UI源码与完整CI通过**。源码 `d8dbc22e0dfc8d45a08556261d01b92f1ecc01d7` / [完整CI41183238339](https://github.com/ForceMind/MyAPI/actions/runs/41183238339) attempt1 success：10成功、1浏览器混合作业跳过；已读取全部作业/步骤及前后端原始日志。19文件209/209连接专项、47文件408/408日志专项、296文件2126/2126前端全量、同步/构建/typecheck/lint通过（16项既有警告、0错误）；根模块/独立relaykit vet/build、原生/386构建、两模块全量、全部既有竞态/三库/Redis/分发/Desktop通过，386定向18项/5包全通过，无失败或跳过。RUN_BROWSER=0，浏览器安装与全部Chromium步骤跳过。收尾仅4份交接，应用源码仍绑定d8dbc22e；接手读取最新文档提交的完整CI，不能拿文档SHA冒充镜像源码。 已批准的卡片/表格/详情沿用既有线稿接入共享视图、筛选与分页，保留高级表格/标签/批量/四页签/全部字段、权限、返回上下文及显式Save and test；标签计数、一次性焦点、禁用动作区、all语义及最后测试字段已补回归，详细范围/取消记录见TASKS最新节。浏览器与线上未验证，无本机依赖/构建测试/下载，不改后端/计费/生产或发真实模型请求，不自动打包部署或合main。

**2026-10-30 最新：请求详情最终字段补修与完整CI通过**。最终源码 782c0124b6171d001b3cee682830a04a77c8326e / [CI41077332468](https://github.com/ForceMind/MyAPI/actions/runs/41077332468) attempt1 success（10成功、1浏览器跳过），全部作业/步骤与前端日志已读：专项408/408、全量2103/2103、同步/构建/typecheck/lint与根模块/独立relaykit、原生/386、两模块全量、全部既有竞态/三库/Redis/分发/Desktop通过。此前主体41f1c9b6与交接40d7357e也已通过；最终核对发现仅UI预览截断时正文总字节提示少显，已补回并加2MiB回归，不改1MiB上限、完整复制或服务端截断语义。37键、全部既有字段、权限/返回焦点/不重放要求保留；源码和静态待办见TASKS最新节。最终收尾仅4份交接，应用源码仍绑定782c0124，接手读最新文档提交CI。浏览器/视觉/线上未验证，无本机依赖/构建测试/产物下载，未改后端/计费/生产或调用真实模型。

**2026-10-30 最新：请求详情四页签与已存SSE检视源码/完整CI通过**。源码 41f1c9b67dd5ed72d791611798c530d5238bf8c0 / [CI41068500563](https://github.com/ForceMind/MyAPI/actions/runs/41068500563) attempt1 success（10成功、1浏览器作业跳过），全部作业/步骤和前端日志已读：专项407/407、全量2102/2102、同步/构建/typecheck/lint通过；根模块/独立relaykit、原生/386、两模块全量、全部既有竞态/三库/Redis/分发/Desktop通过。沿用已有线稿与两个入口，集中身份/四项结果，诊断分组、正文可读/原文、SSE有界事件搜索展开、调用记录与上游原文分来源；保留旧链接/默认正文/返回筛选页码焦点及全部字段，lookup补raw role隔离，Key面包屑清除旧身份，原管理员门禁/复核确认不变。共享renderer兼容旧弹窗，UTF-8预览<=1MiB且复制保留全部已加载原文，不编造时间/业务成功/缺失用量。37键en/zh，其余5语言英文回填；lint0错误，16项警告详见TASKS。收尾仅4份交接，应用源码仍绑定41f1c9b6，接手读最新文档CI。浏览器/视觉/线上未验证，无本机依赖/构建测试/产物下载，未改后端/计费/生产或调用真实模型。原预算/订阅金额展示口径与旧MIME helpers差异只记静态待办，不自动扩改。

**2026-10-30 最新：UI第二批三个日志列表源码与完整CI通过**。源码 b9a5d85519a1d8be2164d78cfe31c109fc9f4e56 / [CI41041830295](https://github.com/ForceMind/MyAPI/actions/runs/41041830295) attempt1 success（10成功、1浏览器跳过），全部作业/步骤与前端日志已读：专项315/315、全量2046/2046、同步/构建/typecheck/lint通过，根模块/独立relaykit、原生/386、两模块全量、全部既有竞态/三库/Redis/分发/Desktop通过。沿用requests/drawing/tasks线稿，复用单日历/分页，统一草稿后查询、首尾/数字/跳页/20-50-100、手机完整字段与只读入口，事实/HTTP/用量/结算分别呈现。前端allTime布尔状态区分双端清空与首次默认日期，保留日期0、ms/sec、未知/错误与权限隔离；新增9键en/zh，其余5语言英文回填。前两轮专项/fixture/lint问题已修，精确断言保留，红绿记录见TASKS最新节。收尾只改4份交接，应用源码仍绑定b9a5d855；接手读取最新文档提交CI。浏览器未验证，未改后端/账务/生产/发布或真实供应商，无本机依赖/构建测试/产物下载，不称全站UI或视觉验收完成。

**2026-10-30 UI收尾文案修正**：最终自查发现旧键 `This month` 的中文为“本月获得”，新日期预设改用独立 `Current month`（中文“本月”），补齐七语言键，保持四项预设行为断言；本批新增键合计22个。此前源码3e31517e的完整资格验证仍有效；交接提交060c4acd的[完整CI41017482486](https://github.com/ForceMind/MyAPI/actions/runs/41017482486)也已成功（10成功、1浏览器作业跳过）。本次收尾提交还需回读其完整CI，未改其他页面、后端或生产，浏览器未验证。

**2026-10-30 最新：UI首批正文/SSE分页与单日历范围已实现并通过完整CI**。源码 `3e31517e243ac92ab95bbdba3b17eb2c59e404a9` / [手动CI41013409921](https://github.com/ForceMind/MyAPI/actions/runs/41013409921)，run_browser=false、body_ui_baseline=true。固定旧源37450c2a的两项缺陷先按预期失败，恢复候选后分页/日期/返回状态专项78/78、前端全量1974/1974、同步/构建/typecheck/lint通过；完整CI首次success（10成功、1浏览器作业跳过），全部作业/步骤已回读，含根模块/独立relaykit/原生与386构建、两模块全量、既有竞态/三库/Redis/分发等。收尾只改交接，应用源码仍绑定3e31517e，接手读取最新文档CI。提供首尾/数字页/直接跳页、20/50/100条；按history entry恢复已应用筛选/page/pageSize，身份/权限失效清除，有界内存不写URL/storage；同一日历选起止、跨月/预设/秒级时间/取消应用/开放端点与非法时间校验。新增21键en/zh、其余5语言英文回填；必要补齐原Calendar焦点ref。既有线稿/方向3/Logo不重做，未改后端/计费/生产或诊断控制器，不打包部署新镜像；生产上次已核对源码3e6b8cca，不因dev新提交自动更新。浏览器未验证；准确进度见[TASKS](../TASKS.md)及[线稿实现记录](../ui-design-v2/wireframes/README.md)。

**2026-10-30 最新：3e6b8cca已部署；本轮只读取证结束，控制器修复待确认，随后回UI**。生产实际app为已验收源码3e6b8cca（目标config 38b61c5b…，服务器已校验等价的loaded ID c303b3e8…），最终容器healthy、缓存会话开关true、诊断false；本轮只读复核保持该状态。部署当时三阶段9479条消费/9680条日志及各自累计扣费一致、完整性/FK检查通过，使用最新数据、保留旧资源和备份，未恢复旧快照。单次窗口02:51:17—02:51:19约2.5秒、保存挂载日志327字节、自然样本0，不能称缓存命中验收通过。已证控制器以max(累计日志增长,进程自启动wchar)>=80MiB提前关窗；该口径混入非日志写入。退出2与初始化时收到停止信号的运行时路径吻合，但历史信号事件/调用栈及当时计数/PID未保存，仍属推断。详细证据、边界和待确认最小方案见[缓存专项第0节第六轮](CACHE_REVIEW_20261027.md#0-2026-10-29-默认关闭的上游诊断日志)。本轮只改4份交接，不改产品/服务器文件/生产配置，不重开诊断、不发模型请求；推送后读取本次文档CI，镜像仍绑定3e6b8cca。下一批回到已有UI线稿的正文/SSE分页和单日历范围选择，不重画全站，不自动实施或跑浏览器。

**2026-10-30 最新：缓存修复新镜像已在Actions打包验收，生产方案待确认**。源码 `3e6b8cca333194644a8bb2902f662095b407e090` / [完整CI40911707379](https://github.com/ForceMind/MyAPI/actions/runs/40911707379)通过；[Full+SQLite 40924927031](https://github.com/ForceMind/MyAPI/actions/runs/40924927031) attempt1 success，构建/独立加载2作业成功、LAN安装跳过，20项检查全true，browser=not_run。新[镜像包](https://github.com/ForceMind/MyAPI/actions/runs/40924927031/artifacts/12919793136)与[报告](https://github.com/ForceMind/MyAPI/actions/runs/40924927031/artifacts/12919559223)至北京时间11月6日01:51/01:53；准确manifest/app身份在[缓存专项第0节第五轮](CACHE_REVIEW_20261027.md#0-2026-10-29-默认关闭的上游诊断日志)。包内缓存会话开关默认false；将交接服务器任务先提出更新镜像及开启开关的最小方案，维护者针对该方案确认前不得动生产，只拟观察自然流量，不主动模型/采样/凭据刷新。本机未下载构件/安装依赖/构建测试，未发镜像注册表或tag，未部署。收尾只改交接，镜像仍绑定本段源码，接手读取最新文档CI。

**2026-10-30 最新：A/B/C最小修复已通过产品完整CI**。候选 `42a258dfecc8e584a231f6b81955440091a969d1` / [CI40905811752](https://github.com/ForceMind/MyAPI/actions/runs/40905811752) 首次success（10成功、1浏览器作业跳过）；已读全部作业/步骤，两模块测试、独立relaykit、原生/386构建、全部竞态、三库/Redis/分发等通过；前端24/24专项、1917/1917全量、同步/构建/typecheck/lint通过。收尾只改交接文档，应用仍绑定42a258df，接手读取最新文档CI。产品/探针源码 `9fbf640e` 的[对照40905060265](https://github.com/ForceMind/MyAPI/actions/runs/40905060265)成功，后续42a仅工作流/locale顺序/合成夹具修改，后端与对照工具等价。A补usage形状/四态投影及内部计费信封净化，B默认关闭 `MYAPI_CODEX_CHAT_DEFAULT_CACHE_IDENTITY_ENABLED`，C只读保存窗口刷新并区分旧错误/WHAM失败/转发限额。全部验证在Actions；浏览器未验证，未部署/构建新Docker包/改生产/发真实供应商请求，不承诺真实缓存命中。准确证据与边界集中在[缓存专项第0节第四轮](CACHE_REVIEW_20261027.md#0-2026-10-29-默认关闭的上游诊断日志)和[工具说明](../../../../tools/cache-compat-compare/README.md)。

**2026-10-29 最新：缓存身份/usage合成对照已通过，产品方案待确认**。测试/工具源码8f9e533c的[对照40888007112](https://github.com/ForceMind/MyAPI/actions/runs/40888007112)与[完整CI40888007450](https://github.com/ForceMind/MyAPI/actions/runs/40888007450)首次success（常规10成功、1浏览器混合作业跳过）。固定sub2api a3298b46只在runner检出，双方实际实现共用合成输入：MyAPI缺省不补key/session，sub2api稳定补齐且按Key/账号隔离；2种兼容usage形状缓存7在MyAPI变0、Sub2保留7，明确零/未知字段差异也已记录。**本批只测试/工具，不改产品**；另一会话0d9b794a/f0ae4505已保留，生产cd35不代表已含开发分支修复。采样反馈只读发现后台近期正常，连接页把旧限额/error系列统一标失败且缺少自动刷新，未验证浏览器实例。矩阵、报告与待确认最小方案见[缓存专项第0节第三轮](CACHE_REVIEW_20261027.md#0-2026-10-29-默认关闭的上游诊断日志)及[工具说明](../../../../tools/cache-compat-compare/README.md)。收尾只改文档，仍读取最新收尾CI；后续产品修复/生产动作另行确认。

**2026-10-29 空Content-Type采集修正已通过代码CI与镜像验证**：源码 `cd35f867d43b0a42d61500221bb9f99eb457e36a` / [完整CI40846159247](https://github.com/ForceMind/MyAPI/actions/runs/40846159247) 首次success（10成功、1浏览器混合作业跳过），定向13族及空头流式/非流式Chat的8个四状态用例全PASS，无FAIL或DATA RACE。[Full+SQLite40846469827](https://github.com/ForceMind/MyAPI/actions/runs/40846469827)首次success，通用20项全true，browser=not_run；[新镜像包](https://github.com/ForceMind/MyAPI/actions/runs/40846469827/artifacts/12885307002)/[报告](https://github.com/ForceMind/MyAPI/actions/runs/40846469827/artifacts/12884514813)至2026-11-05。产品仅日志观察器16行：空头按已传输完整JSON的显式stream选SSE/JSON，不依赖客户端模式；非空头、未知协议、默认关闭和原断言保留。准确身份与边界见[缓存专项第0节第二轮](CACHE_REVIEW_20261027.md#0-2026-10-29-默认关闭的上游诊断日志)。旧d2b1f664生产窗口的12条原始usage未采集，不是供应商零命中；旧镜像不含修正。本轮只在Actions构建测试，未动生产、未开诊断、未发模型请求，后续部署/窗口另行确认。收尾只改4份文档，镜像继续绑定cd35f867，接手读取最新文档CI，不沿用下方旧包。

**2026-10-29 上游日志取证插单已通过代码CI和镜像验证**：代码 `d2b1f66450364a9299f676bfa519aedc692dc367` / [CI40828494736](https://github.com/ForceMind/MyAPI/actions/runs/40828494736) 首次success（10成功、1浏览器混合作业跳过），新增诊断8族与原会话头4族定向竞态测试全部PASS，无失败或竞态报告。[Full+SQLite镜像验证40828937555](https://github.com/ForceMind/MyAPI/actions/runs/40828937555) 首次success，20项全true，浏览器未验证。[镜像包](https://github.com/ForceMind/MyAPI/actions/runs/40828937555/artifacts/12877962270)与[报告](https://github.com/ForceMind/MyAPI/actions/runs/40828937555/artifacts/12878195602)保留至2026-11-05。新增 `MYAPI_UPSTREAM_DIAGNOSTIC_ENABLED=false` 默认关闭，还须正文日志开启才生效；复用JSONL脱敏/轮转，新增 `upstream_request` 与 `upstream_usage`，按 `request_id + upstream_attempt + channel_id` 关联。新阶段需管理员直接读取JSONL，现有页面/API仍只展示原入口/出口，未改UI。准确镜像身份、字段语义与部署交接见 [缓存专项第0节](CACHE_REVIEW_20261027.md#0-2026-10-29-默认关闭的上游诊断日志)。后续收尾只改交接文档，镜像仍绑定d2b1f664，不重标成文档SHA；接手仍读取最新文档提交CI。本会话未部署、未开启生产开关、未发真实模型请求；本批只补取证，不宣称缓存根因已修。

**2026-10-28 当前转回UI设计，产品实现尚未开始**：维护者要求全站页面/按钮/组件统一设计与合理精简，**每页先画线稿**。当前设计提案在[全站线稿目录](../ui-design-v2/wireframes/index.html)与[说明](../ui-design-v2/wireframes/README.md)：326个页面/分区/交互视图、652张桌面/手机SVG，覆盖66条路由、42个设置分区和54个内部页签/模式映射，含详情页签、安装步骤、弹层与状态，不把视图数写成实际路由数或已实现页数。首份设计提交`88165830`的[CI40682248336](https://github.com/ForceMind/MyAPI/actions/runs/40682248336)首次success（10成功、1个浏览器混合作业跳过），实际只触发CI；后续收尾补充仍须读取自己的完整CI。优先设计正文与SSE直接跳页、每页条数和同一日历选择时间范围；产品代码未改，浏览器未验证，待维护者审阅后分批实施。CLI来源规则后移，UI方向3与Logo不重做。

维护者已单独授权将dev快进合入main，当前两分支基线均为`c916051e`；[main CI40664697561](https://github.com/ForceMind/MyAPI/actions/runs/40664697561)首次success（10成功、1个混合浏览器作业跳过）。**执行偏差必须保留**：main推送还触发了既有[网站浏览器40664697462](https://github.com/ForceMind/MyAPI/actions/runs/40664697462)，Chromium在GitHub执行成功，发现并请求取消时已结束；不能声称该轮完全未跑浏览器。网站显式授权开关尚未落实；此线稿批次只改docs，仍须读取真实CI。后续不因此获得自动合main、发布、部署或真实供应商授权。

**2026-10-28 临时测试部署已验收**：测试源码 `cf6773fdf7c5c1365291cdee06d7b25897fa7e4f` 的 [主CI40640242136](https://github.com/ForceMind/MyAPI/actions/runs/40640242136) 为success（10个作业成功、1个混合浏览器作业按规则跳过）；[Docker smoke 40640591332](https://github.com/ForceMind/MyAPI/actions/runs/40640591332) 为success（Full打包、独立加载验收成功，LAN安装跳过）。Full + SQLite、linux/amd64 报告20项全true，含7个静态资源的HTTP读取、鉴权、合成上游精确用量、原容器重启和SQLite/WAL同版本恢复，`browser=not_run` / 浏览器未验证。镜像ID、manifest SHA-256、镜像包与报告链接在TASKS同名条目，交付物有效期至2026-11-04。其后收尾提交只改文档，不重建镜像；镜像继续绑定cf6773fd，不能重标记成文档提交SHA。全程标准GitHub-hosted Ubuntu runner，本机仅编辑文本，不安装依赖或下载产物，不触碰生产或真实供应商；公开仓库、10GiB缓存上限，不启用付费资源。临时容器清理已成功，不提供常驻测试网址，不代表生产迁移、真实供应商或跨版本回滚验收。原会话头修复基线及历史全绿证据保留；当前不得沿用11/11全执行口径。

维护者已明确批准 **Codex 会话头最小修复**，要求不放宽断言、提交推送 `origin/dev` 后读取完整 CI，构建与测试全部在 GitHub Actions。核心修复 `069f67d7` / [CI 40500636411](https://github.com/ForceMind/MyAPI/actions/runs/40500636411) 与显式头值映射补充 `9795c0f5d4c3cc52beffcebebee1757364f7a3cf` / [CI 40504125721](https://github.com/ForceMind/MyAPI/actions/runs/40504125721) 均已11/11成功，远端已回读。其后的交接提交仅更新文档，接手时仍须核对最新Git与Actions。缓存专项细节和日志节选见 [CACHE_REVIEW_20261027.md](CACHE_REVIEW_20261027.md)。

- **工作区已整理成功**：主检出 `/Volumes/Work/Prive/MyAPI` 本身就是 `dev`。`dev-work`、`fetch-latest-repo-2c038a` 两个嵌套工作区已移除，未删除任何分支、仓库 `.git`，未执行 prune。**不要重跑仓库里的旧整理脚本**；它不是本轮获批加固后执行的临时副本。
- 内置磁盘的两个 Codex 工作区仍登记在仓库中，未操作。维护者删除旧项目后若报工作区错误，由维护者执行 `git -c core.fileMode=false worktree prune`，接手者不要擅自清理。
- **最近产品全绿基线**：`9795c0f5d4c3cc52beffcebebee1757364f7a3cf` / [CI 40504125721](https://github.com/ForceMind/MyAPI/actions/runs/40504125721)，11/11成功，含会话头核心修复与显式值映射补充。`069f67d7` / CI40500636411、`e7eef352` / CI40447186866、`d3beeeef` / CI40284651016 也全绿，下文“5b、5c 未经过 CI”已是历史。
- **修复前红灯基线**：`e8652185be292ad676417a67cee0dee041df5af1`，仅新增 `router/codex_session_headers_test.go`；[CI 40462005121](https://github.com/ForceMind/MyAPI/actions/runs/40462005121) 10/11成功。随后仅改6份文档的 `50bad4db` / [CI 40474459858](https://github.com/ForceMind/MyAPI/actions/runs/40474459858) 仍仅同一测试族的5个子场景失败。
- **当前产品/测试提交**：`9795c0f5`，产品只改 `relay/common/override.go`，测试只补两处现有文件。三个 Codex 会话头默认引用在参数操作前建立，运行时最终映射不补回缺失项；显式覆盖、keep_origin、delete_header 保留，不修改冻结渠道配置。参数操作读取真实客户端值，显式值映射对照已随完整CI通过；原取证断言未改。
- **已修并全绿**：`6392caf9` 修复 Chat → Responses 漏传 `prompt_cache_retention`；[CI 40443871659](https://github.com/ForceMind/MyAPI/actions/runs/40443871659) 11/11 成功，根模块与 relaykit 测试、relaykit 独立构建均通过。先红证据为 `92e81914` / CI 40441341548，合成 Codex 出站预期 `24h`、实际空。
- **修复前已实测**：会话头取证在 5 条路径中收到空的 `Session_id`、`Thread_id`、`X-Codex-Turn-State`：缺缓存键、模型名不匹配默认亲和规则、Chat → Responses、渠道正文直通、全局正文直通。原取证断言及覆盖/删除、隔离、严格门禁、不重放、显式值映射保护已在当前产品提交的完整CI通过。证据是 Actions runner 的回环合成上游，**不是实际缓存命中验证**。
- **重要授权边界**：本次会话头最小修复已获明确批准，无需再次询问同一方案；其他缓存统计疑点、UI返工、部署与真实供应商验证不因此获得授权。不得为绿灯删测试、改为空值期望或放宽门禁。
- **UI 只抽查**：已查看基线构件中的 17 张英文亮色 320/1280 原图，看完已清理；不等于 5b/5c 全量视觉合格。模型/用户表格固定操作列边缘文字和安装向导滚动后品牌有裁切现象，尚需验证横向/纵向滚动可达性，不能直接认定所有现象是产品回归。其余 P1/P2 清单保留。
- 本轮全程未在本机安装依赖、构建、测试、跑浏览器或 Docker；未调用真实供应商、部署、发布、改生产配置。没有后台构建/服务需要接手；临时日志不作为长期证据，证据在仓库摘要与 Actions。

### 接手后先做什么

1. 只读核对主检出为 `dev`、工作区状态、最新提交和 CI；读本文件、缓存专项、OPERATIONS、DIRECTORY_GUIDE、TASKS、PLAN_PHASE2、根与前端 AGENTS。
2. 读取零节所列应用源码、原包、演练与生产回执。文档提交另核对自身 CI。
3. 会话头最小修复已验证，不重做；继续保护显式覆盖和删除、鉴权隔离、严格门禁、不重放。详细实现与验证状态见缓存专项。
4. 按[当前任务清单](../TASKS.md#当前任务清单)选择下一项。视觉验收在取得对应授权后使用 GitHub Actions。


本文件是接手入口。同目录另有：[PROMPT.md](PROMPT.md)（可直接复制给接手 AI 的提示词）、[OPERATIONS.md](OPERATIONS.md)（操作引导）、[DIRECTORY_GUIDE.md](DIRECTORY_GUIDE.md)（目录引导）。

证据标记：**[CI]** 在 GitHub Actions 上实际通过或失败过；**[读码]** 只读了代码或报告，未运行；**[未验证]** 已写入但没有任何运行结果；**[维护者]** 维护者在对话中明确说过。

## 一、项目与目标

- 仓库：`ForceMind/MyAPI`，开发分支 `dev`，稳定分支 `main`。历史“main仍是92fa1182”已由2026-10-28获单独授权的快进合并更新，见零节。只用这两个分支；后续开发仍只推dev，不新建分支、不自动合main、不发布、不部署生产。
- 项目：Go（Gin + GORM）与 React 19（Bun、Rsbuild、Base UI、Tailwind）的 AI API 网关。三个版本：Full 完整版、Lite 个人版、Desktop 本地版（Lite 的桌面形态，默认只开放本机）。定义见 `docs/MYAPI_MASTER_PLAN.md` 第 1、8 节与 `docs/RELEASE_MANIFEST.md` 第 2 节。
- 维护者本批需求原话 **[维护者]**：遵循第一性原理评估整个项目；审查代码结构，精简代码；按项目计划制作完整版、个人版、本地版；保留现有 Logo，整个 UI 重新设计，要易用，PC 与手机都要适配度高；使用设计 skill；部署脚本也要完善。
- 本批起点：维护者给定的已验证基线 `46a39080`（`0.2.0-beta.26` 候选，CI 运行 39943576911 全部通过）。

## 二、维护者的硬性要求（接手者必须遵守）

1. 与维护者的全部对话用简体中文；不用华丽措辞；结论先行。
2. 方案经维护者明确确认后才执行；每一步先说明成功标准与验证方法。
3. 未验证的内容不得写成无标记的断言；未经验证不称"完成"。
4. **构建、测试、浏览器验收全部在 GitHub Actions 上进行，不要占用本机空间** **[维护者]**：不在本机安装依赖、构建、跑浏览器、跑 Docker。本机只读写代码和做不占磁盘的轻量检查。
5. 每一步完成后提交并推送到 `origin/dev` **[维护者]**，推送后读取该提交的 CI 结果。
6. 不合入 `main`；不发布 NPM / GHCR / tag；不部署生产；不改生产配置；不调用真实供应商；不重新压测。这些都需要维护者单独授权。
7. 面板支持简体中文和英文。新增文案用英文键，补齐 en、zh。其余五份词表以英文回填兼容。用户可见选项和核心流程按页首双语方案验收。
8. 子代理默认不用 Fable 模型，只有"生成方案、咨询、审查方案"可以用。一个角色最多一个子代理。子代理的汇报不是已验证事实，要亲自核对。
9. 用户可见的结论格式：每次实质性汇报按"当前完成 / 验证结果 / 审查发现 / 已修复问题 / 剩余任务 / 下一步"六段，小事一段话。

## 三、已完成的工作（按时间顺序，均已推送，除非标注）

### 3.1 评估与精简
- 架构评估报告：`docs/evidence/redesign-20261024/architecture-review.md`（`61e0f877`）。**[读码]** 由 Opus 子代理只读完成，主会话抽查了关键结论；它自己列出的覆盖缺口见第五节。
- 删除 74 个未引用的前端文件与 5 个依赖（`f4d0026c`）、158 个不可达 Go 函数（`ba6a3c41`）**[CI]**。计费相邻的 37 个不可达函数按约定保留。

### 3.2 版本能力与后端
- 后端识别 `lite`（`lan` 为 Legacy 别名），`/api/status` 新增 `product_edition` 与 `capabilities`，Electron 改传 `lite`（`e99d66a9`）**[CI]**。
- 维护者批准的三项门禁变更（`07207713`）**[CI]**：未知 `MYAPI_EDITION` 值拒绝启动（合法值为空、`full`、`lite`、`lan`）；Lite 下补封 `/api/redemption`、`/api/deployments`、Midjourney（`/api/mj`、`/mj`、`/:mode/mj`，后两者由主会话扩展，已告知维护者）；Lite 下只放开 `GET /api/subscription/self`。
- 日志新增可选参数 `result=failed`（`eb08c3f3`）**[CI]**，MySQL 与 PostgreSQL 的测试接入了 CI 的 S1 作业且通过。
- 维护者确认：管理员概览继续读取全部用户的记录（与调用记录页一致）；亮色青色对比度保持不变（遥测填充必须同时显示数值）。

### 3.3 UI 重新设计（方向 3「流向图」）
- 第一版设计（方向 A，工作台加检视器）被维护者否决，其外壳、令牌值、页面布局已被取代。第二版方案与三个可点击样稿：`docs/evidence/redesign-20261024/ui-design-v2/`，维护者选定**方向 3**（`00763936`）。
- 第 1 步 令牌与顶部导航外壳：`b28cf752`、`e59adcdd`、`d57a4d7b`、`f5770baa`，CI 运行 40166671819 **[CI]** 通过。
- 第 2 步 首页流向板：`edf7ae1d`、`cceb4aa5`、`ed45ec3e`，CI 运行 40175849784 **[CI]** 通过。数据口径：24 小时内最近 100 条日志在前端聚合，核心卡总数精确读取；未新增后端接口。
- 第 3 步 Key 列表、Key 对象页、请求页：`67be4186`、`b2607555`、`f3b29ffe`、`20ec63f1`，CI 运行 40187649824 **[CI]** 通过。新地址 `/keys/<id>`、`/keys/<id>/requests/<requestId>`、`/usage-logs/request/<requestId>`，旧 `?inspect=` 重定向。
- 第 4 步 上游卡片网格、连接对象页，加三个收尾项（概览"失败 N"用 `result=failed`、分页按钮手机 44px、Lite 个人资料页"我的订阅"只读卡片）：`1a025f6b`、`ae4a9f63`、`58be988e`，加两个 lint 修复 `bef61f33`、`ead5041f`。CI 运行 40268212418 **[CI]** 通过。
- 第 5a 步 请求区（调用记录、任务、绘图、正文与 SSE、分析）：`1e91109f`、`4605684d`、`8ee0ada6`、`045127e1`、`7cd12762`、`a53973d4`。CI 运行 40271665685：首次失败于"高级维护"浏览器步骤（`window-maintenance` 的"关闭订阅池"对话框 15 秒未隐藏），**只重跑失败作业后通过** **[CI]**。按现有证据判断为偶发，但没有找到根因，见第六节。

### 3.4 部署脚本（第二阶段 B1、B2）
- B1 版本值贯通（`80f9185b`）：`Dockerfile`、`cli/myapi.mjs`、`deploy/install.sh`、`tools/lan/check.mjs` 接受 `lite`（`lan` 为别名），镜像坐标 `ghcr.io/forcemind/myapi-lan` 不变 **[CI]**。
- B2 配置与引导（`cddc648d`）**[CI]**：刷新 `deploy/.env.example`；`myapi init --public-url` 一步生成 `.env`；`myapi doctor` 新增版本值、端口、目录权限、磁盘空间、Docker 与 Compose 版本、访问范围一致性检查。
- 第二阶段计划：`docs/evidence/redesign-20261024/PLAN_PHASE2.md`（`cc2e191d`）。

### 3.5 第 5b、5c 步（交接时未验证，现已通过 CI；视觉未收口）
- 第 5b 步 设置、用户、系统信息、个人资料：`df2b96ba`、`acd53ee5`、`403cca15`、`470d0860`、`6e89abd3` **[未验证]**。
- 第 5c 步 商业（钱包、订阅、兑换码）、认证页、安装向导、公共页与错误页、Playground / 聊天 / 提示词学习、模型目录与账号窗口：`496dafc5`、`5844e5b8`、`107daf1b`、`58d8ce2c`、`5bbf6cb1`、`3ca80983`、`e44f4056`、`c531c0a8`、`e1aad933`、`ad33f977` **[未验证]**。
- 这两批代码当时是在本机没有依赖、不能编译的条件下写的。**2026-10-27 已核对**：`d3beeeef` / CI 40284651016、`6392caf9` / CI 40443871659、`e7eef352` / CI 40447186866 全绿；以上条目的“未验证”是历史写入时状态。当前红灯来自之后新增的会话头取证测试，见零节。

## 四、未完成清单（按优先级）

此节是 2026 年 10 月的历史清单。当前优先级及各版本待验事项见[当前任务清单](../TASKS.md#当前任务清单)。

### P0 立即
1. 已获批准的会话头修复与映射补充 `9795c0f5` 已完整CI全绿，见零节与缓存专项；不重做。不要把历史取证红灯当作5b/5c编译失败，也不要放宽测试。
2. 5b、5c 构建与现有浏览器自动验收已通过；继续用 CI 截图做完整视觉检查（当前只抽查 17 张），核对裁切现象是否可通过正确滚动完整访问，确认真实缺陷后按授权返工。

### P1 UI 收尾
3. 剩余的 lucide 图标迁移到 Hugeicons（维护者已确认统一 Hugeicons，随页面批次迁移；此前统计 279 个文件用 lucide、32 个用 Hugeicons）。必须在 CI 上确认导出名存在。
4. 5b、5c 子代理记录的未做项：
   - `profile/components/personal-profile.tsx` 是生产代码里无引用的死组件，但有测试覆盖，需先迁移测试再删除。
   - 设置页没有共享"危险操作区"组件。
   - 模型目录与账号窗口统计块已由UI第六/七批按返回范围补齐，源码与CI见零节；浏览器未验证。
   - 订阅与兑换码的手机记录没有单测；5c 没有写 README 与截图证据。
5. 已知但没修的界面问题：Lite 版本行在 1280 宽度下于"用量未提供"中间折行；英文计数无单复数；1024 宽度上游节点名被截断；`/channels` 视图切换按钮没有可访问名称；`models-390` 的"更多"按钮 40px 的修复未验证；Key 节点只显示 `#ID` 而非掩码尾号、上游节点没有"测试失败 401"（现有数据不提供）；首页没有"今天 / 7 天"切换；Full 首页核心卡没有"用户 / 分组"摘要；channels 的 toast 文案仍写 "Track progress in System Info"；设置里"Header navigation"的中文"顶部导航"易与控制台顶栏混淆；`personal-console.css` 的 `.pc-card` 依赖运行时可能不存在的 `--radius-card`。
6. 七语言：补 zh-TW、fr、ru、ja、vi 的译文；验证俄语、法语下顶栏导航（1024–1279 宽度需把一项收进"更多"，样稿未验证）；恢复七语言截图验收。`web/src/i18n/locales/_reports` 一直没有重新生成（子代理不能运行同步脚本），在能运行 `bun run i18n:sync` 的环境（注意 exFAT 上要过滤 `._*.json`）重新生成。
7. Desktop 专属界面：首页"本机接入"卡；托盘文案接 i18n（见部署 B5）。
9. **P1-9源码与完整CI通过**：CLI受限版本与安装脚本公网来源规则对齐，e0699bd9 / CI42202296214；详见零节。已有部署配置未修改，浏览器/真实部署未验，不再作为未实施项重做。
8. `tools/` 下不在 CI 里的浏览器脚本（`console-layout-browser.mjs`、`input-policy-browser.mjs`、`tools/quota/token-budget-browser.mjs`）可能依赖旧外壳，需检查；`tools/runtime/personal-browser.test.mjs` 有 5 个基线就存在的失败，不在 CI 里。

### P2 第二阶段（B1/B2已完成，A1只读审查见零节，A2–A6/B3–B7待实施）
9. **A1只读覆盖已收口，见零节与architecture-review-v2第三批**：账务/任务、Lite支付回调/外部登录、tools/website/deploy有覆盖记录与候选。新反例/产品修复/真实验收另列，不重做前两批；790单调用函数与637疑似翻译键是后续A5/A6历史候选，未重测。
10. A2 Lite 降级影响修复（依 A1）；A3 审查并删除 37 个计费相邻不可达函数；A4 分层整理（`controller/channel-billing.go` 约 1.2k 行业务逻辑下沉 `service/`）；A5 内联单调用点短函数；A6 清理前端未用导出（140 + 68）、未引用 UI 原语（约 1,448 行）、未用翻译键。
11. B3 Linux 原生服务（修正 `my-api.service`：行内注释从 systemd 语法看不被支持，未实测；加固；`deploy/install-native.sh`；user service）；B4 `myapi backup` / `myapi restore`；B5 Desktop（托盘 i18n、窗口关闭 / 退出 / 停止服务区分）；B6 容器加固评估（非 root 运行）；B7 中英文部署教程。
12. C1 语言范围及 C2、C3 候选审查与验收已更新，执行条件以[当前执行方案](../PLAN_PHASE2.md#当前执行方案)为准。

### 维护者已确认的小决定（2026-10-26，原话"都按你推荐的"）**[维护者]**
- Docker 的 `docker-build.yml`、`docker-smoke.yml` **暂不改用 `lite` 构建**，保持 `lan` 构建同一个 `myapi-lan` 镜像，等 Lite 镜像坐标落地再一起做（这两个工作流的版本值与 `tools/runtime` 里的镜像包合同绑定，改动会连带改浏览器脚本）。
- 命令行与安装脚本**对齐到安装脚本的更严格规则**：`lan` / `lite` 版本只接受本地或私网来源，拒绝公网 HTTPS 来源。**P1-9已于2026-11-06通过源码与非浏览器验证**：`cli/myapi.mjs`、`cli/test/edition-contract.test.mjs`与`tools/lan/check.mjs`按先红后绿实施，e0699bd9 / CI42202296214。公网HTTP/HTTPS拒绝、零Docker命令和.env字节不变均有合同证据；没有改变已有部署的现有配置。
- 分析页图表前 5 个系列用设计色、其余统一中性灰，**已接受**（用户图、模型图在系列很多时靠图例与悬停提示区分）。
- 另有 5 项原文档遗留决定已按推荐确认（见 `PLAN_PHASE2.md` 第二节）：Lite 镜像坐标保持不变、签名信任根采用 GitHub OIDC / Sigstore 但本阶段不接线、原生安装路径、Desktop 先 macOS 再 Windows、自动更新全部默认关闭。
- 上述既有决定不要重问；**2026-10-27 后续已明确批准 Codex 会话头最小修复**，当前实现与CI状态见零节，不再重复询问同一授权。

## 五、已知覆盖缺口与风险

- 结构评估的缺口（评估报告第 8 节）：账务子系统与任务恢复只读到文件级；三种数据库的实际迁移没有运行验证（CI 的数据库作业覆盖其中一部分）；`tools/` 约 4.2 万行脚本、`website/`、`deploy/` 未评估。
- 全量前端测试在本机（macOS、Node 26）有环境性失败：两个 `credential-*` 存储类用例基线就失败，高负载下 `strict-parameter-selection`、`account-switch`、`handoff-lifecycle` 偶发失败。CI（Linux）上这些都通过，以 CI 为准。
- 子代理的汇报都不是已验证事实。本批里主会话亲自重跑过的验证已在对应 CI 记录中。

## 六、接手后第一轮 CI 变红时的优先排查点

子代理自己列出的最担心处（**[读码]**，未验证）：
- 5b：吸顶保存栏的浏览器断言（"Qualify shared UI" 步骤）；`system-status.test` 里带参数的路由 Link 的 href 断言；设置卡片统一字号覆盖所有分区后的视觉；用户手机记录依赖用量单元格渲染，`personal-status` 的精确文本断言不能出现第二处匹配；个人资料卡片改用默认间距与 h2 后的测试依赖。
- 5c：公共顶栏从 fixed 改为 sticky 并去掉各页 `pt-16`/`pt-20`，320 宽度可能溢出或遮挡；`rounded-card` 与组件自带圆角类经过 `cn()`（tailwind-merge）合并时两者共存的冲突（已修 Skeleton 与 InputGroup 两处）；`--radius-card` 运行时是否存在；订阅与兑换码在 640–1023 宽度的分页与固定高度；充值卡在 320 宽度下标题与按钮并排；提示词学习页改用 `SectionPageLayout` 后的单测。
- 偶发项：`window-maintenance` 的"关闭订阅池"对话框隐藏超时一次，重跑通过。如果再出现，先判断是否为对话框退出动画（`data-ending-style`）未结束，再决定是否改脚本等待方式；不得放宽断言。

## 七、重要约定（避免重复踩坑）

- oxlint 规则 `curly: multi-line`：`if` 的语句体换行时必须加花括号（同一行单语句允许）。这条规则让 CI 红过两次。测试里用 `.querySelector()` 而不是 `.getElementById()`。
- GitHub CI 对同一分支的新推送会取消还没跑完的旧运行，所以攒好几个提交再一起推送；一轮约 30 分钟。
- 修复某个失败前先从 CI 日志找到具体断言和文件，不要凭推断改（本批里一次凭推断改错了位置）。
- 浏览器验收脚本里，"遮挡 / 裁切 / 不可读 / 功能不可达 / 用量未知不补零 / 不重放写入"类断言不得放宽；只有需求确实变了的断言才改，并写明依据。
- 每个提交只含自己的文件（路径限定提交），避免并发会话互相带入暂存内容。
