# MyAPI 入口准入与排空

用于旧版 MyAPI 的首次升级。直接 Nginx 域名和 Cloudflare Tunnel 域名共用同一个门禁进程，由门禁原样转发两个域名的业务请求到旧 MyAPI `127.0.0.1:3000`。示例中的域名、服务账号、socket 路径和证书应替换为维护窗口已核准的现场值。生产接线和切换需要单独授权。

## 构建与控制

在获准的 Linux 构建环境使用仓库 Go 版本。门禁只依赖 Go 标准库，可独立构建。

```bash
GO111MODULE=off go build -o "$OUTPUT/myapi-ingress-gate" ./deploy/ingress-gate
```

在入口宿主机准备两个目录。管理目录只允许门禁账号及特权运维访问，权限 `0700`。数据目录权限 `0750`，所属组仅包含受信的 Nginx worker。数据 socket 权限为 `0660`，需通过门禁服务的主组或目录的 setgid 位继承该组。管理 socket 权限为 `0600`。父目录及祖先目录由可信账号管理，禁止其他用户替换路径。门禁以独立低权限账号运行，生命周期独立于 Nginx、cloudflared 和 MyAPI。

```bash
myapi-ingress-gate serve \
  -data-socket /run/myapi-ingress/gate.sock \
  -control-socket /run/myapi-ingress-control/admin.sock \
  -upstream http://127.0.0.1:3000
```

`-listen 127.0.0.1:13000` 可代替 `-data-socket` 用于仅有可信进程的隔离环境。生产示例使用带权限的数据 socket。管理命令由门禁账号在宿主机执行。管理 socket 不经过 Nginx、Tunnel 或任何公开路由。

```bash
gate() {
  myapi-ingress-gate "$@" -control-socket /run/myapi-ingress-control/admin.sock
}

gate status
# instance=<32位十六进制> generation=0 accepting=false active=0 uncertain=0
gate open -instance "$instance" -generation "$generation"
```

以上命令的 `$instance` 和 `$generation` 取当前 `status` 输出。门禁启动时关闭，进程每次启动生成新 `instance`。`open` 和 `close` 都要求与当前实例和代次匹配。状态真的改变时 `generation` 加一。三个命令均输出同样的一行状态。命令因通信中断返回时，从同一实例重新查询实际状态，依据当前结果决定是否重试操作。

## 两个域名接线

直接域名沿用现有 HTTPS 虚拟主机、证书、路径和访问控制，将所有原来去 MyAPI `:3000` 的业务 location 改为经过同一门禁。Tunnel 域名保留现有公有 hostname、Access 策略和 ingress 匹配顺序，经 cloudflared 进入专用 Unix origin 上的 Nginx，再进同一门禁。Tunnel origin 目录只允许 Nginx 和指定 cloudflared 账号访问。任何旧的 `:3000` fallback 也须撤除。

```yaml
# cloudflared 中 tunnel.example.com 对应的现有 ingress 项
- hostname: tunnel.example.com
  service: unix:/run/myapi-tunnel/origin.sock
  originRequest:
    httpHostHeader: tunnel.example.com
```

为 Tunnel 专用 origin 配置 `real_ip` 模块。只有在现场确认 Cloudflare 边缘覆盖 `CF-Connecting-IP`，且没有能让外部请求任意更改该地址的 Worker、子请求或其他代理路径时，以下配置才能用其还原真实 IP。若现场已有可信的 IP 传递机制，沿用已证实的机制。Tunnel 示例要求 Cloudflare 对公有域名强制 HTTPS。缺少可信客户端 IP 或协议的证据时暂停迁移。

