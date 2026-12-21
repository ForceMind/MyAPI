# MyAPI 品牌与归属审计清单

这份清单把运行时品牌、发行元数据、法律归属和兼容字段分开，避免为了视觉替换误删必须保留的许可证信息。

## 每次发布前检查

在仓库根目录执行（仅用于人工快速定位）：

```bash
git grep -n -I -i -e 'new api' -e 'quantumnous' -e 'new_api' -e 'new-api' -- \
  ':(exclude)docs/**' ':(exclude)patches/**' ':(exclude)NOTICE' ':(exclude)LICENSE*'
```

`git grep` 只检查已跟踪文件；它不能代替下面的分类审计。

命中项必须逐项归类：

- **必须替换**：页面标题、默认站点名称、About 归属、公开产品链接、容器/镜像默认名和用户可见文案。
- **兼容保留**：`NEW_API_*` 环境变量、旧数据库字段、迁移注释和兼容路由。它们不得成为新安装的默认值、用户可见品牌或运行时主叙事；发行包可在有迁移说明的前提下保留必要兼容资产。
- **法律保留**：`LICENSE`、`NOTICE`、源码版权头及其链接。未经法务确认不得删除或改写；发行说明应明确这些内容的来源和适用范围。
- **审计标记**：内部错误码、历史迁移标识和补丁文件中的上游路径。它们不应出现在用户界面或默认日志中。

自动化审计（只读取 Git 已跟踪文件，不读取 `.env`、数据库、日志、依赖或构建产物）：

```bash
node tools/branding/check.mjs
node tools/branding/check.mjs --json > brand-audit.json
# 也可以通过 npm（使用 --silent 以保持 JSON 输出可解析）
npm run --silent brand:check -- --json > brand-audit.json
```

检查器只对公开发行面中的未解释旧品牌阻断；`LICENSE`、`NOTICE`、源码头、补丁、
兼容 wire header 和审计文档会输出分类信息但不会被误报为品牌泄漏。输出只包含
文件路径、分类和规则名称，不包含文件内容。

CI 应把 `blocking_count` 作为唯一失败条件；`findings` 中的 `legal`、
`compatibility`、`source-header`、`audit-document` 和 `audit-tool` 项是有意保留的
审计记录，不代表运行时品牌泄漏。发布前若新增 `public` 阻断项，应先检查其是否为
新安装默认值或用户可见文案，再决定替换或补充分类规则。

## 已实现边界

- 新部署默认使用 `MyAPI`、`my-api` 和 `ghcr.io/forcemind/myapi`；LAN Lite 使用独立的 `myapi-lan` 镜像。
- 自定义站点名称与 Logo 由管理员设置优先，构建参数只提供默认值。
- NPM 包、Docker 镜像、静态官网和 Electron 工作流均使用 MyAPI 发行标识。
- 原项目法律归属不在本阶段擅自删除；后续若要改变 `NOTICE` 或源码头部，必须先完成法律审查并单独提交。
- 根 Docker Compose 的新安装默认数据库名为 `myapi`、`myapi-log` 和
  `myapi_logs`，分别可通过 `MYAPI_DB_NAME`、`MYAPI_LOG_DB_NAME` 和
  `MYAPI_CLICKHOUSE_DB` 覆盖。已有旧数据卷迁移时必须显式设置当前库名；
  Compose 不会隐式重命名或迁移数据库。

## 验收标准

运行时页面、默认 HTML、镜像标签和 CLI 输出不得出现未解释的旧产品名称；兼容字段不得成为新默认值、用户可见品牌或运行时主叙事。为保障升级和旧环境恢复，发行包中允许保留经过审计的兼容资产（例如旧服务名/数据库迁移标识），但必须有迁移说明、不得作为新安装默认名称，并应在未来主版本评估移除。法律文件和兼容回退均有文档说明。该审计不等同于 NPM 发布或生产部署批准。

## 内部协议迁移边界

以下字段虽然含有旧标识，但已经是运行中的安全或兼容协议，不能通过一次
全局替换处理：

| 协议/字段 | 当前用途 | 安全迁移方式 |
| --- | --- | --- |
| JWT issuer/audience 与签名域 | 令牌验证和跨节点会话一致性 | 新签发使用 `my-api` 和 `my-api-dashboard`，按完整旧组合验证未过期令牌，签名域、用途、会话及版本校验不变 |
| `new_api_refresh` Cookie | 浏览器刷新会话 | 仅签发 `myapi_refresh`。新值缺失时才读旧值，有旧 Cookie 的请求在轮换或清除时收到对应过期指令 |
| `new-api:*` Redis namespace | 渠道亲和性、缓存和锁 | 内部保留，同源标签页的刷新锁和会话同步通道也保持不变，避免升级期间重复续期 |
| `new_api_error`/`new_api_panic` | 客户端错误解析、服务端诊断与历史日志 | MyAPI 自有错误直接切换为 `myapi_error`/`myapi_panic`，保留 HTTP 状态、业务 `code` 和上游类型的既有处理规则。历史日志保留原值。 |
| `X-New-Api-Other-Ratios` 等 wire header | 上游/客户端协议兼容 | 只输出 `X-MyAPI-Version`、`X-MyAPI-Request-Id`、`X-MyAPI-Other-Ratios`。读取上游请求 ID 和配套验收工具优先新名，缺失时读 `X-Oneapi-Request-Id`。倍率值不变 |

旧客户端若直接查找旧响应头，应先升级为优先读新名、缺失再读旧名。复制连接写入 `myapi_channel_conn`，粘贴兼容 `newapi_channel_conn`。管理员自定义名称、第三方协议路径、旧数据库文件名和环境变量兼容读取不做批量替换。首页页脚和关于页按 `NOTICE` 保留原署名和链接。

部署前需在隔离环境演练所有节点的协调切换。旧节点不能验证新签发的令牌，不能混合接收登录请求。升级后若刷新失败或请求追踪丢失，停止切换、恢复同版节点并核对客户端。退回旧版时已轮换的客户端可能需要重新登录。本批仅验证 dev 代码，不包含跨节点上线演练。
