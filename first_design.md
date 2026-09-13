可以把范围收敛成三个核心问题：

1. **管理 Docker 原生资源**：Container、Compose Project、Image。
2. **把指定资源授权给指定 Agent**：支持临时授权和长期授权。
3. **授权完成后生成一句话**：复制给 Agent，Agent 立即获得对应资源的操作能力。

下面是一版适合作为 MVP 的技术需求。

# 轻量 AI Docker Manager 技术需求

## 1. 产品定位

实现一个类似 Portainer 的轻量 Docker 管理界面，同时把 AI Agent 作为一种正式客户端。

管理员可以在容器、Compose 项目或镜像页面创建 AI 授权：

```text
容器 nginx

授权给：Claude Code
权限：查看状态、查看日志、重启
有效期：1 小时
```

系统生成：

```text
请使用 Docker Manager 管理容器 nginx，允许查看日志和重启，有效期 1 小时：
https://docker.example.com/invite/iv_xxxxx
```

将这句话粘贴给 Claude Code 后，它即可开始操作。

产品本身不负责运行大模型，也不需要内置复杂聊天系统。Agent 在外部完成推理，Docker Manager 只负责：

```text
资源管理
授权控制
安全执行
审计记录
```

---

# 2. 核心设计原则

## 2.1 只使用 Docker 原生概念

第一版只支持：

| 资源              | 含义                   |
| --------------- | -------------------- |
| Container       | 一个实际 Docker 容器       |
| Compose Project | 一个 Docker Compose 项目 |
| Image           | 本地镜像或镜像仓库引用          |

不引入 Deployment、Application、Build、Pipeline 等额外抽象。

## 2.2 API 是唯一能力底座

所有操作最终走同一套应用服务：

```text
Web UI
REST API
MCP
Skill Connector
     │
     ▼
统一业务服务
     │
     ▼
授权检查
     │
     ▼
Docker Engine
```

不要让 MCP、REST 和 Skill 各自实现一套 Docker 操作和权限逻辑。

## 2.3 Agent 永远不能直接访问 docker.sock

Agent 只能访问 Docker Manager 提供的受控接口：

```text
错误方案：

Agent ── docker.sock ── Docker Engine


正确方案：

Agent ── API/MCP ── Authorization ── Docker Adapter ── Docker Engine
```

Docker Manager 自己拥有 Docker 权限，并负责判断 Agent 是否可以执行某个操作。

## 2.4 授权必须精确到“资源 + 操作”

一个授权不是简单的 API Key，而是：

```text
哪个 Agent
可以操作哪个 Docker 资源
允许执行哪些动作
授权何时失效
```

---

# 3. 核心资源与操作

## 3.1 Container

支持基础管理：

| 权限类别 | 操作                    |
| ---- | --------------------- |
| 查看   | 状态、基础信息、端口、镜像、日志、资源占用 |
| 运行   | start、stop、restart    |
| 调试   | exec                  |
| 管理   | remove                |

建议第一版不支持 AI 修改容器底层配置，也不支持 AI 直接创建任意特权容器。

### 容器授权规则

容器授权绑定实际 `container_id`：

```text
resource_type = container
resource_key  = host_id + container_id
```

容器被删除并重新创建后，即使名字相同，也视为新资源，原授权自动失效。

这样可以避免：

```text
旧容器 nginx 被删除
新容器也叫 nginx
旧授权意外作用于新容器
```

如果希望授权在重新部署后继续生效，应当授权整个 Compose Project，而不是某个 Compose 容器。

---

## 3.2 Compose Project

Compose Project 对应：

```text
docker compose -p immich ...
```

支持：

| 权限类别 | 操作                 |
| ---- | ------------------ |
| 查看   | 项目状态、服务列表、容器状态、日志  |
| 运行   | start、stop、restart |
| 部署   | pull、up、recreate   |
| 管理   | down、删除项目          |

Compose 授权默认覆盖项目中的所有服务和容器：

```text
Compose Project: immich

├── immich-server
├── postgres
├── redis
└── machine-learning
```

Agent 获得 Compose Project 的日志权限后，可以查看该项目下所有服务的日志，但看不到其他 Compose 项目。

### Compose 项目标识

使用：

```text
host_id + compose_project_name
```

Compose 容器可以通过 Docker 标签识别：

```text
com.docker.compose.project
com.docker.compose.service
```

### Compose 管理范围

建议把 Compose 项目分成两类：

#### Managed Compose

由本系统创建或导入，系统保存：

```text
compose.yaml
项目名称
环境变量配置
项目工作目录
```

可以执行完整的：

```text
pull
up
recreate
down
```

