# Fixed SHA gateway comparison

批准范围为评估分支的 GitHub Actions 对跑。MyAPI 固定为 `e7ccbb7a1231c7430900a113313e6472a17e9432`，官方 sub2api 固定为 `aa5d53fe81509314f371d53e3b3aa6495ac88b00`。提交本身只承载工作流、测试夹具和本记录。Runner 在单独检出中核对两端 SHA，仅注入测试文件。

| 步骤 | 验收条件 | 状态 |
| --- | --- | --- |
| 基线与隔离 | 核对远端 dev、原工作区与索引。评估分支单独检出，现有发布工作流不会因该分支的 push 触发。 | 已核对。 |
| 探针 | 用两假 Codex 凭据和合成输入覆盖 Chat 内容、工具调用及结束顺序，缓存缺失/null/0/正数，首次分配与会话复用，HTTP 503、送出后的上游传输失败及流中截断。 | 两端 Chat 入口及调度专项均已完成。 |
| 运行和收尾 | 两个固定源码的测试作业均结束。记录实际派发序列、缓存客户端值、用量日志口径、权重范围和已知差异，复核原 dev。 | 最终 Actions 两项成功，已回读源码 SHA、测试日志和原 dev。 |

MyAPI 执行已有的真实路由、两账号 SQLite 假上游、用量和亲和测试，补充确定性 80:20 权重边界与首个输出后的故意截断。sub2api 使用官方 handler、转发和调度，注入合成认证上下文、测试仓储、会话缓存和无网络的假上游，记录轻量模式的用量日志。官方调度专项测量实际评分和多会话分布，MyAPI 的 80:20 来自真实权重选择器的确定性边界，两边分别报告。

接手从 Actions 的 `Fixed SHA gateway comparison` 进入。两边分开运行，保留合成日志和各自源码身份。失败按夹具接线、证据不足或产品行为分别记录，工作流成功只说明观察用例和各断言完成。真实 DSH 客户端、模型缓存命中率、余额迁移和现网均在本次测试范围之外。

## 首轮留证

