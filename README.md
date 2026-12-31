# quota-pilot

简体中文 | [English](README.en.md)

quota-pilot 是 [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI)（CPA）的调度插件，用于管理 Claude 和 Codex 的 OAuth 账号。它让每个会话固定使用同一账号，并将新会话分配给额度最可能过期浪费的账号。插件内置管理面板。

- **额度感知：** 读取每个账号的 5-hour、Weekly、Monthly 额度窗口，以及按模型（Sonnet、Opus 等）划分的额度窗口。新会话默认分配给 Weekly 额度最早重置的账号，也可以改用其他策略。
- **会话感知：** 同一 Claude Code 或 Codex 会话（包括其子代理）的请求使用同一账号，以保持提示词缓存有效。额度变化不会使进行中的会话切换账号。
- **故障感知：** 处理 401/403、429、5xx，以及已移除或已停用的凭据。发生网络错误时先在原账号重试；临时故障只对当前请求进行故障转移；只有确认的持续性故障才会使会话更换账号。
- **ID 映射（可选）：** 客户端与 Claude 使用不同的 ID（工具、消息、会话、设备、请求等），格式保持不变，下一轮请求中自动还原。默认关闭。
- **无需修改 CPA：** 以 CPA 原生插件形式运行（ABI v2、schema 16），可由官方 CPA v8.1.30 及更高版本直接加载。