#### External Compose

由外部命令启动，只能通过 Docker 标签发现。

第一版对这类项目只提供：

```text
查看状态
查看日志
操作现有容器
```

要进行重新部署，用户需要先把 Compose YAML 导入系统。

原因是 Docker Engine 本身并不会可靠保存完整的原始 Compose 配置。

---

## 3.3 Image

镜像管理支持：

| 权限类别 | 操作                   |
| ---- | -------------------- |
| 查看   | inspect、查看大小、标签和创建时间 |
| 拉取   | pull                 |
| 删除   | remove               |

第一版不建议开放给 AI：

```text
image prune
system prune
批量删除所有未使用镜像
```

这些操作影响范围过大，不适合资源级授权。

### 镜像授权范围

已有镜像使用：

```text
image_id 或 digest
```

镜像拉取使用 repository 范围：

```text
ghcr.io/company/myapp
```

例如：

```text
允许：
ghcr.io/company/myapp:*

不允许：
其他仓库镜像
```

Agent 的镜像列表也必须经过过滤，不能因为获得一个镜像权限，就看到整个 Docker 主机上的镜像名称。

---

# 4. 权限模型

为了保持 UI 简单，可以提供三个权限预设，后端仍然保存具体 action。

## 4.1 权限预设

### 只读

```text
查看状态
查看基础信息
查看日志
查看资源占用
```

### 运行

包含只读，并增加：

```text
start
stop
restart
Compose pull/up
```

### 完整管理

包含运行，并增加：

```text
exec
remove
Compose down
镜像删除
```

其中高风险权限默认不勾选：

```text
container.exec
container.remove
compose.down
image.remove
```

用户可以在高级设置中逐项调整。

## 4.2 后端权限表示

```yaml
grant:
  id: gr_xxxxx
  agent_id: agent_claude_mac

  resource:
    type: container
    key: host01/container_id_abc

  actions:
    - container.read
    - container.logs
    - container.stats
    - container.restart

  expires_at: 2026-09-05T18:00:00+08:00
  status: active
```

权限判断统一使用：

```text
Agent × Resource × Action
```

例如：

```text
agent_claude_mac
是否拥有
container_abc
的
container.restart
权限
```

---

# 5. 临时授权和长期授权

临时授权和长期授权共用同一个 Grant 模型，主要区别是有效期和凭证续期方式。

## 5.1 临时授权

用户可以选择：

```text
10 分钟
1 小时
24 小时
7 天
```

示例：

```yaml
mode: temporary
expires_at: 2026-09-05T18:00:00+08:00
```

到期后：

```text
资源从 Agent 的授权列表中消失
所有相关 API 和 MCP 调用立即被拒绝
不需要人工回收 Token
```

## 5.2 长期授权

长期授权表示：

```yaml
mode: persistent
expires_at: null
```

但它不等于“永远不会失效”。

管理员可以随时：

```text
暂停
撤销
修改权限
```

长期授权必须绑定到一个已经注册的 Agent，例如：

```text
Claude Code / MacBook
Codex / Development Server
OpenCode / NAS
```

不建议创建“任何拿到链接的人都可以长期使用”的授权。

## 5.3 Grant 和 Agent 凭证分离

一个 Agent 可以拥有多个 Grant：

```text
Claude Code / MacBook
├── nginx：长期，只读 + 重启
├── immich：临时 1 小时，查看日志
└── myapp-image：长期，允许 pull
```

Agent 凭证只用于证明：

```text
“我是 Claude Code / MacBook”
```

Grant 决定：

```text
“我现在能操作什么”
```

---

# 6. “复制一句话给 Agent”如何实现

## 6.1 Agent 需要进行一次初始化

要可靠做到以后每次都只粘贴一句话，Agent 端需要先进行一次连接配置。

可以提供两种接入方式。

### MCP 模式

为 Agent 配置一次远程 MCP：

```text
https://docker.example.com/mcp
```

配置完成后，Agent 至少拥有几个基础工具：

```text
claim_invite
list_authorized_resources
list_active_grants
```

### Skill + API 模式

安装一个轻量 Skill，并配套一个小型 API 客户端：

```text
docker-manager skill
+
dockai helper
```

Skill 负责识别邀请链接和操作流程，helper 负责：

```text
安全保存凭证
兑换邀请
调用 REST API
刷新 Token
```

单纯的 Markdown Skill 不适合直接保存长期凭证，因此最好配套一个很小的客户端程序。

## 6.2 后续授权只需要一句话

用户在容器页面点击：

```text
授权给 AI
```

选择：