```nginx
# http {} 内
upstream myapi_ingress_gate {
    server unix:/run/myapi-ingress/gate.sock;
    keepalive 16;
}

map $http_upgrade $myapi_connection_upgrade {
    default upgrade;
    '' '';
}

# 两个 server 分别配置。直连保留现有 TLS 和 server_name。
# Tunnel 的专属 server 仅监听以下受保护的 Unix socket。
server {
    listen unix:/run/myapi-tunnel/origin.sock;
    server_name tunnel.example.com;
    set_real_ip_from unix:;
    real_ip_header CF-Connecting-IP;
    keepalive_timeout 0;

    if ($host != tunnel.example.com) { return 421; }
    if ($remote_addr = 'unix:') { return 403; }

    location / {
        proxy_set_header X-Forwarded-Proto https;
        include /etc/nginx/myapi-gate-proxy.conf;
    }
}

# direct.example.com 现有 TLS server 内的业务 location 写法
location / {
    proxy_set_header X-Forwarded-Proto $scheme;
    include /etc/nginx/myapi-gate-proxy.conf;
}
```

同一 `location` 通过 `include` 载入下述内容。每个实际代理 location 都要检查生效的 `proxy_set_header`，因为 Nginx 的 header 继承取决于当前层是否定义了相同指令。示例适用于原代理保留请求 URI 的路由。原有 `proxy_pass` 涉及 URI 替换或内部 rewrite 时，要保留等效规则，并核对路径前缀、转义路径和查询串。

```nginx
# /etc/nginx/myapi-gate-proxy.conf
proxy_pass http://myapi_ingress_gate;
proxy_http_version 1.1;
proxy_set_header Host $host;
proxy_set_header X-Forwarded-Host $host;
proxy_set_header X-Forwarded-For $remote_addr;
proxy_set_header X-Real-IP $remote_addr;
proxy_set_header Forwarded "";
proxy_set_header X-Forwarded-Protocol "";
proxy_set_header CF-Connecting-IP "";
proxy_set_header Upgrade $http_upgrade;
proxy_set_header Connection $myapi_connection_upgrade;
proxy_buffering off;
proxy_request_buffering off;
proxy_cache off;
proxy_intercept_errors off;
proxy_next_upstream off;
```