- **作者：** sheyestherrr（派生自 [kpatdev/quota-router](https://github.com/kpatdev/quota-router)，后者派生自 Shreyash/[webdevcaptain](https://github.com/webdevcaptain) 的 quota-reset-router）
- **许可证：** [MIT](LICENSE)

> 本项目与 Anthropic、OpenAI 和 CLIProxyAPI 均无隶属关系，也未获其认可。通过代理使用订阅凭据前，请先查阅各服务商的条款。

![总览页](docs/screenshots/zh-CN/overview-desktop-dark.png)

## 目录

- [路由机制](#路由机制)
- [安装](#安装)
- [Docker](#docker)
- [管理面板](#管理面板)
- [配置](#配置)
- [与 kpatdev-quota-router 共存](#与-kpatdev-quota-router-共存)
- [从 quota-reset-router 迁移](#从-quota-reset-router-迁移)
- [安全与隐私](#安全与隐私)
- [兼容性](#兼容性)
- [限制](#限制)
- [开发](#开发)

## 路由机制

对于每个 Claude 或 Codex 请求，CPA 会向插件提供可用账号。插件根据内存中的数据作出选择，不发起网络请求：

1. **会话识别。** 插件从请求头中识别会话，优先级与 CPA 一致：`X-Claude-Code-Session-Id`、Codex 的 `Session-Id` 和线程请求头、通用会话请求头。会话 ID 与客户端 API 密钥一起计算哈希，因此不同客户端不会共用会话。单次请求的 ID 会被忽略。
2. **会话亲和。** 如果会话绑定的账号仍然可用，则选择该账号。Claude Code 子代理没有自己的绑定时，继承父会话的账号。
3. **故障处理。**
   - 发生网络错误（连接被拒绝、重置或中断，代理不可用等）时，请求先在原账号重试 `network_retries` 次（默认 2 次，间隔 0.5 秒和 1 秒），仍失败才进行故障转移，绑定保持不变。带有 HTTP 状态码的错误不重试。
   - 绑定的账号暂时不可用时，保留绑定，仅对当前请求进行故障转移。这类情况包括：触发速率限制、因 5xx 或网络错误触发熔断、等待确认额度重置。
   - 账号额度耗尽、凭据被拒绝（401/403）、账号被移除或停用、账号无法提供所请求的模型时，会话重新绑定到其他账号。具体行为由 `rebind_policy` 控制。
4. **新会话。** 在额度数据有效的账号中，按策略选择：

   | 策略 | 选择的账号 |
   |---|---|
   | `reset_first`（默认） | Weekly（或 Monthly）额度最早重置的账号，使额度在过期前得到使用 |
   | `quota_pressure` | 剩余百分比 ÷ 距重置小时数最高的账号，按额度过期的速度使用额度 |
   | `balanced` | 与 `reset_first` 相同，但 5-hour 额度用量超过软上限的账号排在最后 |
   | `manual_priority` | 先按 `account_priority` 排序，再使用以上策略之一 |

   CPA 自身的凭据 `priority` 层级始终优先。只要还有其他就绪账号，剩余额度低于 `new_session_min_remaining`（默认 5%）的账号就不接收新会话。
5. **交还 CPA。** 插件没有可信的选择依据时，请求交还 CPA 自身的路由处理。这类情况包括：尚无有效额度数据、候选账号来自多个服务商、WebSocket 已由 CPA 固定账号。插件的选择不会比 CPA 自身的选择更差。

额度数据的来源：
- 后台轮询。插件向 `api.anthropic.com/api/oauth/usage` 和 `chatgpt.com/backend-api/wham/usage` 发送只读的 `GET` 请求。轮询按 `poll_interval` 定时执行，在每次额度重置前后执行，也可以手动触发。启用 `exclusive_accounts` 后，仅在必要时轮询，见[下文](#exclusive_accounts)。
- 正常响应中的速率限制响应头（`passive_quota`）。

插件不会通过推理请求测量额度，也不会刷新或写入凭据。重置时间已过不等于额度已重置，插件只以新数据为准；启用 `exclusive_accounts` 后除外。

完整流程见 [docs/architecture.md](docs/architecture.md)。在“路由记录”页的决策详情中，可以查看每个请求选择某个账号的原因，以及跳过其他账号的原因。

## 安装

1. 从[最新版本](https://github.com/sheyestherrr/quota-pilot/releases/latest)下载适用于当前平台的 `quota-pilot_<version>_<os>_<arch>.zip`，并使用 `checksums.txt` 校验。发布版本提供 Linux 和 Windows 版本，macOS 版本需自行构建，见 [macOS](#macos)。如需验证构建来源，执行 `gh attestation verify <zip> --repo sheyestherrr/quota-pilot`。
2. 将 `quota-pilot.so`（Linux）、`.dylib`（macOS）或 `.dll`（Windows）解压到 CPA 的插件目录（`plugins.dir`）。插件必须是普通文件，CPA 不加载符号链接。
3. 将以下内容合并到 `config.yaml`：

   ```yaml
   plugins:
     enabled: true
     dir: plugins
     configs:
       quota-pilot:
         enabled: true
         priority: 10
         mode: shadow      # 仅记录决策；确认无误后改为 active
   ```

4. 重启 CPA，打开[管理面板](#管理面板)。在 `shadow` 模式下，“路由记录”页显示插件*原本会*选择的账号。确认结果符合预期后，在管理面板的“设置”页或 `config.yaml` 中设置 `mode: active`。

`priority` 决定插件的先后顺序，与账号无关。CPA 按 `priority` 从高到低调用调度插件，并采用第一个给出结果的插件。

## Docker

### 通过自定义商店安装

本仓库发布包含各平台 ZIP 和 `checksums.txt` 的版本后，在 CLIProxyAPI 的插件商店中添加以下自定义商店地址：

```text
https://raw.githubusercontent.com/sheyestherrr/quota-pilot/main/registry.json
```

也可以将以下设置合并到现有 Docker 部署的 `config.yaml`，并保留已有的商店源和插件配置：

```yaml
plugins:
  enabled: true
  dir: /CLIProxyAPI/plugins
  store-sources:
    - https://raw.githubusercontent.com/sheyestherrr/quota-pilot/main/registry.json
  configs:
    quota-pilot:
      enabled: true
      priority: 10
      mode: shadow
```

`/CLIProxyAPI/plugins` 必须挂载到持久化的主机目录或 Docker 卷。修改部署配置后重启 CPA，再从商店安装 **Quota Pilot**。安装后打开管理面板，照常使用命令行客户端，并在“路由记录”页检查决策。确认无误后，在“设置”页切换为 `active`。

`registry.json` 推送到 `main` 后，上述地址才会生效。仅有清单无法安装未发布的插件：商店从本仓库最新的 GitHub 正式版本下载二进制文件。

### 手动安装

[`deploy/docker-compose.yml`](deploy/docker-compose.yml) 使用官方 `eceasy/cli-proxy-api` 镜像运行插件：

```sh
mkdir -p plugins auths
cp quota-pilot.so plugins/          # linux_amd64 或 linux_arm64 版本
cp deploy/config.example.yaml config.yaml    # 设置 api-keys 和管理密钥
docker compose -f deploy/docker-compose.yml up -d
```

插件状态（会话绑定、额度缓存、用量历史、ID 映射密钥）写入 `plugins/quota-pilot-data/`，该目录位于 compose 文件已挂载的 `plugins` 卷中。执行 `docker restart`、`docker compose down`/`up` 或升级镜像后，绑定仍然保留。`tests/docker_persistence.py` 使用官方镜像验证这一行为。如需更换状态目录，设置 `state_dir` 并挂载对应路径。两个 CPA 容器不能共用同一状态目录，否则第二个容器不会持久化状态，管理面板会显示相应提示。

## 管理面板

登录 CPA 管理页面（`http://<cpa-host>:8317/management.html`）后，在菜单中打开 **Quota Pilot**。也可以直接访问 `http://<cpa-host>:8317/v0/resource/plugins/quota-pilot/index.html`。使用 [CPAMP](https://github.com/cpamp-hq/cpamp) 时，将地址替换为 CPAMP 的地址。

CPA 要求访问插件数据时提供管理密钥。管理面板按以下顺序获取密钥：
1. **自动读取。** 登录管理页面时勾选“记住密码”（CPAMP 中为“记住凭证”），管理面板即可直接打开。支持 CPA 官方面板和 CPAMP。
2. **输入一次。** 无法自动读取时，管理面板会说明原因并要求输入密钥。验证通过后，密钥保存在当前浏览器中，以后无需再次输入。请输入在当前地址登录管理页面时使用的密码：经 CPAMP 访问时为 CPAMP 的管理员密钥，不是 CPA 的管理密钥。

以下情况需要重新输入：更换浏览器或访问地址、清除浏览器数据、更换密钥。在“设置”页面可以清除已保存的密钥。

管理面板支持简体中文和英文，默认为简体中文。在侧边栏底部切换语言，所选语言保存在当前浏览器中。

| 页面 | 内容 |
|---|---|
| 总览 | 各服务商的账号健康状况、**下一个新会话**将使用的账号及原因、活动会话、下次重置时间 |
| 账号与额度 | 所有额度窗口及重置时间、消耗速度估算（按当前速度的耗尽时间）、单账号刷新、详情侧栏 |
| 会话 | 已绑定的会话（哈希 ID）、账号、客户端、子代理层级、最近一次结果；可清除绑定，可查看每个会话的 ID 映射情况 |
| 路由记录 | 路由决策及筛选；决策详情列出排序结果、每个被跳过的账号及原因 |
| 用量 | 最近 6 小时、24 小时或 7 天内各账号的请求数、失败数、Token 数、缓存读取、亲和命中和账号切换 |
| 设置 | 所有选项及校验、策略模拟器、导出已脱敏的状态 |

支持浅色和深色主题，在 CPAMP 中自动跟随其主题；适配桌面端和移动端：

| | |
|---|---|
| ![账号页](docs/screenshots/zh-CN/accounts-desktop-light.png) | ![路由记录页](docs/screenshots/zh-CN/activity-desktop-dark.png) |
| ![用量页](docs/screenshots/zh-CN/usage-desktop-dark.png) | ![设置页](docs/screenshots/zh-CN/settings-desktop-light.png) |

<p>
<img src="docs/screenshots/zh-CN/overview-mobile-dark.png" width="200" alt="移动端总览页">
<img src="docs/screenshots/zh-CN/accounts-mobile-light.png" width="200" alt="移动端账号页">
<img src="docs/screenshots/zh-CN/sessions-mobile-dark.png" width="200" alt="移动端会话页">
</p>

设置通过 CPA 自身的 `PATCH /v0/management/plugins/quota-pilot/config` 保存，因此 `config.yaml` 始终是唯一的配置来源。CPA 移除该接口后，自动改用 `/v8/management/config`。CPA 无需重启即可重新加载插件，会话绑定和额度数据在重新加载后保留。

## 配置

额度轮询依次使用账号的 `proxy_url`（`http`、`https`、`socks5` 或 `socks5h`；CPA 还支持 `direct` 和 `none`）、`http.ProxyFromEnvironment` 和直连。账号代理设置无效时，轮询失败并返回 `invalid_proxy_url`。原生调度器 API 不单独提供 CPA 的全局 `proxy-url`。CPA 的 `host.http.do` 回调会跟随重定向且无法关闭，使用它会失去对 Bearer 令牌的重定向保护，因此轮询不使用该回调。轮询需要代理时，设置账号代理或进程的环境变量代理。设置了 `base_url` 的账号不参与轮询。

所有配置项位于 `plugins.configs.quota-pilot` 下。其中 `enabled` 和 `priority` 由 CPA 管理。

| 配置项 | 默认值 | 允许的值 | 用途 |
|---|---|---|---|
| `mode` | `shadow` | `shadow`、`active` | `shadow` 仅记录决策；`active` 实际执行路由 |
| `strategy` | `reset_first` | `reset_first`、`quota_pressure`、`balanced`、`manual_priority` | 新会话策略 |
| `manual_priority_base` | `reset_first` | `reset_first`、`quota_pressure`、`balanced` | `manual_priority` 下优先级相同时使用的策略 |
| `account_priority` | `{}` | 账号 ID → −1000..1000 | 插件内的账号优先级，数值大者优先；仅用于 `manual_priority` |
| `account_alias` | `{}` | 账号 ID → 不超过 40 个字符 | 管理面板中的显示名称 |
| `new_session_min_remaining` | `5` | 0–50 | 剩余额度百分比下限；有其他就绪账号时，低于该值的账号不接收新会话 |
| `pressure_min_hours` | `0.5` | 0.1–24 | `quota_pressure` 中距重置小时数的下限 |
| `balanced_five_hour_soft_limit` | `85` | 50–100 | 5-hour 额度已用百分比的软上限；超过后，`balanced` 将账号排在最后 |
| `network_retries` | `2` | 0–5 | 发生网络错误时在原账号重试的次数，见下文；`0` 表示不重试 |
| `schedule_across_priorities` | `true` | 布尔值 | 允许 CPA 提供较低优先级层级的账号，供插件故障转移 |
| `affinity_enabled` | `true` | 布尔值 | 使会话固定使用同一账号 |
| `affinity_ttl` | `3h` | 5m–168h | 绑定在空闲多长时间后过期 |
| `affinity_scope` | `model` | `model`、`provider` | 按模型绑定，或每个会话的所有模型使用同一账号 |
| `affinity_inherit_parent` | `true` | 布尔值 | 子代理初始使用父会话的账号 |
| `affinity_max_sessions` | `20000` | 100–200000 | 绑定数量上限；超出后淘汰最久未使用的绑定 |
| `rebind_policy` | `conservative` | `conservative`、`eager`、`never` | 会话更换账号的条件，见下文 |
| `passive_quota` | `true` | 布尔值 | 在两次轮询之间，从响应头获取额度 |
| `exclusive_accounts` | `false` | 布尔值 | 账号仅通过本 CPA 使用；启用后空闲账号不轮询，见下文 |
| `poll_interval` | `5m` | 1m–24h | 额度刷新间隔 |
| `passive_skip` | `1m` | 0s–1h | 响应头在该时长内更新过账号时，跳过一次定时轮询；`0` 表示禁用 |
| `passive_skip_max` | `30m` | 1m–24h | 距上次成功轮询超过该时长时，不再跳过轮询 |
| `max_age` | `10m` | `poll_interval`–168h | 额度数据的有效期；数据过期的账号通常不接收新会话，数据更新后自动恢复 |
| `request_timeout` | `10s` | 1s–30s | 单次额度请求的超时时间 |
| `id_mapping` | `false` | 布尔值 | 启用 Claude 会话的 ID 映射，见下文 |
| `id_mapping_per_account` | `true` | 布尔值 | 同一会话在不同账号上使用不同的 ID；仅用于 `id_mapping` |
| `state_dir` | `plugins/quota-pilot-data` | 路径 | 持久化状态目录 |
| `activity_retention` | `1000` | 100–20000 | “路由记录”页保留的决策数量 |
| `history_retention` | `168h` | 1h–720h | 用于图表和消耗速度估算的用量与额度历史的保留时长 |

`rebind_policy`：
- `conservative`：仅在确认额度耗尽、凭据被拒绝、账号被移除或停用、账号不再提供该模型时，会话才更换账号。
- `eager`：除上述情况外，临时故障转移在其他账号上成功后，会话也更换账号。
- `never`：按请求进行故障转移，但保留绑定，除非账号被移除。

<a id="exclusive_accounts"></a>
`exclusive_accounts` 适用于仅通过本 CPA 使用的账号。这类账号没有新请求时，额度不会变化，因此无需定时轮询：

```yaml
exclusive_accounts: true
passive_quota: true
poll_interval: 6h
max_age: 24h
```

- 额度以响应头为准。到达重置时间 1 分钟后，该窗口视为未使用。
- Claude 的 Weekly 额度每周在固定时间重置，插件据此推算下次重置时间。Claude 的 5-hour 额度和 Codex 的额度在下一次请求后才有新的重置时间。
- 以下情况仍会轮询：
  - 新账号，或凭据更换为另一个上游账号；
  - 已使用的额度窗口未包含在响应头中（例如 Sonnet 和 Opus 的单独额度），两次轮询至少间隔 `poll_interval`；
  - 凭据曾被拒绝，需要验证；
  - 在管理面板中手动刷新。
- 轮询失败后逐次延长重试间隔，最长为 `poll_interval`。
- 空闲账号的数据不会过期。仅当账号已使用额度，且数据在 `max_age` 内未能更新时，才视为过期。
- `passive_skip` 和 `passive_skip_max` 不起作用。
- 账号同时在其他位置使用时，请勿启用。
- 服务商提前重置额度或更改套餐后，在管理面板中手动刷新。在 CPA 或 CPAMP 的面板中刷新时，插件无法获取结果。

`network_retries` 由 CPA 的重试轮次执行，因此 CPA 的 `request-retry` 不能小于该值：

```yaml
request-retry: 3
```

- `request-retry` 过小时，网络错误会使请求直接失败，而不会转移到其他账号。设置页会显示提示；CPA 连续两次未执行重试后，插件自动减少重试次数。
- 单次尝试超过 10 秒才失败（例如连接超时）时不重试。
- HTTP 代理以错误状态码拒绝连接（例如 502）时不重试，因为 CPA 不将其视为网络错误。SOCKS5 代理不受影响。
- 同一请求的多次尝试只计为一次失败。账号在 5 分钟内累计 3 次失败后暂停使用 1 分钟，反复出现时逐次延长，最长 10 分钟。

`id_mapping` 使客户端与上游使用不同的 ID，避免通过相同的 ID 将两端的记录对应起来，也避免多个账号因相同的会话 ID 或设备 ID 被关联。上游签发的 ID 在下一轮请求中还原：

| 步骤 | 客户端 | 上游 |
|---|---|---|
| 上游返回工具调用 | 收到 `toolu_01roLg1HNrPF1Q6BghqKWqry` | 发出 `toolu_01D7FLrfh4GYq7yT1ULFeyMV` |
| 客户端在下一轮带回 | 发出 `toolu_01roLg1HNrPF1Q6BghqKWqry` | 收到 `toolu_01D7FLrfh4GYq7yT1ULFeyMV` |

处理范围：

| ID | 位置 | 处理方式 |
|---|---|---|
| 工具、消息、容器 | 请求和响应的正文 | 映射，下一轮还原 |
| 会话、子代理、远程会话和远程容器 | 请求头 `X-Claude-*-Id`、`metadata.user_id` | 映射 |
| 设备、账号 | `metadata.user_id` | 映射；对于 OAuth 账号，CPA 随后替换为账号自身的值 |
| 提示词、客户端请求 | `X-Claude-Code-Prompt-Id`、`X-Client-Request-Id`、计费标签 `cc_prompt_id` | 映射 |
| 上游请求 | 错误事件的 `request_id`、计费标签 `cc_prev_req` | 映射 |
| 上游请求、组织、工作区、用户档案 | 响应头 `request-id`、`x-request-id`、`x-amzn-requestid`、`cf-ray`、`anthropic-organization-id`、`anthropic-workspace-id`、`anthropic-user-profile-id` | 移除 |

- 除上述内容外，请求和响应保持不变。Codex 不受影响。
- 对话文字、工具输入和工具输出中的 ID 不处理，例如文件路径中的会话 ID。Claude Code 任务通知中的工具 ID 除外。
- CPA 的用量记录显示映射后的会话 ID。插件的会话亲和与路由记录不受影响。

在“会话”页选择某个会话的“ID 映射”，可查看该会话的 ID 在客户端和上游分别是什么，以及出现的位置：
- **已映射：** 两端使用不同的值。列出由哪一方签发。
- **已从响应中移除：** 未返回给客户端的响应头。
- **未映射：** 对话内容中出现的会话 ID 等、长度过短的 ID，以及插件不认识但名称像 ID 的字段。

会话更换过账号时，按账号分别列出。记录仅保存在内存中，每种类型保留最近 200 个。

- 更改 `id_mapping` 或 `id_mapping_per_account` 后，请新建会话。进行中的会话可能返回 400。
- 映射使用状态目录中的密钥文件 `idmap.key`，首次启用时自动生成。请备份该文件：丢失后，进行中的会话无法继续使用。
- 密钥文件无法使用时，插件拒绝 Claude 请求，管理面板显示原因。
- 会话切换账号后，新账号看到不同的历史 ID。如果会话因此出错，将 `id_mapping_per_account` 设为 `false`。

更改设置无需重启。可以在管理面板中修改，也可以调用 CPA 的 API：

```text
PATCH /v0/management/plugins/quota-pilot/config
{"mode": "active", "strategy": "quota_pressure"}
```

无效的值会按字段拒绝。`POST /v0/management/plugins/quota-pilot/settings/validate` 只校验更改，不应用更改。

### 管理 API

所有路由位于 `/v0/management/plugins/quota-pilot/` 下，需要 CPA 的管理密钥（`Authorization: Bearer …` 或 `X-Management-Key`）：

`GET status` · `GET overview` · `GET accounts` · `GET sessions` · `GET activity` · `GET decision?id=` · `GET usage?range=6h|24h|7d` · `GET settings` · `POST settings/validate` · `POST refresh` · `POST simulate` · `POST sessions/clear` · `GET export`

`status` 保留原插件 status 路由的字段。

### 停用

```text
PATCH /v0/management/plugins/quota-pilot/enabled
{"enabled": false}
```

CPA 重新加载后恢复使用自身配置的路由。插件状态保留在磁盘上，再次启用时继续使用。

## 与 kpatdev-quota-router 共存

本插件派生自 [kpatdev-quota-router](https://github.com/kpatdev/quota-router)。两者的插件 ID、配置、状态目录和访问路径相互独立，可以同时安装，并随时切换。

1. 保留 `kpatdev-quota-router`，安装本插件。将本插件的 `priority` 设为更高的值，并使用 `mode: shadow`。此时本插件只记录决策，账号仍由 `kpatdev-quota-router` 选择。
2. 在“路由记录”页确认决策符合预期后，将本插件设为 `mode: active`，并停用 `kpatdev-quota-router`。
3. 如需切回，停用本插件，再启用 `kpatdev-quota-router`。无需重新安装，也无需重启 CPA。

- 两个插件不共享会话绑定。切换后，进行中的会话可能更换账号。
- 两个插件同时启用时，各自查询额度。
- 如果启用过 `id_mapping`，切换后请新建会话。
- 官方插件商店中的 **kpatdev Quota Router** 是上游插件，不包含本仓库的功能。

## 从 quota-reset-router 迁移

本插件可以直接替换 quota-reset-router。两者的插件 ID 不同，在插件商店中不会冲突。

1. 停止 CPA。
2. 从插件目录中移除 `quota-reset-router.so`、`.dylib` 或 `.dll`，并添加 `quota-pilot.*`。
3. 将配置块 `plugins.configs.quota-reset-router` 重命名为 `plugins.configs.quota-pilot`。原有配置项（`mode`、`poll_interval`、`max_age`、`request_timeout`）的含义不变，新增配置项均有默认值。
4. 可选：将 `plugins/quota-reset-router-data` 移动到 `plugins/quota-pilot-data`，或将 `state_dir` 设置为原目录。原插件不保存会话状态，因此重新开始只会丢失额度缓存，缓存会在一分钟内刷新。
5. 将调用 `/v0/management/plugins/quota-reset-router/…` 的脚本改为使用新 ID。`status` 保留原有字段。
6. 启动 CPA。使用默认的 `reset_first` 策略时，不带会话请求头的请求与原插件的路由结果一致，但有一处例外：有其他就绪账号时，剩余额度低于 5% 的账号不再接收新会话。设置 `new_session_min_remaining: 0` 可恢复原行为。

与原插件的全部差异见 [CHANGELOG.md](CHANGELOG.md)。

## 安全与隐私

- **机密信息不会离开插件。** OAuth 令牌、刷新令牌、授权请求头、API 密钥、凭据文件、请求正文和提示词文本不会出现在管理面板响应、日志、导出内容或状态文件中。插件测试套件使用模拟机密检查所有管理路由和状态文件。
- **标识符最小化。** 写入状态文件的会话 ID 仅为（客户端密钥作用域、会话 ID）的 SHA-256 截断哈希。启用 `id_mapping` 后，内存中保留近期会话的原始 ID 和映射后的 ID，供管理面板显示；它们不写入磁盘，不进入日志和导出内容，24 小时无请求后清除。账号 ID 是凭据文件名，通常包含邮箱地址。管理面板以缩略形式显示账号 ID（`claude-w•••@•••.example.json`），设置 `account_alias` 后显示别名。导出内容使用不透明标识代替账号 ID。管理 API 的响应包含完整 ID，因为刷新等操作需要使用。
- **ID 映射密钥。** `idmap.key` 仅保存在状态目录中，文件权限为 `0600`，不会出现在管理面板、日志或导出内容中。持有该文件即可还原映射后的 ID。
- **管理密钥。** 管理面板使用管理页面保存在浏览器 `localStorage` 中的密钥，或在管理面板中输入的密钥，仅用于访问同一地址的管理 API，不写入 URL。输入的密钥在验证通过后也保存在 `localStorage` 中，不会保存到服务器。两者都只做混淆，不加密，请勿在公用设备上保存密钥。
- **静态资源不含数据**，并使用严格的 CSP（`default-src 'self'`，无内联脚本、无第三方来源、无统计分析）。
- **额度轮询**依次使用账号代理、环境变量代理和直连，不跟随重定向。设置了 `base_url` 的凭据不参与轮询。全局代理的限制见[配置](#配置)。
- **修改类路由**要求使用 JSON，请求正文上限为 64 KiB。具有破坏性的清除会话操作需要提供明确的确认字符串。

与所有原生插件一样，本插件在 CPA 进程内运行，可以访问 CPA 的凭据和流量。请仅安装可以验证来源的版本。

## 兼容性

| CPA | 平台 | 测试内容 |
|---|---|---|
| v8.1.36 | linux/amd64 | 使用官方发布的二进制文件运行完整的主机场景：Claude 和 Codex 路由、会话亲和、子代理、网络错误重试、429/503/401 处理、ID 映射、重启后的持久化、流式传输、设置重新加载、管理面板、身份验证、停用 |
| v8.1.36 | 官方 Docker 镜像（linux/amd64） | 执行 `docker restart` 和重建容器后，绑定仍然保留 |
| v8.1.36 | windows/amd64 | CI 中的加载测试（插件可加载、注册并提供路由） |
| v8.1.36 | darwin/arm64、darwin/amd64 | 加载测试和主机场景，仅在手动运行 CI 时执行；最近一次通过的版本为 2.1.0 |

完整的兼容性列表和各项测试方法见 [docs/compatibility.md](docs/compatibility.md)。

运行要求：CPA v8.1.30 或更高版本（插件 ABI v2、schema 16）；Linux 需要 glibc 2.34 或更高版本；macOS 需要 12 或更高版本。Intel 版 macOS 使用经过修补的 Go 工具链构建（见 [macOS](#macos)）。

## 限制

主要限制：
- 会话亲和依赖会话请求头。Claude Code 和 Codex 会发送这些请求头；仅在请求正文中提供会话 ID 的客户端，按单个请求路由。
- CPA 的 Home 调度会绕过插件调度器。
- 绑定仅在单个 CPA 实例内有效。
- 额度接口不是公开 API。
- ID 映射尚未使用真实账号验证。它不处理对话文字、工具输入和工具输出中的 ID，也不处理 4xx 和 5xx 错误响应。

完整说明见 [docs/limitations.md](docs/limitations.md)。

## 开发

```sh
make test         # gofmt、go vet 和启用竞态检测的 Go 测试
make linux-test   # 在固定版本的 Linux 容器中运行相同的检查
make web          # 将管理面板构建到 internal/mgmt/dist（需要提交；CI 检查其是否为最新）
make build        # dist/<target>/quota-pilot.<so|dylib|dll>
make native-test  # Linux：通过插件 ABI v2 加载动态库
make host-test    # 使用本地 TLS 测试服务运行官方 CPA 和插件
make zip          # dist/release/quota-pilot_<version>_<target>.zip
make release-check # 检查插件 ID、版本号和仓库地址是否一致
make load-test    # 将 ZIP 加载到官方 CPA；TARGET 必须与本机一致
make demo         # 在 :18318 运行 CPA、插件、模拟账号和模拟流量（管理密钥：demo-management-key）
cd web && pnpm test                          # 管理面板单元测试
cd web && pnpm a11y                          # 基于 make demo 对所有页面进行 axe WCAG 2.1 AA 检查
python3 tests/docker_persistence.py <lib.so> # 官方 Docker 镜像的持久化测试
```

- 构建和测试目标支持 `TARGET` 参数：`linux_amd64`（默认）、`linux_arm64`、`darwin_amd64`、`darwin_arm64` 或 `windows_amd64`。Linux 和 Windows 版本在固定版本的 Docker 镜像中构建；macOS 版本需要在 macOS 主机上构建。`CPA_VERSION` 指定主机测试下载的 CPA 版本（默认 8.1.36），下载后会校验其校验和。
- 主机测试默认使用 Codex 模型 `gpt-6.3-astra`。如果所测 CPA 版本的模型目录不包含该模型，请通过 `CPA_TEST_CODEX_MODEL` 另行指定。
- 所有集成测试均使用模拟凭据和本地 TLS 测试服务，并禁用网络，不会访问真实的服务商。`make demo` 和管理面板截图（`cd web && node scripts/screenshots.mjs`）使用相同的测试服务。
- 使用 `VITE_MANAGEMENT_KEY=demo-management-key pnpm dev` 启动前端开发服务器。开发服务器的地址与 CPA 不同，无法读取 CPA 的登录状态，因此通过该变量提供密钥；正式构建不包含此变量。
- 管理面板的界面文字以英文原文为键，中文译文位于 `web/src/locales/zh-CN.ts`，设置项说明的译文位于 `internal/config/zh-CN.json`。缺少译文时测试失败，界面显示英文原文。
- 设计文档：[规格说明](docs/spec/quota-session-scheduler.md)、[架构](docs/architecture.md)、[架构决策记录](docs/adr)、[术语表](GLOSSARY.md)。

### macOS

GitHub 的 macOS 运行器较慢，且经常无法分配，因此推送和发布时不构建 macOS 版本。需要时可以在 GitHub 上自行构建：

1. Fork 本仓库，在 Fork 的“Actions”页面启用工作流。
2. 选择“CI”，点击“Run workflow”，选择分支或版本标签。
3. 运行完成后，在该次运行的“Artifacts”中下载 `plugin-darwin_arm64`（Apple 芯片）或 `plugin-darwin_amd64`（Intel）。

也可以在对应架构的 Mac 上执行 `make build zip TARGET=darwin_arm64`（或 `darwin_amd64`），文件生成在 `dist/release/`。

在 macOS amd64 上，标准 Go 将每个线程的当前 goroutine 保存在固定的线程本地存储槽位 6 中，同一进程内的所有 Go 运行时共用该槽位。CPA 本身是 Go 程序，因此使用标准 Go 构建的插件会使 CPA 在启动时崩溃（`fatal error: addspecial on invalid pointer`）。在 Linux、Windows 和 Apple 芯片上，每个运行时使用独立的槽位。

`darwin_amd64` 动态库使用 Go 1.26.12 和 [`scripts/go-tls-slot.patch`](scripts/go-tls-slot.patch) 构建。该补丁将插件的运行时移至槽位 11，该槽位同样由 Apple 保留，目前未被使用。工具链由通过校验和验证的上游源码构建。如果动态库中仍有 goroutine 访问使用槽位 6，构建会失败。

## 发布

每个版本包含 `checksums.txt`，以及每个目标平台对应的 `quota-pilot_<version>_<os>_<arch>.zip`。ZIP 中包含插件、`LICENSE` 和 `THIRD_PARTY_NOTICES.md`。发布版本不含 macOS 文件，见 [macOS](#macos)。

1. 在 `internal/plugin/runtime.go` 和 `web/package.json` 中设置版本号，在 `CHANGELOG.md` 中添加 `## <version> (YYYY-MM-DD)` 章节。执行 `make release-check TAG=v<version>` 检查，然后合并到 `main`。
2. 推送标签 `v<version>`。CI 构建并测试 Linux 和 Windows 版本，生成构建来源证明，并创建草稿版本。发布说明取自 `CHANGELOG.md` 的对应章节。
3. 检查草稿版本并发布。

## 第三方声明

发布的二进制文件链接了 CLIProxyAPI 插件 SDK（MIT）、`gopkg.in/yaml.v3`（MIT 和 Apache-2.0）、React（MIT，位于内置管理面板中）和 Go 标准库（BSD-3-Clause；`darwin_amd64` 使用修补版本）。Windows 版本还静态链接了 MinGW-w64 运行时的部分组件。详见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