```text
Agent：Claude Code / MacBook
权限：日志、状态、重启
有效期：1 小时
```

系统生成：

```text
请管理 Docker 容器 nginx，允许查看状态、日志和重启，有效期 1 小时：
https://docker.example.com/invite/iv_7FKs92
```

Agent 收到后调用：

```text
claim_invite("https://docker.example.com/invite/iv_7FKs92")
```

服务端把 Grant 绑定到该 Agent。

随后 Agent 可以直接调用：

```text
container_logs
container_inspect
container_restart
```

不需要为每个容器重新配置 MCP。

---

# 7. Invitation 设计

邀请链接不能直接包含真正的长期 API Token。

## 7.1 邀请属性

```yaml
invite:
  id: iv_7FKs92
  grant_id: gr_xxxxx
  bound_agent_id: agent_claude_mac
  expires_at: 2026-09-05T17:10:00+08:00
  one_time: true
```

邀请链接应当：

```text
只能使用一次
默认 10 分钟内有效
可以绑定指定 Agent
服务端只保存 Token Hash
兑换后立即失效
```

即使聊天记录之后泄露，旧邀请链接也不能再次兑换。

## 7.2 邀请链接不是授权有效期

需要区分：

```text
邀请有效期：10 分钟
授权有效期：1 小时或长期
```

邀请只负责让 Agent 领取 Grant。

Grant 的有效期独立计算。

---

# 8. MCP 和 Skill + API 的职责

最终建议不是二选一，而是：

| 层              | 职责                   |
| -------------- | -------------------- |
| REST API       | 唯一业务能力底座             |
| MCP            | Agent 首选结构化工具接口      |
| Skill          | 教 Agent 如何识别邀请和完成操作  |
| Helper/CLI     | Skill 模式下保存凭证并调用 API |
| Grant Engine   | 统一权限判断               |
| Docker Adapter | 真正执行 Docker 操作       |

具体结构：

```text
                 Docker Manager UI
                         │
                         ▼
                   REST API
                         │
                  Application Service
                         │
                   Grant Engine
                         │
            ┌────────────┴────────────┐
            ▼                         ▼
       Docker SDK              docker compose CLI
            │                         │
            └────────────┬────────────┘
                         ▼
                    Docker Engine


Agent
  ├── Remote MCP ────────────────┐
  └── Skill + Helper + REST ─────┤
                                 ▼
                       Application Service
```

MCP 和 REST 不应该分别操作 Docker，而应该调用同一套服务函数。

---

# 9. MCP 工具设计

第一版工具数量控制在二十个以内。

## 基础工具

```text
claim_invite
list_authorized_resources
list_active_grants
```

## Container 工具

```text
container_get
container_logs
container_stats
container_start
container_stop
container_restart
container_exec
container_remove
```

## Compose 工具

```text
compose_get
compose_logs
compose_start
compose_stop
compose_restart
compose_pull
compose_up
compose_down
```

## Image 工具

```text
image_get
image_pull
image_remove
```

不建议提供一个万能工具：

```text
docker_command(command: string)
```

因为这等于绕过了权限模型。

每个工具都应对应一个明确 action，例如：

```text
container_restart
    ↓
container.restart
```

---

# 10. Agent 可见性规则

权限不仅控制“能不能操作”，还必须控制“能不能看到”。

例如 Agent 只被授权 nginx：

```text
授权：
container nginx

未授权：
mysql
redis
portainer
```

那么：

```text
list_authorized_resources
```

只返回 nginx。

Agent 不能通过：

```text
container list
搜索
错误信息
日志接口
统计接口
```

推断出其他容器的存在。

MCP 的 `tools/list` 可以根据当前 Grant 返回工具并集，但每次执行仍然必须再次检查权限。

不能只依赖“没有把工具告诉 Agent”，因为 Agent 仍然可能手工构造请求。

---

# 11. Web 管理界面

## 11.1 资源页面

主要页面：

```text
Containers
Compose
Images
Agents
Audit
Settings
```

## 11.2 AI Access 面板

每个 Container、Compose Project 和 Image 页面都增加：

```text
AI Access
────────────────────────────────

Claude Code / MacBook
长期授权
查看、日志、重启
Active
[修改] [撤销]

Codex / Server
临时授权
剩余 37 分钟
查看、日志
[撤销]

[+ 创建 AI 授权]
```

## 11.3 创建授权

表单只保留几个核心项：

```text
Agent
资源
权限预设
高级权限
有效期
```

创建完成后显示：

```text
请使用 Claude Code 管理容器 nginx：
https://docker.example.com/invite/iv_xxxxx

[复制]
```

## 11.4 Agent 管理页面

