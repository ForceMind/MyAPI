# MyAPI 一次性 Codex 渠道迁移

视觉方向、桌面和窄屏线稿已确认。范围为 MyAPI Full 的渠道 1、2、3，目标为独立 sub2api。效果图使用合成渠道和示例指纹。图中蓝色用于主操作和已选状态，绿色用于指纹已核对，琥珀色提示下载后的操作。[桌面和手机效果图](codex-migration-export-preview.png)

## 网页流程

1. 在 sub2api 的临时迁移入口生成并下载接收文件。文件只含目标公开信息、公钥和本次接收请求标识。私钥由目标服务器本机生成，留在目标服务的受限存储里。
2. 在 MyAPI 的「上游连接」打开「导出迁移包」，选择接收文件，对照目标后台显示的指纹，确认渠道 1、2、3。MyAPI 在服务器端从同一批受控快照生成加密文件，浏览器只下载密文。下载结果显示可复制的完整文件 SHA-256。效果图的缩短指纹是演示，实际确认使用完整指纹。
3. 在 sub2api 上传密文，核对来自可信 MyAPI 后台的完整文件摘要，再预览渠道、脱敏身份、配置差异和冲突。预览在目标服务本机完成，确认前不创建正式账号、不连接真实供应商。真实接管时点独立确认。

## 字段对照

| MyAPI 源端 | sub2api 目标 | 约束 |
| --- | --- | --- |
| 渠道 ID、显示名 | 迁移来源标识、账号名称 | 新建目标 ID。用源实例、渠道 ID、已确认的 OAuth 账号及主体识别冲突。用相同包安全重试，禁止按显示名称自动合并。 |
| 已验证的 Codex OAuth 凭据 | `platform=openai`、`type=oauth`、`credentials.access_token` | 只在加密载荷中传输。 |
| `refresh_token` | `credentials.refresh_token` | 真凭据只有在兼容性、唯一刷新所有者和真实移交授权都满足时进入加密包。若无法证明可以安全移交，在目标重新授权。 |
| `account_id`、`expired` | `credentials.chatgpt_account_id`、RFC3339 `credentials.expires_at` | 校验 Access Token 内的账号绑定。账号本身的停用期限是独立字段，目标自行确认。 |
| 已启用模型、有效映射 | `credentials.model_mapping` 候选 | 在目标检查支持情况、映射方向和别名冲突。有差异时标注，并在导入前由管理员确认。 |
| 源分组、优先级、权重、代理 | 目标组、排序、并发、代理 | 按目标语义确认，初次导入不绑默认业务组或启用调度。代理认证信息、用户 API Key、账务与请求记录均排除。未能明确映射的可选策略置为待配置。 |

## 源端授权和接管边界

- 临时入口默认关闭。只允许可信后台的 Root 会话使用，服务端再次核对来源、会话、固定渠道白名单及二次确认；前端隐藏仅用于提示。请求和结果不记录明文凭据，一律禁止缓存，审计仅保留批次 ID、渠道 ID、状态和时间。包短时有效，目标私钥绑定本次接收，包的重放和账号重复分别受持久幂等门禁约束。验收后按单独批准的流程移除临时入口并清理目标私钥。
- 使用标准二进制 age X25519 文件。公钥加密保护凭据，任何持有公钥的人都能生成密文。首版由操作员在两个已认证后台间核对目标完整指纹及来源独立的完整包摘要。随包携带的指纹或摘要不能独立证明来源。替换文件、错误目标、过期或篡改必须在任何账号写入前被拒绝。
- 预览阶段只处理合成数据或公开元数据。真实移交须按已确认的提供商账号建立跨进程、跨重启的唯一刷新所有权门禁，靠现有凭据更新锁和租约等待在途刷新结束再读取快照。同一账号若存在于白名单外，停在冲突确认，禁止静默改额外渠道。真实出包前还须阻止源端对选定账号再分配请求，并核对在途请求和账务已收尾。
- 目标只在正式接管动作后创建账号并成为唯一刷新方。预览不写入可被自动刷新任务选中的正式账号。账户切换后继续用目标测试组控制业务调度。逐账号保存接管状态，部分失败和响应丢失必须可查询；已接管账号保留原目标 ID，源端不能因超时自动恢复刷新。未经确认的现有账号不覆盖。
- 候选验收均在 GitHub Actions、假上游和隔离数据库执行。检查 Root、固定范围、接收文件替换、密文篡改、过期、包重放、账号冲突、部分失败重试。用同步屏障验证并发刷新、源端重启、目标预览期间的刷新扫描、移交后目标恰好一次刷新，以及前后 Access Token 与到期的变化。模型路由、真实 OAuth 可移植性和真实迁移各自需要独立证据。