不要根据未经验证的 `X-Forwarded-*` 或 `CF-Connecting-IP` 设置直连地址。直连 `remote_addr` 可由已有的、限定来源的 `real_ip` 规则还原。例子用 `$host` 保留公有域名，现有明确授权的 Host 带端口时按原配置保留经过验证的值。两个入口都应禁用针对门禁 `503` 的拦截、缓存 503、自定义错误回源和备用直连 upstream。Tunnel 专属 Nginx origin 禁用空闲连接复用，避免 cloudflared 在复用连接发生 I/O 故障时重放请求。还须检查实际的 Cloudflare 缓存、Worker 和错误重试规则。Nginx、Tunnel 和客户端所需的流式空闲时限沿用现场已证实的值，且不能用 reload 后的强制退出时限冒充排空完成。保持 MyAPI 原有代理信任设置，确认门禁的上游连接从旧版已信任的本机地址到达。可参阅 [Nginx 代理配置](https://nginx.org/en/docs/http/ngx_http_proxy_module.html)、[Nginx 真实地址处理](https://nginx.org/en/docs/http/ngx_http_realip_module.html)、[Cloudflare Tunnel 路由](https://developers.cloudflare.com/tunnel/concepts/routing/) 和 [Cloudflare 请求头](https://developers.cloudflare.com/fundamentals/reference/http-headers/)。

## 首次启用时确认旧连接

1. 保存有效 Nginx 配置、所有 Tunnel connector 的实际配置和原健康结果。清点两个域名的所有 location、Tunnel 规则和副本、IPv4/IPv6、宿主机端口映射、容器网络、本地服务和其他可能调用 MyAPI 的路径。任何未证实已通过门禁或停止的新请求来源都会阻断升级。旧 MyAPI 的 `:3000` 需保持私有，外部和非受信工作负载不能直接访问。只允许已核准的运维只读回读。
2. 启动门禁后记录初始 `instance`。打开它并确认两个入口的接线在获准的维护窗口生效。复核 Nginx 配置检查结果和 reload 前后的 worker，检查所有 Tunnel connector 副本的 origin。用两个域名的无副作用健康路径核对原状态、Host、协议、实际客户端地址及 Nginx 的上游地址。独立隔离验证中可用伪造转发头作为负对照。
3. 等待旧 Nginx worker 和所有仍使用旧 origin 的 Tunnel connector/连接自然完成，核对旧入口和 `:3000` 的连接、长流和请求收尾记录。空闲连接也可能留下旧路由能力，必须确认无法再经旧配置转发。原配置没有可观测的在途状态、旧进程因超时退出、旧连接的结局不明或出现未证实的旁路时，停止本次升级。新门禁的 `active=0` 只覆盖经该实例准入的请求。保留旧 MyAPI 运行以完成旧连接和结算。

## 关闭、等待和恢复

只在单一运维控制方独占本次切换时执行。保留步骤中的完整门禁状态。先冻结后台入口和写入源的操作安排，并确认有旧版本可用的收尾证据。门禁不操作容器、数据库或应用进程。

```bash
# $instance 和 $generation 取已经确认覆盖两个入口的同一进程的当前状态
gate close -instance "$instance" -generation "$generation"
# $closed_generation 取上面 close 的输出
gate wait -instance "$instance" -generation "$closed_generation" -timeout 5m
```

- `close` 原子冻结请求级准入。新 HTTP 请求返回 `503`、`Retry-After: 1`、`Cache-Control: no-store`，包括复用已建立连接发送的请求。已准入请求继续转发。使用两个域名的 `/api/status` 核对收到门禁 `503`，同时核对旧 MyAPI 无对应代理请求。隔离验收还可同时检查已准入的长 SSE 首帧、末帧和完整结束。
- `wait` 退出 `0` 表示读取到相同的已关闭实例和代次，且 `active=0`、`uncertain=0`。退出 `2` 表示等待超时，退出 `3` 表示活动请求已清零但存在未确认结果。退出 `1` 表示控制面错误、实例已变、代次不符或门禁已重新开放。有可读快照时输出最近一行状态，错误原因写入 stderr。超时或失败均不会自动开门。停止旧版前回读同一实例和代次。
- `active` 覆盖从准入到 HTTP 转发结束的区间，包括 SSE 和经门禁的升级连接。`uncertain` 计入已准入请求的 I/O 失败、可见的客户端取消或下游刷新失败、已结束的 HTTP Upgrade，以及只靠连接关闭表示响应结束的流。一个请求最多计一次。该计数在实例生命周期内保留。`close` 或 `open` 均不会清零，门禁重启会丢失原观测。门禁与 Nginx 均关闭上游请求重试，传输错误后由运维先确认原请求结果。
- 即使 HTTP 转发正常结束，也要核对在途旧连接、旧 MyAPI/上游终止记录、尚未入账的用量和退款、批量写入、异步任务及其他落库后台工作。按旧实例的实际设置，用现有应用和账务诊断查核请求 ID、任务状态和待写计数。客户端断开或读到响应时，旧应用仍可能执行或结算。无法确认旧后台已排空、旧代理请求已完成或账务已按约定落库时，停止切换并保留原实例运行。
- 门禁进程故障、重启、管理 socket 异常或 ingress 回退造成状态世代丢失时，当前排空证明失效。不得用新进程的空计数覆盖旧证据。只有重新完成首次启用的范围确认和旧请求收尾核查后，才能开启新一轮排空。异常 socket 文件只能在确认原进程已退出且由受控目录管理时清理。
- 超时、未确认结果或其他中止条件出现时，先确认旧 PID、配置和数据库仍是本轮原实例，候选未启动。使用该轮同一 `instance` 及当前关闭代次执行 `gate open -instance "$instance" -generation "$closed_generation"`，并回读 `accepting=true`、旧 PID 未变、两个域名的原无副作用健康结果。原活动请求可继续结束。若状态或实例已变，先核对实际路由与旧实例身份，再按已核准的恢复流程恢复流量。

所有外部入口和后台前提均获证实后，才按仓库既有升级流程对旧进程发信号、核对正常退出、生成并校验最终离线备份，然后启动候选。候选健康和账务验收完成前保持门禁关闭。已停止旧实例后的回滚要按既有数据和账务回滚流程处理，避免让两个实例同时写同一份数据。若需撤下门禁，在旧实例健康、获准恢复原入口后使用事先保存的配置，待经门禁的最后一批连接自然结束，再停止门禁。