显示：

```text
Agent 名称
Agent 类型
首次注册时间
最后访问时间
当前授权数
状态
```

支持：

```text
禁用 Agent
撤销全部授权
重新生成凭证
删除 Agent
```

---

# 12. 安全要求

## 12.1 Docker 信息不能原样暴露

不要直接把完整的 Docker `inspect` JSON 返回给 Agent。

完整 inspect 可能包含：

```text
环境变量中的密码
宿主机目录
内部网络配置
Registry 信息
```

应当提供规范化后的安全响应：

```json
{
  "name": "nginx",
  "status": "running",
  "image": "nginx:latest",
  "ports": ["80:8080"],
  "started_at": "...",
  "restart_count": 0
}
```

环境变量值默认不返回。

## 12.2 exec 默认关闭

`container.exec` 风险很高，因为它几乎等于获得容器内部 Shell。

要求：

```text
默认不授权
单独勾选
限制执行超时
限制输出大小
记录命令
禁止无限交互会话
```

第一版可以只支持非交互命令：

```text
exec(command, timeout)
```

不支持长期 TTY 会话。

## 12.3 禁止高影响范围操作

第一版 Agent API 不提供：

```text
docker system prune
docker image prune -a
docker volume prune
删除所有容器
任意 Docker API 代理
任意宿主机 Shell
```

## 12.4 每次请求必须检查 Grant

不能只在邀请兑换时检查一次。

每次 API 或 MCP 调用都要检查：

```text
Agent 是否启用
Grant 是否存在
Grant 是否过期
Grant 是否撤销
资源是否匹配
Action 是否允许
```

这样用户撤销授权后，下一次请求立即失败。

---

# 13. 审计日志

每次 Agent 操作都记录：

```yaml
audit:
  agent: Claude Code / MacBook
  grant_id: gr_xxxxx
  resource: container/nginx
  action: container.restart
  time: 2026-09-05T17:12:31+08:00
  result: success
  parameters:
    container_id: abc123
```

对于 exec：

```text
记录命令
记录退出码
记录执行时间
限制保存的输出长度
```

管理界面可以按：

```text
Agent
资源
操作
时间
成功或失败
```

进行过滤。

---

# 14. 简洁实现方案

## 14.1 后端

建议使用 Go：

```text
Go
Docker Engine SDK
SQLite
HTTP REST API
MCP Server
```

原因是：

```text
Docker SDK 成熟
容易编译成单文件
适合运行系统管理服务
并发和日志流处理简单
部署依赖少
```

核心模块控制在六个：

```text
1. Resource Service
2. Docker Adapter
3. Compose Adapter
4. Grant Engine
5. Agent Connector
6. Audit Service
```

## 14.2 Docker 操作

Container 和 Image：

```text
Docker Engine SDK
```

Compose：

```text
受控调用 docker compose CLI
```

Compose 命令必须由程序组装，不允许 Agent 提供任意 CLI 参数。

例如 Agent 调用：

```text
compose_up(project_id)
```

后端转换成固定命令：

```bash
docker compose \
  --project-name immich \
  --file /data/compose/immich/compose.yaml \
  up -d
```

## 14.3 数据存储

MVP 使用 SQLite，核心表：

```text
agents
grants
invites
compose_projects
audit_logs
```

简化关系：

```text
Agent
  └── Grant
        ├── Resource
        ├── Actions
        └── Expiration

Grant
  └── Invite
```

## 14.4 前端

使用：

```text
React
TypeScript
```

通过 REST API 管理资源和授权。

日志和实时状态可以使用：

```text
Server-Sent Events
```

第一版不一定需要 WebSocket。

## 14.5 部署

先支持单机 Docker Engine：

```yaml
services:
  docker-manager:
    image: example/docker-manager
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - manager-data:/data
    ports:
      - "8080:8080"
```

需要明确提醒：挂载 docker.sock 意味着 Docker Manager 服务本身具有宿主机高权限，因此必须：

```text
限制管理端口访问
启用 HTTPS
做好用户认证
及时升级
```

---

# 15. MVP 明确不做的功能

为了避免变成另一个复杂 Portainer，第一版不做：

```text
Kubernetes
Docker Swarm
多级企业 RBAC
GitOps
代码仓库管理
镜像构建流水线
Volume 和 Network 授权
Registry 管理平台
内置大模型聊天
多 Agent 协作
任意 Docker API 转发
宿主机 Shell
```

也不需要先支持多主机。

第一版做好：

```text
一个 Docker 主机
Container
Compose
Image
AI 授权
一句话接入
操作审计
```

就已经形成完整产品闭环。