## 源码已核对的差异

- MyAPI 现有私有导出只返回 Access Token 与已启用模型映射。现有自动刷新同时扫描启用及自动停用的渠道，暂停调度本身覆盖不了全部刷新入口。[MyAPI 导出](https://github.com/ForceMind/MyAPI/blob/8b7db61d2aa7016eacad018597587abc52230adf/service/codex_sync.go#L134-L179) · [MyAPI 刷新扫描](https://github.com/ForceMind/MyAPI/blob/8b7db61d2aa7016eacad018597587abc52230adf/service/codex_credential_refresh_task.go#L54-L123)
- sub2api 0.2.28 原有导入消费 JSON，并逐条创建账号。临时密文入口需要单独解密、预览与接管幂等，再复用账号校验和保存。原版后台刷新候选查询刻意包含未调度账号，因此单独关 `schedulable` 无法防止刷新。[导入入口](https://github.com/Wei-Shaw/sub2api/blob/aa5d53fe81509314f371d53e3b3aa6495ac88b00/backend/internal/handler/admin/account_data.go#L228-L249) · [创建账号](https://github.com/Wei-Shaw/sub2api/blob/aa5d53fe81509314f371d53e3b3aa6495ac88b00/backend/internal/handler/admin/account_data.go#L406-L469) · [OAuth 候选查询](https://github.com/Wei-Shaw/sub2api/blob/aa5d53fe81509314f371d53e3b3aa6495ac88b00/backend/internal/repository/account_repo.go#L1325-L1360)
- 两边固定版本的 OAuth 客户端 ID 和 Token 端点一致。sub2api 能读取 Refresh Token 并独立调用 OAuth 刷新，目标凭据的到期字段习惯是 RFC3339。这些是代码兼容线索，真实凭据是否可安全移交仍待单独验证。[MyAPI OAuth 常量](https://github.com/ForceMind/MyAPI/blob/8b7db61d2aa7016eacad018597587abc52230adf/service/codex_oauth.go#L20-L27) · [sub2api OAuth 常量](https://github.com/Wei-Shaw/sub2api/blob/aa5d53fe81509314f371d53e3b3aa6495ac88b00/backend/internal/pkg/openai/oauth.go#L17-L26) · [sub2api 凭据构造](https://github.com/Wei-Shaw/sub2api/blob/aa5d53fe81509314f371d53e3b3aa6495ac88b00/backend/internal/service/openai_oauth_service.go#L392-L416)

## 线稿与交互

[桌面线稿](../../wireframes/svg/codex-migration-export-desktop.svg) · [390 像素窄屏线稿](../../wireframes/svg/codex-migration-export-mobile.svg)

| 阶段或状态 | 页面反馈与入口 | 按钮与恢复 |
| --- | --- | --- |
| 打开导出 | 「上游连接」进入「导出迁移包」。入口随 Full 版能力、显式开关和 Root 权限显示，服务器执行每次权限判断。 | 管理会话失效时提示重新登录。取消或关闭回到原列表，保留筛选、页码及入口焦点。 |
| 选择接收文件 | 空态给出从 sub2api 下载接收文件的指引。读取期间显示进度。文件格式错误、过期或不匹配时在文件字段下显示具体原因。 | 取消可用。资料无效时可更换文件。文件变化后清除指纹确认与旧预检结果，重新读取和核对。 |
| 核对指纹与选择渠道 | 显示完整指纹和逐条渠道资格。无可迁移渠道时说明原因。重复账号、多 Key、身份不明、凭据缺失和已过期的渠道在同一列表内说明。 | 确认完整指纹、至少选择一个渠道且全部所选均通过预检后，启用「下载加密迁移包」。预检期间维持源端业务。 |
| 二次确认 | 确认页列出将受影响的渠道，说明所选渠道暂停新请求和刷新，等现有请求及账务结束后生成文件。 | 「返回检查」保留选择。「确认并生成」提交一次。状态变化发生在服务器校验并接受确认之后。 |
| 包生成中或结果未知 | 展示同一批次状态。停止等待新请求、正在核对账务、正在生成文件及失败可分别识别。 | 关闭或刷新后以已授权身份查询原批次。网络失败先查批次再判断是否重试，避免触发第二次导出。 |
| 文件可下载 | 提供加密文件、完整 SHA-256、批次 ID、到期时间和下一步。页面显示「文件可下载」，浏览器发起下载无法证明用户已保存。 | 同一有效批次只能再次取得原密文与相同摘要。密文丢失或过期先查目标接管事实，再按受限恢复流程处理。 |
| 目标导入与接管 | 目标侧上传密文并核对独立取得的摘要。解密或完整性失败、目标不符、过期、重复和账号冲突先提示，再由目标侧决定能否进入接管。 | 原已存在账号保留。重复导入同一包回读已有状态。源端收到可核验回执后才把批次标为已接管。 |
| 接管失败或部分成功 | 目标逐项标出已接管、冲突、失败或结果未知。已接管项维持同一目标账号。源端按账号显示待核对或已接管。 | 先回读目标结果。仅在可信目标确认该项未接管、未开始刷新且已永久封止本批接管时允许恢复对应源端渠道，结果未知时保留原暂停。 |

桌面沿用效果图的对话框，窄屏使用同顺序的单列。键盘焦点优先到错误字段或状态标题。文件读取、预检、权限失效和下载结果用文字反馈。短状态只是示意，完整指纹与校验码可查看、复制，不能静默省略验证数据。

## 设计确认

已确认首次生成前暂停所选渠道并等到账务收尾，目标结果无法核实时持续暂停。线稿使用合成批次，未运行浏览器验收。当前实施授权限开发和合成验收，真实凭据移交、切换和临时功能移除分别确认。

效果图使用内置 ImageGen。提示词摘要为 MyAPI 流向图风格的桌面与窄屏并列，画出「导出迁移包」、目标公钥文件、指纹核对、渠道 1、2、3 和下载加密文件。

## 已对齐的 v1 文件契约

- 接收文件只含 `version: 1`、`request_id`（规范小写 UUID v4）、`recipient`（规范小写 age X25519 公钥）、`recipient_sha256`（公钥原始 ASCII 字节的小写 SHA-256）和 `expires_at`（UTC RFC3339，以 Z 结尾）。源端以管理员从可信目标后台独立核对的完整指纹为准，拒绝重复键、未知字段、过期和不匹配的公钥。
- 密文是标准二进制 age 文件。`ciphertext_sha256` 覆盖原文件全部字节；同一批次重下原密文。解密对象固定为 `version`、`source_instance_id`、`request_id`、`recipient_sha256`、`package_id`（UUID v4）、`issued_at`、`expires_at`、`accounts`。每项为 `channel_id`、`channel_name`、`platform: "openai"`、`type: "oauth"` 及 `credentials`。凭据对象只含 `access_token`、`refresh_token`、`chatgpt_account_id`、`expires_at`、`client_id`、`model_mapping`。源端选取的包到期同时受接收请求及所选凭据有效期限制。
- 可信目标回执绑定源实例、接收请求、批次、公钥指纹和密文摘要。逐渠道记录 `channel_id`、接管状态，成功时附目标账号 ID 及提交时间。`taken_over` 表示目标已持久接管刷新权；`not_taken_over` 表示目标确认从未开始刷新、未接管且已永久封止该项；其他情况为 `unknown`。到期、查无记录、上传一份未认证的回执或重复下载都不能作为解除暂停的依据。

## 实现记录和接手

本次增加 `internal/codexmigration` 中的 v1 文件校验与加密和合成回归覆盖。它无监听入口、无生产数据读写、无供应商访问。当前仓库既有私有 socket 仍负责原有的短期导出。文件层提交 `1a243bc4` 的 [完整 CI](https://github.com/ForceMind/MyAPI/actions/runs/48483429457) 为 12 个作业通过、10 个按条件跳过。后端日志确认 `internal/codexmigration` 测试通过。

第二批增加账号暂停与出包的持久化基础。提交 `9ab38cc1` 的 [完整 CI](https://github.com/ForceMind/MyAPI/actions/runs/48487483280) 12 个作业通过、10 个按条件跳过，专项日志分别记录 SQLite、MySQL 和 PostgreSQL 通过。开始迁移在同一提交里固定接收请求、所有人、批次和账号范围，保留在途的 Relay 和刷新状态；效果未确认的操作阻止出包，过期不解除暂停。首个提交的密文是同批重试的唯一下载内容。三库回归使用既有的 SQLite、MySQL 5.7 和 PostgreSQL 9.6 测试作业。本批尚未接入生产选路、OAuth 刷新或页面。

提供给配对 Actions 的 `TestCodexMigrationConsumerFixture` 只消费目标生成的合成公开接收文件。它实际通过临时文件型 SQLite 预留、模拟在途、验证未排空拒绝、持久化加密结果。GitHub Actions 运行 `GOWORK=off go test ./internal/codexmigration -run '^TestCodexMigrationConsumerFixture$' -count=1`，传入 `CODEX_MIGRATION_REQUEST_FILE` 和 `CODEX_MIGRATION_RECIPIENT_SHA256_FILE`，指定尚未创建的 `CODEX_MIGRATION_PACKAGE_FILE` 与 `CODEX_MIGRATION_SHA256_FILE`。这项夹具验证实际文件与持久化路径，Root 管理会话、真实源端 HTTP 和刷新接管回执另行验证。

第三批的合成入口用 Dashboard Root 会话、同源检查和绑定所选渠道及接收批次的 Passkey 或 2FA 证明，验证预检、暂停、查询、生成与下载。配对 Actions 从目标后台生成合成接收文件后，运行 `GOWORK=off go test ./router -run '^TestCodexMigrationHTTPConsumerFixture$' -count=1`，沿用上方四个环境变量。夹具以 MyAPI 批次 API 返回的 SHA-256 为单独的校验来源，确认与下载的原文件字节完全一致。模型映射与目标一致，要求至少一个有效映射。

初次跨端 [Actions](https://github.com/ForceMind/MyAPI/actions/runs/48491134400) 在生成密文前遇到合成 Root 会话 SID 重复。夹具改为从已存在的真实会话令牌解析身份来签发二次证明，保留原鉴权与回归断言。[第二次配对](https://github.com/ForceMind/MyAPI/actions/runs/48491793694) 已通过会话检查，发现正式资格查询返回的 Base64URL 账号引用不能直接作为门禁所需的 64 位十六进制键。现按已验证的项目账号引用计算专用摘要，供导出及后续选路和刷新共用，保留已有账号级事务门禁。`2df8030d` 的 [完整 MyAPI CI](https://github.com/ForceMind/MyAPI/actions/runs/48492412340) 有 12 个运行作业通过、10 个按条件跳过。固定 MyAPI `2df8030d`、sub2api 基线 `aa5d53fe`、评估补丁 `1b9a2fba` 的 [跨端合成联调](https://github.com/ForceMind/MyAPI/actions/runs/48492530323) 两个作业通过。日志确认目标用实际 MyAPI Root 路由生成的加密包及独立摘要完成接管，并用假 OAuth 刷新同一个 PostgreSQL 账号。

第四批正式注册 Full 的 Root 路由和「上游连接」入口，沿用已确认线稿。入口默认关闭。隔离合成环境显式设置 `MYAPI_CODEX_MIGRATION_ENABLED` 和稳定的 `MYAPI_CODEX_MIGRATION_SOURCE_INSTANCE_ID`。普通 Codex 选路跳过暂停身份，最终出站及单凭据和多凭据刷新登记在途记录。账务或刷新持久化结果未知时保留记录并阻止导出。关闭导出开关后，启动仍读取并保护已持久化的暂停。现阶段只在 Actions 验证。任何真实启用前，都要核对每个接流量的实例从启动起已接入跟踪，且旧请求已结束。

本批合成入口仍为 `TestCodexMigrationHTTPConsumerFixture`。它经正常路由注册装载源端，验证 Codex 适配器在出站前拦截、两个刷新入口、未选账号的假上游交互、关闭开关后仍保护暂停、独立摘要和原包重下。结算回归区分已持久结算和待核实状态。没有可由源端独立核验的目标终态证据时，保持暂停。目标签名回执与经证明的逐项恢复另做合成联调，真实移交需要单独批准。

正式接线的首次 [完整 CI](https://github.com/ForceMind/MyAPI/actions/runs/48503971557) 在前端 lint 拦住了嵌套的界面状态选择。[同批合成联调](https://github.com/ForceMind/MyAPI/actions/runs/48504147057) 在源端测试编译时发现导入了错误的公共错误类型包。已改为互斥的界面状态，保留原交互。夹具复用实际 Relay 错误类型，仍检查 HTTP 状态和禁止重试。复验使用修正提交。

[正式路由第二次配对](https://github.com/ForceMind/MyAPI/actions/runs/48504699749) 已进入源端出站测试。夹具遗漏正数余额且未给未选账号的请求传合成 Key 上下文，被已有额度和分额门禁拦截。现补齐健康余额、合成 Key 和正常的本地空策略表。原回归仍要求暂停账号不可选路、无法出站或刷新，未选账号恰好一次到达假上游。

正式源端 `857710a0` 的 [完整 CI](https://github.com/ForceMind/MyAPI/actions/runs/48505407461) 12 个作业通过、10 个按条件跳过。[双端联调](https://github.com/ForceMind/MyAPI/actions/runs/48505535659) 两个作业通过，实际管理路由生成的文件由 sub2api 接管，并用假 OAuth 刷新同一个目标账号。

## 签名回执与恢复

已确认开发和合成验收范围。目标从持久化终态签发 Ed25519 回执，源端启用时配置 `MYAPI_CODEX_MIGRATION_RECEIPT_TARGET_INSTANCE_ID` 和 `MYAPI_CODEX_MIGRATION_RECEIPT_PUBLIC_KEY`。公钥为原始 32 字节的无填充 Base64URL，并与目标实例标识一起固定到批次。源端在密文落库的同一事务记录每项渠道和账号绑定，保留原密文和独立摘要作为回执验证依据。既有无验签公钥的批次始终不能凭回执解除暂停。

`POST /api/channel/codex-migration/exports/:package/receipt` 接受原样回执文件。沿用 Root 维护会话和同源校验，二次证明绑定本次上传文件的 SHA-256。拒绝签名、实例、批次、原密文摘要或账号绑定不符的回执。目标终态与源端暂停在同一事务内更新。已接管和未知项保持暂停，目标持久封止且未接管的项才释放。重复回执回读原结果，旧回执只对原批次有效。导出到期不替代回执，带终态的合法回执在包到期后仍可核对。

源端 `TestCodexMigrationHTTPConsumerFixture` 沿用实际 Root 路由，目标可从既有文件接收密文，设置 `CODEX_MIGRATION_TARGET_INSTANCE_ID`、`CODEX_MIGRATION_RECEIPT_PUBLIC_KEY` 和 `CODEX_MIGRATION_SIGNED_RECEIPT_FILE` 让夹具保留同一个源端批次等待目标发布回执。回归覆盖未知、错误签名、重复、旧回执和跨账号结果。三库专项验证同一收件请求重试不会重开已解除的暂停。合成结果以固定提交的 Actions 运行记录为准。网页回执入口待确认交互，真实迁移仍需独立授权。

`16bfa8dd` 的[签名回执双端联调](https://github.com/ForceMind/MyAPI/actions/runs/48515832910) 覆盖目标正式下载与源正式验签恢复。相同提交的[完整 CI](https://github.com/ForceMind/MyAPI/actions/runs/48515604042) 在 PostgreSQL 首次预留时返回范围冲突，SQLite 与 MySQL 的同一测试通过。PostgreSQL 固定宽度摘要字段的空格占位需按空值判断，已修正出包状态、回执受理和批次重试共同的判断，保留精确密文摘要和持久成员断言。`a0ef16d2` 的[三库专项](https://github.com/ForceMind/MyAPI/actions/runs/48516666023/job/149048579288)通过，固定同一源版本的[签名双端联调](https://github.com/ForceMind/MyAPI/actions/runs/48516802885)两个作业通过。目标签名下载 HTTP 已验证，目标网页下载入口在评估分支按界面确认流程推进。

`a0ef16d2` 的[完整 CI](https://github.com/ForceMind/MyAPI/actions/runs/48516666023) 12 个作业通过，10 个按条件跳过。回读源码和合成验证后，网页接线为独立交付批次。

### 网页验签线稿

回执区的[效果图](codex-migration-receipt-preview.png)和[桌面及 390 像素线稿](../../wireframes/svg/codex-migration-receipt.svg)均已由维护者确认。绿色表示已解除迁移暂停，原连接是否启用仍由现有配置和路由控制。

- 只在已生成且具备验签信任的批次显示回执区。保留完整文件摘要、复制、重新下载与查询批次。原包过期后仍可核对批次或上传回执，下载继续按有效期处理。
- 在原弹窗选择签名回执。文件为空、超出 32 KiB 或读取失败时说明原因，按钮保持禁用。点击「验签并应用」时使用现有二次确认，证明绑定文件摘要。上传和验签期间禁止重复提交。
- 展示服务器最后确认的逐渠道结果。已接管项显示「已接管 · MyAPI 保持暂停」，已释放项显示「已解除迁移暂停」，未知或缺失项显示「待核对 · 保持暂停」。失败保留上次状态并允许换文件。连接中断时提示查询同一批次，避免自动重发。
- 窄屏单列，长摘要可换行，操作按钮全宽，正文可滚动。读取失败或验签失败时焦点回到提示或文件项。关闭弹窗回到原列表，重新打开先读回已确认结果。

网页使用原迁移弹窗和二次确认。请求传递选中文件的原始字节，二次证明绑定同一份字节的摘要。导出、生成和应用回执均禁止 HTTP 客户端在认证刷新后自动重发。前端回归通过合成请求验证过期批次仍能核对、空文件不提交，以及失联后先查原批次。源码和浏览器的实际验证结果见 Actions 记录。