[Actions 47986611171](https://github.com/ForceMind/MyAPI/actions/runs/47986611171) 绑定测试提交 `d2c8f70f5469587053ed53a97b440695169bffff`。

- MyAPI 通过。四态在 SSE 分别为缺失、null、0、8，独立消费日志均一条。503 或响应头前断连只发送 A，转待核对。已输出文本后截断只发送 A。有亲和时两枚 Key 各回到自己的账号。权重选择器的 80:20 抽样边界如预期。
- sub2api 的文本、工具顺序、四态和亲和探针通过。客户端前三种缓存输入均省略字段，8 保留。两枚同组 Key 用相同显式会话均路由到 A，出站身份相互独立。503 与响应头前断连均为 A/B，已输出文本后的断连仅 A。
- 初版 429 夹具持续返回通用限流，实际 120 秒内发起 17 次，原“最多 2 次”断言失败。原运行留证。复验分别覆盖首次收到瞬时 429 后同账号恢复，以及携带明确额度重置的 429 后换账号。两个复验均对派发顺序和最终用量行作精确断言。

## 最终结果

[Actions 47987730185](https://github.com/ForceMind/MyAPI/actions/runs/47987730185) 的两个作业均成功。工作流提交 `1bb036b13ae7713345b5e71ccd77383ea3a9ae76`，日志回读的两个源码 SHA 与本页开头一致。

| 检查 | MyAPI | sub2api |
| --- | --- | --- |
| Chat SSE | 单次派发，文本、工具名、参数、结束原因、用量、`[DONE]` 顺序通过 | 同样通过，记录到 `X-Request-ID` |
| 缓存缺失 / null / 0 / 8 | 下游分别保持缺失 / null / 0 / 8。每请求一条消费记录。 | 下游前三种均缺失，8 保留。轻量模式用量日志分别记 0 / 0 / 0 / 8。 |
| 亲和 | 开启亲和后两枚 Key 各自复用已绑定账号，派发 A/B/A/B。 | 同组、同显式会话值的两枚 Key 都选 A，发往上游的缓存键和会话值彼此独立。修改优先级后新会话选 B。 |
| 不同权重 | 渠道权重 80:20 的确定性区间是 A 0–79、B 80–99。零权重与全零规则均通过。 | 两 OAuth 账号、等负载、32 个固定新会话。优先级评分权重从 0 到 3 时，A/B 从 11/21 变为 24/8。该样本只量化评分的影响。 |
| HTTP 503 / 响应头前断连 | 都只发送 A，并转 `usage_unknown` 待对账。 | 都先发 A、再发 B，对客户端返回 200，只有 B 一条成功用量日志。 |
| 已输出文本后断连 | 只发送 A。 | 只发送 A。 |
| 429 复验 | 基线拒绝夹具派发 A/B。 | 首次瞬时 429 后由 A 恢复，派发 A/A。带明确额度重置的 429 派发 A/B。 |

[MyAPI 日志](https://github.com/ForceMind/MyAPI/actions/runs/47987730185/job/147212167459) · [sub2api 日志](https://github.com/ForceMind/MyAPI/actions/runs/47987730185/job/147212167749)

工作流成功表示观测完成和测试断言通过。直接替换的剩余差距为缓存四态、同组 Key 的会话亲和隔离、渠道配额分流语义、503 与响应头前断连时的派发策略。sub2api 测试从合成认证上下文进入真实 Chat handler，使用测试缓存和轻量模式用量日志，真实 Key 鉴权、真实 DSH 应用、账务迁移和供应商调用属于后续独立验收。原 `dev` 回读为 `67ca558027aff5d03eabc6fcb4652dac983ea740`，索引摘要与建工作树前一致。


## 断连补测

沿用相同的固定源码和评估分支，再补 HTTP 200 响应头已收到、尚无文本时的两个边界：未收到任何 SSE 事件，以及只收到 `response.created`。两假上游配置中 B 能正常成功，A 在两种指定位置提前关闭响应。验收读取实际派发次数和顺序、客户端是否收到文本及 HTTP 状态。


[补测 Actions 48015608549](https://github.com/ForceMind/MyAPI/actions/runs/48015608549) 两个作业均成功，测试提交 `53ca813f1b0c72b672f93447125383c6a29cf160`。已回读原固定 SHA 及两个用例的实际日志。

| 假上游 A 的中断位置 | MyAPI | sub2api |
| --- | --- | --- |
| HTTP 200 响应头后、首个 SSE 事件前 | 只发送 A，客户端 HTTP 200，无模型文本 | 只发送 A，客户端 HTTP 502，无模型文本 |
| 仅收到 `response.created` 后 | 只发送 A，客户端 HTTP 200，无模型文本 | 只发送 A，客户端 HTTP 200，无模型文本 |

sub2api 轻量模式每例各一条用量日志，日志行数无法确认上游实际执行或扣费。两种新增场景在现有代码下无需调整账号重试。既有普通 503 和响应头前传输异常仍会换到 B。

配置核对中，`max_account_switches: 0` 会回落到 handler 默认上限，正数只限制换号次数。关闭 transport cooldown 只改变账号冷却，传输错误仍返回 failover 错误。候选补丁宜限定在 Codex OAuth 的 Chat→Responses，遇到普通 503 或无法确认请求未发送的响应头前传输错误时，阻止同账号和跨账号再次派发，保留真实失败及结果未知的证据。补丁需另获批准。验收用同一组假上游回归明确拒绝与瞬时 429、响应头后断连和正常 SSE。没有上线或迁移演练。

[MyAPI 补测日志](https://github.com/ForceMind/MyAPI/actions/runs/48015608549/job/147303817165) · [sub2api 补测日志](https://github.com/ForceMind/MyAPI/actions/runs/48015608549/job/147303817786)

## Codex 渠道 Access Token 同步

批准范围是评估分支中的同步脚本和 GitHub Actions 合成验证。MyAPI 产品代码、官方 sub2api 和服务器配置均沿用原样。MyAPI 受限导出接口的草案已发给原 MyAPI 聊天。MyAPI 聊天提出同机 Unix socket 导出并已确认响应字段。此处用假接口验收消费者。

| 步骤 | 验收条件及状态 |
| --- | --- |
| 核对接口 | 已核对固定版 sub2api 的受限账号创建、按 ID 更新、凭证字段合并及更新后令牌缓存失效。 |
| 实现脚本 | 已实现按渠道白名单轮询，仅写指定 sub2api 组。首次创建账号，以后按本地记录的账号 ID 更新。 |
| 合成验证 | 使用假 MyAPI 导出和假 sub2api 管理接口验证创建、轮换、重试、拒绝非法导出及目标边界。GitHub Actions 合成验收通过，结果见下。 |

### 配置

`sync_codex_channels.py` 使用 Python 3.11+ 标准库。同机部署通过 MyAPI 的 Unix socket 读取导出。合成验证也支持用 source_url 指向 HTTP 回环，source_socket 和 source_url 只设置一个。目标管理 API 使用内网 HTTPS 或同机回环。

```json
{
  "source_socket": "/run/myapi/codex-sync.sock",
  "target_url": "http://127.0.0.1:3200",
  "source_name": "myapi-test",
  "target_group_id": 7,
  "channel_ids": [42]
}
```

通过受保护的进程环境注入 `MYAPI_CODEX_SYNC_TOKEN` 和 `SUB2API_CODEX_SYNC_ADMIN_KEY`。后者使用 `adm_sc_` 类型的受限管理 Key，仅授权指定组的 OpenAI OAuth 账号。首次创建使用 `accounts.create`。日常获取账号状态、写入令牌和模型映射、更新到期时间以及响应源端禁用所需权限为 `accounts.read`、`accounts.credentials`、`accounts.models.write`、`accounts.schedule`、`accounts.status`。保留创建权限可自动加入白名单中的新渠道。

```sh
python3 sync_codex_channels.py --config sync.json --state /private/codex-sync/state.json --interval 60
```

省略 `--interval` 时仅运行一轮，并在任一渠道失败时返回非零退出码。状态文件使用单写进程锁和原子替换。它保存来源标识、目标账号 ID、版本、到期时间和令牌摘要。运行目录由同步进程独占。配置和状态不保存明文令牌。

### 导出契约

MyAPI 的拟议内网接口为 `GET /api/internal/codex-sync/channels/{channel_id}`。响应形状为 `{"success":true,"data":{...}}`。启用渠道返回 `channel_id`、`enabled`、`account_id`、`access_token`、RFC3339 格式的 `expires_at`、非秘密 `version` 和非空 `model_mapping`。禁用渠道只需返回 `channel_id` 和 `enabled:false`。权限由 MyAPI 校验渠道白名单，并对响应设为不可缓存。源端在令牌或导出配置变化后更新版本。凭据仅包括当前 Access Token，Refresh Token 留在负责刷新的 MyAPI。

### 更新及恢复

- 创建账号的响应丢失时，下一轮按来源标识在目标组查找唯一账号。无法确认时保留待确认记录。查清原创建没有提交且同步进程停止后，才能人工清理该待确认记录。
- 令牌更新按固定 ID 执行。模型映射与到期时间同步写入。较早到期的令牌以及同一到期时间换成不同令牌都拒绝覆盖。令牌摘要用于区分版本，日志只显示渠道 ID 和同步状态。
- 目标设置到期自动暂停。源端明确禁用时，脚本暂停目标账号。后续更新凭据时保留 sub2api 当前的调度状态，管理员确认后可恢复已暂停的账号。源服务暂时不可达期间，目标沿用最后确认、尚未到期的凭据。
- 合成 HTTP 测试验证脚本的接口交互。原版 sub2api 在真实部署中的权限配置、调度状态及 Redis 缓存更新还需独立验收。

### 合成验收结果

[GitHub Actions 48227183027](https://github.com/ForceMind/MyAPI/actions/runs/48227183027) 对应提交 `e8ecdd7ab7a432c0a0d8615a1901a5989d791bb1`，两个作业全部成功。8 项脚本测试通过，包含在 Unix socket 和回环 HTTP 上创建后随版本更新同一账号、创建回应丢失时避免重复建号、失败可重试、过期及旧版本拒绝、目标组变化、禁用行为和日志脱敏。三个原版 sub2api 测试通过，验证受限创建与范围校验、按字段更新时保留现有凭据以及提交后触发令牌缓存失效。其中两项在较早运行中因缺少 PostgreSQL 跳过，本次使用 runner 内临时数据库复验并断言三项均执行成功。

[脚本测试日志](https://github.com/ForceMind/MyAPI/actions/runs/48227183027/job/148041705062) · [原版受限账号测试](https://github.com/ForceMind/MyAPI/actions/runs/48227183027/job/148041705431)

接手从脚本的 `--config` 和 `--state` 参数开始。MyAPI 已实现内网 Unix socket 导出，实际导出的合成联调见下一节。部署中的 Redis 与真实上游尚无联调证据。原 `dev` 和索引已核对。

## MyAPI 导出联调

已批准在 GitHub Actions 联调 MyAPI 的真实 Unix socket 导出和现有同步脚本。使用合成 MyAPI 渠道、假的上游和假的 sub2api 管理接口。服务器、真实渠道、供应商请求和迁移另行授权。

| 步骤 | 验收条件及状态 |
| --- | --- |
| MyAPI 导出实现 | MyAPI 导出端已推送为 58c6a613cd3c6a9a900207981c6ae6f8e7fcd875，提供 TestCodexSyncSocketConsumerProbe 测试入口。 |
| 消费者联调驱动 | `probe_codex_sync_export.py` 的进程握手已通过 [Actions 48229094466](https://github.com/ForceMind/MyAPI/actions/runs/48229094466)，提交 `2be94076b3fa0c156f2f187d1ade69cbdf5b7b39`。该运行以假的源接口预演创建、轮换和停用。 |
| 合成验收 | 首轮 [Actions 48230794995](https://github.com/ForceMind/MyAPI/actions/runs/48230794995) 在测试 socket 目录权限检查失败，消费者尚未启动。MyAPI 夹具改用私有测试目录，固定修正提交 ded92f26eac683d6364feb609f034073e9639e91 的复验已通过。 |

驱动由 MyAPI 的 Go 夹具在 Actions 中启动，参数为 `--source-socket` 与 `--channel-id`。父夹具通过环境变量 `MYAPI_CODEX_SYNC_TOKEN` 传入合成管理 Key。首次同步返回 `created` 后，Go 夹具更新同一渠道的合成令牌并发送一行 `rotate`。驱动返回 `rotated` 后，Go 夹具禁用同一渠道并发送 `disable`。驱动输出 `disabled` 且退出码为零才通过。夹具应沿用生产监听、鉴权和序列化，并通过其合成数据库更新渠道以便每次读请求走实际导出路径。

### 实际 Unix socket 配对结果

[Actions 48231377935](https://github.com/ForceMind/MyAPI/actions/runs/48231377935) 的三个作业全部成功。MyAPI 导出端锁定 `ded92f26eac683d6364feb609f034073e9639e91`，评估工作流与 Python 消费者锁定 `d901dc5289e012f57c30af9ec57033a6dfa5c97e`。配对作业实际启动 MyAPI 的私有 Unix socket，使用产品的管理 Key 鉴权、合成 SQLite 渠道数据和假 OAuth 刷新传输。目标 sub2api API 由测试夹具模拟。

生产导出默认关闭，环境变量 `MYAPI_CODEX_SYNC_SOCKET` 指定独立的 Linux Unix socket。管理 Key 需要 `codex.sync.export` 权限和渠道白名单。四项 MyAPI 用例全部执行并通过，覆盖默认关闭、白名单与刷新、公开路由隔离，以及运行实际 Python 消费者。消费者先验证无效 Key 被拒且目标零写入，再验证首次创建、轮换后只更新同一账号 ID、源渠道禁用后暂停该账号。测试检查日志和状态中的令牌脱敏，Refresh Token 字段从未发送到目标。原版 MyAPI/sub2api 两个对照作业继续通过。

[配对日志](https://github.com/ForceMind/MyAPI/actions/runs/48231377935/job/148055803980) · [MyAPI 导出修正提交](https://github.com/ForceMind/MyAPI/commit/ded92f26eac683d6364feb609f034073e9639e91)

首轮失败来自测试目录权限。复验用私有测试目录，产品的父目录校验沿用原实现。本轮没有运行真实账户或真实供应商，也没有部署。实际目标服务的 Redis 与调度合成验收见下节。隧道部署仍需独立验收。

同一导出提交的 [MyAPI 全量 CI 48231124535](https://github.com/ForceMind/MyAPI/actions/runs/48231124535) 已结束。后端作业到达 35 分钟时限，在原有竞态检查步骤被取消。全量 CI 尚无完整通过证据，导出和消费者的定向联调结果见上。

## 原版 sub2api 的 PostgreSQL 和 Redis 联调

本轮批准在 GitHub Actions 中将 MyAPI 真实合成导出、现有 Python 脚本和固定 sub2api 管理路由连通，使用 runner 启动的空 PostgreSQL 和 Redis。官方源码只加入测试入口，产品文件保持原样。MyAPI 全量 CI 的后端时限调整得到单独批准，由 MyAPI 聊天处理。

| 步骤 | 验收条件及状态 |
| --- | --- |
| 目标端测试入口 | 复用原版受限账号路由、实际账号仓储、Redis 调度和令牌缓存。目标端由夹具注入合成受限 principal。 |
| 三阶段联调 | 固定 SHA 的实际 MyAPI socket 经 Python 脚本接目标端。预热旧令牌及会话，验证轮换清缓存并取到新令牌，禁用后用同一会话无法选中。首轮 [Actions 48237907015](https://github.com/ForceMind/MyAPI/actions/runs/48237907015) 在注入夹具缺少 testing 导入处停止，原版代码和 Redis 尚未进入联调。 |
| 全量 CI | 已确认获准把 MyAPI 后端作业的总上限由 35 分钟调整为 50 分钟。修正后的全量 CI 已通过，12 个作业成功，10 个按条件跳过。 |

### Redis 联调验收

[Actions 48238357203](https://github.com/ForceMind/MyAPI/actions/runs/48238357203) 四个作业全部通过。锁定 MyAPI `ded92f26eac683d6364feb609f034073e9639e91`、未改的 sub2api `aa5d53fe81509314f371d53e3b3aa6495ac88b00`、评估夹具 `e7ed7836d30be8eb654aea1ae995c20ec61caeb7`。MyAPI 的真实 Unix socket 和 Python 脚本通过目标的原版受限账号路由、仓储及 PostgreSQL 提交创建和更新同一个账号。真实 Redis记录了旧凭据预热、提交后旧值失效、原版 OAuth 令牌提供者重新读取并缓存新值。渠道禁用后，用相同分组、模型和已预热的会话调用原版调度器，账号被排除。

权限定向验证覆盖 MyAPI 管理 Key 鉴权与 sub2api 在合成受限身份下的只读权限拒绝。目标的真实管理 Key 签发与验证未接入这份夹具。测试覆盖令牌解析、缓存和账号选择，未向模型端点发起 HTTP 请求。目标 PostgreSQL 未收到 Refresh Token，消费者日志与本地状态文件未记录明文凭据。

[真实 Redis 联调日志](https://github.com/ForceMind/MyAPI/actions/runs/48238357203/job/148078967397) · [合成证据包](https://github.com/ForceMind/MyAPI/actions/runs/48238357203/artifacts/16254235015)

MyAPI 的 [全量 CI 复验](https://github.com/ForceMind/MyAPI/actions/runs/48236978947) 已通过。`dev` 提交 `d14371a30b95fcac14688e240e134e13dee38ce2` 相对合成验证所用 MyAPI 提交只将后端作业总时限从 35 分钟改为 50 分钟。 该运行已完成且结论为成功。
