# sandbox-bench 用户指南

本文档介绍沙箱基准测试工具sandbox-bench的构建、平台对接、场景运行与结果解读方法，涵盖CubeSandbox、AgentENV和E2B这3类沙箱平台的接入步骤，以及create、snapshot、restore、rollback、clone、pause-resume、multi-image 7个测试场景的执行与指标口径说明，适用于需要对沙箱平台进行性能压测与功能验证的用户和现场实施人员。

## 简介

sandbox-bench是一个多平台沙箱基准测试工具，源码位于本仓库 `pkg/sandbox-bench/bench/`（独立Go module，不影响主仓构建），使用同一套命令行接口对E2B沙箱平台执行性能压测。工具采用窄操作计时口径：资源准备与清理均在计时外，被测操作本身按 `duration_ms` 计入报告，保证测量数字只反映目标操作本身的耗时。

sandbox-bench支持的7个测试场景见表1。

**表1** 测试场景

| 场景 | 测量目标 |
| --- | --- |
| create | 沙箱创建耗时（含删除模式下的独立删除汇总） |
| snapshot | 快照创建耗时 |
| restore | 从快照恢复（以快照为模板创建新沙箱）耗时 |
| rollback | 沙箱回滚到自身checkpoint的耗时 |
| clone | 克隆沙箱的耗时（组合模式或原生fork端点） |
| pause-resume | 暂停与恢复耗时（分别独立计时） |
| multi-image | 多镜像模板的创建性能对比（含每镜像独立统计） |

工具支持对接的平台类型及对应的 `--platform` 取值见表2。

**表2** 平台类型与 `--platform` 取值

| 平台 | --platform 取值 | 说明 |
| --- | --- | --- |
| CubeSandbox | cubesandbox | 基于rust-vmm（基于Rust的VMM组件开源框架）和KVM的沙箱系统 |
| AgentENV | agentenv | 基于Firecracker（AWS开源的轻量级microVM虚拟化技术）的沙箱系统 |
| E2B | infra | 所有实现E2B API的平台（含原生E2B） |
| Mock | mock | 内置模拟客户端，离线冒烟验证用 |

各平台通过同一套E2B HTTP请求访问，`--platform` 取值不影响请求路径，仅用于运行标记和错误上下文；平台能力差异以服务端实际响应为准。

## 环境要求

**表3** 环境要求

| 项目 | 要求 |
| --- | --- |
| 构建环境 | Go 1.24或以上版本 |
| 运行环境 | Linux（openEuler、CentOS、Ubuntu等发行版均可，AMD64或ARM64）；纯Go静态编译，无其他运行时依赖 |
| 网络可达性 | 运行sandbox-bench的主机可访问目标平台的控制面API地址 |
| 平台侧凭据 | 目标平台的API密钥 |
| 平台侧模板 | 至少一个可用模板ID或快照ID |
| 平台版本基线 | AgentENV 0.2.2、E2B 26.09、CubeSandbox 0.7.1（sandbox-bench基于此3个版本实现并验证） |
| 内存统计（可选） | 建议在目标平台所在主机上运行，使内存观测反映该主机实际状态 |

>![](public_sys-resources/icon-note.gif) **说明：**工具的内存观测（`memory_delta`）读取运行sandbox-bench的主机的 `/proc/meminfo`。若在远端主机运行而通过隧道访问平台API，观测到的是运行侧主机内存而非平台节点内存。因此推荐将二进制部署到平台节点本机运行。工具为单进程纯Go二进制，常驻内存占用通常在几十MB量级（随并发数与报告事件量增大）；同机部署时该占用计入 `/proc/meminfo` 观测，但对 `memory_delta`（单位实例增量）的影响可忽略。

**平台版本兼容性说明**：sandbox-bench基于AgentENV 0.2.2、E2B 26.09、CubeSandbox 0.7.1 3个版本实现并完成验证。对接其他版本的平台时，各场景可用性可能存在差异，使用者需通过实际请求探测或查阅对应版本的实际使用方法确认是否可用，再执行正式测试。

## 注意事项

- **参数取值优先级**：同一参数在多处设置时，以命令行参数为最高优先，其次环境变量，内置默认值最低（仅在两者都未设置时生效）。
- **校验前置**：所有参数校验在首个网络请求发出前完成，校验失败退出码为2，不会在目标平台产生任何资源。
- **场景专用参数的显式校验**：部分场景对不适用参数采取快速失败（fail-fast）策略，显式传入会直接报错退出而非静默忽略（详见[场景说明与运行步骤](#场景说明与运行步骤)）。
- **残留判定范围**：残留资源检查仅针对本次运行台账（台账即工具为本次运行维护的资源登记清单，记录运行内创建的全部沙箱与快照ID）内创建的资源；环境中已存在的其他沙箱（非本运行创建）不计入残留判定，日志会标记为外部资源并跳过。
- **共享环境使用**：工具可在多人共享环境中运行，不会误删或误报他人创建的沙箱；但仍建议压测时段与其他使用方错开，避免资源观测数字受干扰。

## 构建sandbox-bench

### 获取源码并编译

sandbox-bench源码位于本仓库 `pkg/sandbox-bench/bench/` 目录。

1. 进入源码bench目录并编译。

   ```bash
   cd <源码路径>/bench
   go build -o sandbox-bench .
   ```

   其中 `<源码路径>` 为sandbox-bench源码根目录，在本仓库内即 `pkg/sandbox-bench`。

2. （可选）静态编译。

   ```bash
   CGO_ENABLED=0 go build -trimpath -o sandbox-bench .
   ```

   静态编译产物无动态库依赖，适合直接复制到目标主机运行。

   需要满足二进制安全加固要求（PIE + 立即绑定）时，使用如下命令进行加固编译。

   ```bash
   go build -buildmode=pie -ldflags "-s -w -bindnow" -o sandbox-bench .
   ```

   >![](public_sys-resources/icon-note.gif) **说明：**上述命令为 Go 1.23及以上版本语法；本工具构建环境要求 Go 1.24或以上版本（见表3），满足要求即可直接使用。

   各编译方式的适用场景说明如下。

   - 步骤1的普通编译：产物在**本机**运行即可，构建与运行同一台机器时最简单。
   - 步骤2的静态编译（`CGO_ENABLED=0`）：产物需要**分发到其他主机**运行时使用。普通编译产物运行时依赖构建机的glibc动态库版本，目标主机glibc版本较旧时会报 `libc.so.6: version ... not found` 类错误；静态编译把全部依赖打进单个文件，对目标主机的发行版和已装库没有任何要求，实现「一次编译、到处运行」。
   - 加固编译（`-buildmode=pie`）：产物需满足PIE / 立即绑定等二进制安全基线（如安全扫描整改）时使用；go1.23以前语法的外部链接模式依赖系统C工具链。

3. （可选）交叉编译。

   构建机与目标节点架构不一致时使用（如为ARM64节点编译），本工具为纯Go标准库实现，任意架构间交叉编译均可一次成功，无需安装额外C工具链。以最常见的「x86_64构建机 → ARM64目标节点」为例，对应命令如下。

   ```bash
   CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o sandbox-bench-arm64 .
   ```

   **表4** 交叉编译参数说明

| 参数 | 含义 |
| --- | --- |
| CGO_ENABLED=0 | 禁用CGO，产出纯静态二进制，目标节点无需任何运行时依赖 |
| GOOS | 目标操作系统，固定 linux（工具内存观测依赖Linux /proc 接口，其他系统产物无法正常使用，运行环境要求见表3） |
| GOARCH | 目标架构：arm64（ARM服务器，如鲲鹏）、amd64（x86_64）、loong64（LoongArch）等，按目标节点架构填写；其他架构组合同理，只需调整 GOARCH 取值 |
| -trimpath | 去除二进制中的本机路径信息（构建路径脱敏） |
| -o sandbox-bench-arm64 | 输出文件名，-o 后名字可自定义（与模块名无关，按部署习惯命名即可） |

   产物验证与上传的具体操作如下。

   ```bash
   file sandbox-bench-arm64        # 期望输出含 "ELF 64-bit ... ARM aarch64 ... statically linked"
   scp sandbox-bench-arm64 root@<目标节点IP>:/usr/local/bin/sandbox-bench
   ```

   上传后在目标节点 `chmod +x` 赋予执行权限，按[离线冒烟验证](#离线冒烟验证)小节验证后即可使用。若构建机与目标节点架构相同，直接 `go build -o sandbox-bench .` 即可，无需本步骤。

### 离线冒烟验证

编译完成后，使用内置Mock平台离线验证工具链路，不发起任何真实请求，对应命令如下。

```bash
./sandbox-bench --platform mock --scenario create --requests 2 --warmup 1 --rounds 1 --concurrency 2
```

期望退出码为0，终端输出完整的测量汇总报告。

### 单元测试（可选）

```bash
go test -count=1 ./...
CGO_ENABLED=1 CGO_CFLAGS="-fstack-protector-strong" go test -race ./...
```

期望全部用例通过。

>![](public_sys-resources/icon-note.gif) **说明：**`-race` 依赖CGO与系统C工具链（需要 `CGO_ENABLED=1` 且已安装gcc/clang），且仅部分架构支持（linux/amd64、linux/arm64可用）。若环境未安装C工具链、全局设置了 `CGO_ENABLED=0`，或目标架构不受支持，`go test -race` 会报 `-race requires cgo` 类错误——这是环境限制而非用例失败，以 `go test -count=1 ./...` 通过即可完成功能验证。启用CGO的编译（含 `-race` 测试）建议附加 `CGO_CFLAGS="-fstack-protector-strong"` 启用栈保护，满足二进制安全加固要求。

## 通用运行配置

### 环境变量

真实平台运行时使用以下环境变量（同名命令行参数的优先级高于环境变量）。

**表5** 环境变量

| 环境变量 | 用途 | 对应CLI参数 |
| --- | --- | --- |
| E2B_API_URL | 平台控制面API基地址 | --api-url |
| E2B_API_KEY | 平台API密钥 | --api-key |
| E2B_TEMPLATE_ID | 默认模板ID | --template 或 -t |

示例配置如下所示。

```bash
export E2B_API_URL=<API地址>
export E2B_API_KEY=<API密钥>
export E2B_TEMPLATE_ID=<模板ID>
```

>![](public_sys-resources/icon-note.gif) **说明：**`export` 仅对当前会话生效；跨会话使用可写入 `~/.bashrc` 后执行 `source ~/.bashrc` 生效，并通过 `echo $E2B_API_URL` 验证。

关键字段的具体含义如下。

- `<API地址>`：平台控制面API基地址，形如 `http://<主机IP>:<端口>`，不带版本路径后缀。
- `<API密钥>`：平台签发的API密钥。已导出 `E2B_API_KEY` 时无需再传 `--api-key` 参数（工具自动读取）；建议避免在命令行显式传入密钥，命令行参数对本机所有用户可见（`ps` / `/proc`）且会写入shell历史。
- `<模板ID>`：创建请求templateID字段的取值，具体含义随平台而异，同一平台内模板ID与快照ID是2个不同概念，不可混用。各平台取值如下。
  - CubeSandbox：传平台模板ID（模板是独立资源概念）；快照ID仅用于restore场景的 `--snapshot-id` 参数。
  - AgentENV：无独立模板概念，快照即模板，必须传平台已存在的快照ID。
  - E2B：传模板ID或模板别名（alias）均可（实测两者等效）；E2B的快照创建后即成为新模板，快照接口返回的ID就是模板ID。

### 基础参数

**表6** 基础参数

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| --scenario / -s | 无（必填） | 测试场景，7选1 |
| --platform | mock | 平台：mock / infra / agentenv / cubesandbox |
| --api-url | 环境变量 | 控制面API地址 |
| --api-key | 环境变量 | API密钥 |
| --auth-header | x-api-key | API密钥请求头：默认 x-api-key，3个平台通用（HTTP头名不区分大小写，与示例中 X-API-Key 写法等价）；x-e2b-api-key 为个别E2B实现的备选（见[故障排除](#故障排除)认证头条目） |
| --template / -t | 环境变量 | 模板ID |
| --requests / -n | 100 | 每轮请求数（正整数，≥1） |
| --concurrency / -c | 10 | 最大并发请求数（正整数，≥1；无需与 --requests 匹配，实际并发不超过每轮请求数） |
| --rounds / -r | 3 | 正式测量轮数（正整数，≥1） |
| --warmup / -w | 3 | 预热轮数（非负整数，0表示跳过预热；不计入正式统计） |
| --log-level | info | 日志级别：debug / info / warn / error |
| --output | 空 | JSON报告输出路径，包含逐请求的完整事件记录（各阶段耗时、状态、错误明细），供归档与事后分析；不指定则不写文件，结果仅终端显示 |
| --markdown-output | 空 | Markdown报告输出路径，内容为可读性强的汇总结果（成功率、分位数表、轮次明细、残留检查），适合快速查看与报告引用；不指定则不写文件，结果仅终端显示 |

### 预算参数

每个请求内部分3个阶段顺序执行：prepare（准备源资源，如快照场景的源沙箱）、target（被测操作本体）、cleanup（请求内清理）。预算即该阶段的超时上限，任一阶段超时都记该请求失败（`success=false`）并继续推进，不会无限等待。3段预算相互独立，慢准备阶段不会侵占目标操作的预算。其中仅target段超时置 `timed_out=true`，prepare / cleanup段超时不置该标记、超时原因在 `error` 信息中体现（与[指标口径与结果解读](#指标口径与结果解读)的超时归因口径一致）。

**表7** 预算参数

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| --prepare-budget | 120s | prepare段预算（源资源创建，如快照场景的源沙箱；超时记失败，timed_out 不置位） |
| --request-budget | 60s | target段预算（被测操作本体，超时记 timed_out） |
| --cleanup-budget | 60s | cleanup段预算（请求内清理；超时记失败，timed_out 不置位） |

预算取值为带时间单位的时长字符串（Go duration格式）：支持 `s` / `m` / `h` 及组合（如 `90s`、`2m`、`1h30m`），必须大于0；纯数字（如 `90`）不合法，需写为 `90s`。正常测试无需调整：被测操作本体偏慢（create / restore / multi-image在低配节点跑大镜像）时调大 `--request-budget`；源资源准备偏慢（snapshot / rollback的源沙箱创建）时调大 `--prepare-budget`。

### 场景专用参数

**表8** 场景专用参数

| 参数 | 适用场景 | 默认值 | 说明 |
| --- | --- | --- | --- |
| --mode | create | create-delete | create-delete：创建后删除；create-only：只创建不删（观察存量内存） |
| --dirty-mb | snapshot / rollback | 0 | 操作前写入的脏页大小（MB）（非负整数，默认0不触发；上限受源沙箱内存与可写层大小约束，建议从32/64等常用值起步）。clone场景显式传入会报错退出 |
| --snapshot-id | restore | 无（必填） | 恢复源快照ID（需预先存在） |
| --images-file | multi-image | 无（必填） | 镜像ID列表文件，一行一个ID |
| --replicas | multi-image | 2 | 每个镜像的副本数（正整数，≥1；需要稳定分位数时建议 ≥10） |
| --clone-mode | clone | composite | composite（默认，快照+创建3步组合）/ endpoint（原生fork端点） |
| --stop-on-failure | 通用 | false | 失败后停止派发，剩余请求记 not_executed |

### 退出码

**表9** 退出码含义

| 退出码 | 含义 |
| --- | --- |
| 0 | 正式轮无失败，且清理后零残留 |
| 1 | 有失败事件、残留资源、客户端或观测错误 |
| 2 | 参数校验失败（未发起任何平台请求） |

退出码非0时的失败原因定位：终端日志与JSON报告（`--output`，`rounds[].events[]` 含逐请求的 `status`、`timed_out`、`error` 字段）为主要依据，配合 `--log-level debug` 可见每个请求的HTTP方法、路径与响应状态；常见现象对照见[故障排除](#故障排除)（表13）。

### 首次真实压测示例

```bash
./sandbox-bench \
  --scenario create \
  --platform <平台取值> \
  --api-url "$E2B_API_URL" --template "$E2B_TEMPLATE_ID" \
  --requests 10 --concurrency 5 --rounds 3 --warmup 1 \
  --output result.json --markdown-output result.md
```

期望退出码为0，`result.md` 含正式测量汇总（成功率100%、分位数、post_ms / ready_ms双指标）与残留资源为空的记录。

`result.json` 为本次运行的完整结构化数据（字段结构见[报告结构](#报告结构)章节），关键字段如下所示。

- `summary`：整体统计——计划/成功/失败/未执行数、成功率、吞吐、耗时分位数
- `rounds[]`：每轮明细，其内 `events[]` 为逐请求事件记录（阶段 `phase`、序号 `seq`、HTTP状态 `status`、耗时 `duration`、是否超时 `timed_out`、错误 `error`）——失败原因排查的原始依据
- `delete_summary`：`create-delete` 模式下的删除统计（含删除成功率、耗时分位数与吞吐；吞吐分母为各正式轮删除时间窗口之和，口径见[指标定义](#指标定义)表）
- `before` / `after` / `memory_delta`：运行前后资源观测与单位实例内存增量
- `residuals`：清理后仍未释放的台账内资源（期望为空数组）

## 平台对接

3个真实平台的对接流程各含独立的准备步骤，请按所用平台逐节执行。

### 平台特性说明

以下为各平台的实测特性与预期行为，其中标注「预期失败」的场景在不支持该能力的平台上失败属正常现象，验收判定标准见[预期失败的验收标准](#预期失败的验收标准)。

- **CubeSandbox**的平台特性如下。
  - 认证头使用默认 `x-api-key`。
  - clone场景：实测各发行版本均无原生fork端点，克隆走默认 `composite` 模式（官方SDK同款3步组合路径），无需额外参数。
  - rollback、snapshot场景支持完整的checkpoint语义，7个场景全部可用。
- **AgentENV**的平台特性如下。
  - 认证头使用默认 `x-api-key`。
  - rollback场景：AgentENV不支持回滚端点，该场景运行结果为服务端返回不支持类错误，属预期行为，不纳入常规测试集合。
  - clone场景：AgentENV提供原生fork端点，可使用 `--clone-mode endpoint` 测量原生克隆性能（显著快于组合模式）；2种模式的数字不可直接对比。
  - `--dirty-mb` 参数：AgentENV 0.2.2未部署数据面代码执行代理，无 `/execute` 通路（实测3个服务入口均404/502），带此参数的snapshot / rollback场景会在准备阶段失败。不带该参数（默认0）不受影响；该参数仅在CubeSandbox（及部署了执行代理的E2B平台）上可用。
- **E2B**的平台特性如下。
  - rollback场景：E2B沙箱不可变，无回滚端点，预期失败（详见[指标口径与结果解读](#指标口径与结果解读)）。实测响应HTTP 404，message为 `no matching operation was found`，明确指向平台无此路由，可与「资源不存在」类404区分。
  - clone场景：E2B 26.09不支持克隆（无原生fork端点），`--clone-mode endpoint` 预期失败。composite模式不依赖平台原生fork能力（仅组合快照与创建2个操作，26.09均可用），仍可正常执行。版本基线以外的E2B实现（是否提供fork端点）以实际请求探测为准。
  - `--dirty-mb` 参数：脏页写入依赖CubeProxy数据面通路，E2B平台无此通路，带此参数的snapshot / rollback场景预期失败（失败在准备阶段，不进入计时，不代表平台不支持快照）；不带该参数（默认0）不受影响。
  - snapshot场景：E2B的快照语义是持久化模板（近似commit），与checkpoint类平台的内存快照语义不同，数字不可跨平台并列比较。场景内创建的快照在每轮清理时由工具自动删除，运行结束后平台侧无快照残留。checkpoint类平台指以运行时内存状态为快照对象的平台（如CubeSandbox，支持回滚到快照点；AgentENV支持此类快照但不支持回滚，仍属此语义）。

### 对接CubeSandbox

1. 确认控制面服务可达。

   ```bash
   curl -s -o /dev/null -w "%{http_code}\n" -H "X-API-Key: $E2B_API_KEY" "$E2B_API_URL/sandboxes"
   ```

   期望返回 `200`。CubeSandbox兼容平台统一使用 `X-API-Key` 请求头（即 `--auth-header` 保持默认值）。

2. 准备模板。

   平台需至少存在一个可用模板。可通过控制面的模板构建接口从OCI镜像创建（`image` 与 `writableLayerSize` 为必填字段，其余可选），对应命令如下。

   ```bash
   curl -s -X POST "$E2B_API_URL/templates" \
     -H "X-API-Key: $E2B_API_KEY" -H "Content-Type: application/json" \
     -d '{"image":"<OCI镜像地址>","writableLayerSize":"<可写层大小>","aliases":["<模板别名>"],"probePort":<探针端口>,"probePath":"<探针路径>"}'
   ```

   关键字段的具体含义如下。

   - `<OCI镜像地址>`：基础镜像的完整地址（合法OCI reference格式），可使用本地registry中转。
   - `<可写层大小>`：沙箱可写层大小，字符串格式（如 `"1G"`、`"2G"`）。
   - `<模板别名>`：模板别名列表，便于记忆与引用，可选。
   - `<探针端口>` / `<探针路径>`：构建就绪探针的端口与路径，可选；设置 `probePort` 后 `probePath` 默认 `/health`，端口与路径必须与镜像内健康服务的实际监听端口和路径一致，否则构建会因探针失败而进入 `FAILED` 状态。
   - 构建为异步过程：请求返回 `202`（含 `templateID` 与 `jobID`），随后轮询 `GET $E2B_API_URL/templates/<templateID>` 等待 `status` 变为 `READY` 即可用（构建耗时与镜像大小相关，通常数分钟；建议每5~10秒轮询一次，超过15分钟仍非READY，可检查构建任务状态与日志）。
   - 返回体中的模板ID即 `E2B_TEMPLATE_ID`。

3. 运行压测。

   ```bash
   ./sandbox-bench --scenario create --platform cubesandbox \
     --api-url "$E2B_API_URL" --template "$E2B_TEMPLATE_ID" \
     --requests 10 --concurrency 5 --rounds 3 --warmup 1 \
     --output create.json --markdown-output create.md
   ```

### 对接AgentENV

AgentENV的控制面API仅监听部署节点的回环地址（`127.0.0.1:8000`），推荐将sandbox-bench部署到AgentENV节点本机运行；远程访问可使用SSH隧道，但内存观测会落在隧道客户端侧主机，仅建议用于功能验证。

1. 确认服务可达。

   AgentENV的健康检查以HTTP 204为就绪标准（在部署节点本机执行），对应命令如下。

   ```bash
   curl -s -o /dev/null -w "%{http_code}\n" http://127.0.0.1:8000/health
   ```

   期望返回 `204`。

2. 配置运行环境。

   ```bash
   export E2B_API_URL=http://127.0.0.1:8000
   export E2B_API_KEY="$(cat /var/lib/aenv/secrets/api-key)"
   ```

   关键字段的具体含义如下。

   - API地址固定为本机回环地址，不带版本路径后缀。
   - API密钥位于AgentENV安装目录的secrets路径下，以节点实际部署路径为准。

3. 准备基础快照。

   AgentENV不能直接使用OCI镜像地址或沙箱ID作为模板输入，必须先准备一个基础快照，查询现有模板与快照的命令如下。

   ```bash
   # 查询现有模板与快照
   curl -s http://127.0.0.1:8000/templates -H "X-API-Key: $E2B_API_KEY"
   curl -s http://127.0.0.1:8000/snapshots -H "X-API-Key: $E2B_API_KEY"
   ```

   若列表为空，按所用环境配套的AgentENV部署文档创建引导沙箱并对基础镜像执行capture获得快照ID。

   概念说明：AgentENV没有独立的模板资源（`/templates` 始终为空），快照是唯一的沙箱启动来源。创建请求的 `templateID` 字段在AgentENV上填的就是快照ID：字段名沿用E2B协议约定，取值则必须是平台已存在的快照ID。

   获取快照ID后，配置模板环境变量的操作如下。

   ```bash
   export E2B_TEMPLATE_ID=<快照ID>
   ```

4. 检查沙箱TTL配置。

   AgentENV默认沙箱超时时间较短（默认15秒）时，批量测试会被服务端提前回收（过期沙箱由orchestrator以1秒间隔自动驱逐），影响就绪轮询与清理结果。测试前应将默认沙箱超时调大（如3600秒），或确认平台侧已按测试需求配置，相关配置项说明如下。

   - 配置文件：`/var/lib/aenv/config/config.toml`（写的是本手册实测环境的路径；实际路径以aenv.service的 `AENV_CONFIG_PATH` 环境变量指定为准，可用 `systemctl cat aenv.service | grep AENV_CONFIG_PATH` 查看）
   - 参数名称：`[orchestrator]` 节的 `default_sandbox_timeout_secs`（请求未显式指定存活期时生效的默认值）；同节的 `auto_resume_min_sandbox_timeout_secs` 为自动恢复沙箱的最小存活期（默认300秒），仅pause-resume自动恢复场景相关，压测通常无需改动
   - 修改方式：编辑该文件修改参数值后重启服务生效：`systemctl restart aenv`（服务无热加载，必须重启）
   - 查看当前值：`grep -E "default_sandbox_timeout_secs|auto_resume_min_sandbox_timeout_secs" /var/lib/aenv/config/config.toml`

   修改后建议验证：创建单个沙箱观察其存活时间是否与新TTL一致。若TTL无法调整，可改用小批次多轮方式（减小 `--requests`、增多 `--rounds`）规避单轮超时回收。

5. 运行压测。

   ```bash
   ./sandbox-bench --scenario create --platform agentenv \
     --api-url "$E2B_API_URL" --template "$E2B_TEMPLATE_ID" \
     --requests 10 --concurrency 5 --rounds 3 --warmup 1 \
     --output create.json --markdown-output create.md
   ```

   其中 `$E2B_TEMPLATE_ID` 为快照别名（alias）或者第3步获取的快照ID。期望退出码为0，报告结构与CubeSandbox章节一致。

### 对接E2B 

E2B平台没有独立的 `e2b` 平台名，统一使用 `--platform infra` 取值。

1. 确认服务可达且认证通过。

   ```bash
   curl -s -o /dev/null -w "%{http_code}\n" -H "X-API-Key: $E2B_API_KEY" "$E2B_API_URL/sandboxes"
   ```

   期望返回 `200`。E2B平台使用默认 `x-api-key` 认证头（与CubeSandbox、AgentENV一致）。个别E2B实现若不接受默认认证头（表现为401），详见[故障排除](#故障排除)中的认证头排查条目。

2. 确认模板输入。

   E2B平台的模板ID字段通常同时接受模板ID与模板别名（alias），可直接用别名作为 `E2B_TEMPLATE_ID` 验证；不确定可用模板时，先执行以下命令查询模板列表获取实际ID。

   ```bash
   curl -s "$E2B_API_URL/templates" -H "X-API-Key: $E2B_API_KEY"
   ```

   获取到模板ID或别名后配置环境变量。

   ```bash
   export E2B_TEMPLATE_ID=<模板ID或别名>
   ```

3. 运行压测。

   ```bash
   ./sandbox-bench --scenario create --platform infra \
     --api-url "$E2B_API_URL" --template "$E2B_TEMPLATE_ID" \
     --requests 10 --concurrency 5 --rounds 3 --warmup 1 \
     --output create.json --markdown-output create.md
   ```

   期望退出码为0，报告结构与CubeSandbox、AgentENV章节一致。

## 场景说明与运行步骤

以下命令中的平台相关参数（`<平台取值>`、模板、密钥等）请按[平台对接](#平台对接)章节配置后使用。首次在任一平台验证时，建议先用小参数集（`--requests 2 --concurrency 1 --rounds 1 --warmup 0`）跑通，再放大规模。

### create：创建性能

跨平台横评首选场景，语义在3个平台一致。

```bash
./sandbox-bench --scenario create --platform <平台取值> --mode create-delete \
  --requests 10 --concurrency 5
```

- 测量内容：`POST /sandboxes` 创建耗时。
- 2种模式的区别如下。

| 模式 | 行为 | 删除方式 | 适用目的 |
| --- | --- | --- | --- |
| create-delete（默认） | 每个请求创建沙箱并测完耗时后**立即删除** | 全部正式轮跑完后，删除操作单独统计为报告中的「删除汇总」一节（耗时分位数 + 并发窗口口径的吞吐） | 测量完整的创建-删除往返，得到独立的删除耗时统计 |
| create-only | 每个请求只创建不删除，沙箱保持存活到整个场景结束 | after观测完成后由工具统一删除，**无需用户手动清理** | 使所有沙箱同时存活，观察N个实例的存量内存占用（memory_delta） |

- 工具内置最小请求体策略，不显式下发网络访问类可选字段，规避部分平台版本的请求校验兼容性问题。
- 预期：退出码0；清理阶段可能出现少量「删除404幂等成功」日志，表示服务端已先行回收资源，属正常现象。

### snapshot：快照性能

```bash
./sandbox-bench --scenario snapshot --platform <平台取值> --dirty-mb 32 --requests 8 --concurrency 4
```

- 测量内容：对已就绪的源沙箱执行创建快照的耗时。每个请求独占一个源沙箱（互不共享脏数据、互不干扰计时）；源沙箱的创建发生在该请求的prepare阶段，不计入快照耗时。
- `--dirty-mb`：快照前向源沙箱写入指定大小的脏页，写入在计时外（对齐官方快照基准口径）；默认0不触发。注意：脏页写入依赖平台的数据面代码执行通路（`/execute`），目前仅CubeSandbox实测可用；AgentENV、E2B平台带此参数预期在准备阶段失败（见[故障排除](#故障排除)），不带则不受影响。
- 清理：源沙箱与产生的快照自动清理，零残留。
- 跨平台注意：checkpoint类平台测的是内存快照，E2B平台测的是持久化模板，跨平台数字不可比（见[指标口径与结果解读](#指标口径与结果解读)）。

### restore：快照恢复性能

跨平台横评可用场景。

```bash
./sandbox-bench --scenario restore --snapshot-id <已有快照ID> --platform <平台取值> \
  --requests 8 --concurrency 4
```

- 测量内容：以快照为来源创建新沙箱（即恢复）的耗时。创建请求的 `templateID` 字段填入快照ID，各平台实际处理的都是「从快照启动新实例」。
- `<已有快照ID>` 需预先存在（可先用snapshot场景或通过平台API手工创建）。
- 清理语义：工具只清理恢复出的沙箱，**不清理源快照**；测试结束后如不再需要源快照，请通过平台API手工删除。

### rollback：回滚性能

仅CubeSandbox适用；AgentENV无回滚端点（预期失败），E2B平台沙箱不可变（预期失败）。

```bash
./sandbox-bench --scenario rollback --platform <平台取值> --dirty-mb 32 --requests 8 --concurrency 4
```

- 测量内容：把沙箱回滚到先前保存的自身状态还原点（checkpoint，即回滚前对源沙箱打的快照）的耗时。prepare段创建源沙箱与该快照，均在计时外。
- `--dirty-mb` 口径：与snapshot场景相反，脏页写入**计入回滚计时内**（对齐官方回滚基准口径——两个场景的口径差异是官方真实口径，非工具不一致）；平台限制同snapshot场景（仅CubeSandbox实测可用）。
- 清理顺序：工具内置「先删沙箱（释放checkpoint引用）再删快照」顺序，规避快照仍被引用导致删除失败的问题。

### clone：克隆性能

CubeSandbox（composite）与AgentENV（composite / endpoint）适用；E2B 26.09无原生fork端点。endpoint模式仅AgentENV实测可用，其余平台预期404；版本基线以外的平台是否提供fork端点以实际请求探测为准。

```bash
# composite 模式（默认，官方 SDK clone 同款路径）
./sandbox-bench --scenario clone --platform <平台取值> --requests 8 --concurrency 4

# endpoint 模式（平台提供原生 fork 端点时）
./sandbox-bench --scenario clone --platform <平台取值> --requests 8 --concurrency 4 --clone-mode endpoint
```

- `composite`（默认）：快照 → 以快照为来源创建新沙箱 → 清理临时快照，3步合计计时。该模式不依赖平台原生克隆能力，仅需平台支持创建快照、创建沙箱、删除快照3个基础接口。
- `endpoint`：调用原生fork端点；平台无该端点时返回404，工具会提示改用composite模式。
- 参数校验：clone场景不支持 `--dirty-mb`，显式传入会在启动时校验失败退出（退出码2，不发起任何请求）——这是快速失败设计，避免参数被静默忽略。
- 清理：临时快照入台账自动清理，零残留。
- 数字口径：2种模式的测量语义不同，数字不可直接对比；有原生fork端点的平台建议以endpoint模式为准。

### pause-resume：暂停/恢复性能

```bash
./sandbox-bench --scenario pause-resume --platform <平台取值> --concurrency 4 --rounds 3
```

- 测量内容：pause与resume分别独立计时，报告各出一个分位数表。
- pause完成判据：轮询至沙箱状态为paused才算完成（含状态保存的实际耗时）；resume以受理为完成。
- 参数校验：该场景并发数取 `--concurrency`，显式传入 `--requests` 会启动时校验失败退出（退出码2）——快速失败设计，避免参数被静默忽略。
- 清理：对仍处于paused状态的沙箱，工具先自动resume唤醒再删除。
- 跨平台注意：不同平台的pause实现机制及完成口径不同，pause耗时不可直接跨平台并列比较。

### multi-image：多镜像性能对比

跨平台横评可用场景。

```bash
# images.txt：一行一个镜像/模板 ID
./sandbox-bench --scenario multi-image --platform <平台取值> --images-file images.txt --replicas 3
```

- 测量内容：多个镜像模板的创建性能对比，**每轮总量 = 镜像数 × replicas**（与 `--requests` 无关，见下方参数校验）。replicas即每个镜像的副本数——每镜像各创建replicas个实例，请求按镜像轮转分配；replicas同时决定每镜像的统计样本数，需要稳定分位数时建议 ≥10。
- 文件格式要求（`--images-file`）：纯文本文件，无扩展名要求；**一行一个镜像/模板ID**（ID形式按平台取值：CubeSandbox传模板ID、AgentENV传快照ID、E2B传模板ID或别名均可）；行首尾空白自动忽略，空行自动跳过；至少一行有效ID，全空报错。
- 输出：整体汇总 + 「每镜像统计」表（每镜像独立成功数、Avg、P50、P95、Max），直接回答「哪个镜像慢」。
- 参数校验：显式传入 `--requests` 或 `--mode` 会启动时校验失败退出（退出码2）；报告中模式字段显示 `n/a`。

## 指标口径与结果解读

### 每请求三阶段计时模型

```text
prepare(--prepare-budget)   ← 不计时(源资源创建)
target(--request-budget)    ← 计时对象(duration_ms)
cleanup(--cleanup-budget)   ← 不计时(create-delete 模式的删除耗时单独记录)
```

仅target段超时置 `timed_out=true`；prepare / cleanup段超时同样记该请求失败，但不置该标记，超时原因在 `error` 信息中体现（与「预算参数」的口径一致）。target的执行上下文在prepare成功后才创建，慢prepare不会侵占target预算，保证超时归因不失真。

### 指标定义

**表10** 报告指标定义

| 指标 | 含义 |
| --- | --- |
| duration_ms | 单请求target耗时；create / restore / multi-image下 = post_ms + ready_ms |
| post_ms | 创建请求的纯HTTP耗时（仅create / restore / multi-image场景记录，对齐官方基准"响应返回即完成"口径，与其他压测工具对表时使用该指标） |
| ready_ms | 创建后轮询沙箱就绪的耗时 |
| wall_ms | 整轮完整耗时（含prepare、cleanup、调度间隙） |
| e2e_ms | 首target开始到最后target返回的时间窗（含并发请求间的各阶段间隙） |
| 分位数 | P50 / P95 / P99，仅统计成功样本，nearest-rank法（样本升序排列后取第ceil(p×n) 个值） |
| 吞吐 | 成功数 / 正式轮wall总秒数 |
| delete_summary 吞吐 | 删除成功数 / 各正式轮删除时间窗口（最早删除开始 ~ 最晚删除结束）之和；并发重叠时间不重复计入，反映真实并发删除速度（旧版本为逐请求耗时累加分母，历史数据与新版吞吐不可直接对比） |
| memory_delta | 主机内存净增量 / 实际新增存活数（MiB/实例）；create-delete模式删除后新增数为0，该指标不可用，观察存量内存请用create-only模式 |

预热轮仅作诊断展示，不进入正式汇总与删除汇总。

### 场景 × 平台适用性矩阵

**表11** 场景与平台适用性及口径差异

| 场景 | CubeSandbox | AgentENV | E2B | 口径说明 |
| --- | :-: | :-: | :-: | --- |
| create | 适用 | 适用 | 适用 | 3个平台语义一致 |
| snapshot | 适用 | 适用 | 适用 | checkpoint类平台测内存快照；E2B测持久化模板，数字不可跨平台并列 |
| restore | 适用 | 适用 | 适用 | 3个平台语义一致 |
| rollback | 适用 | 不适用（预期失败） | 不适用（预期失败） | 仅提供运行时回滚能力的平台适用，基线版本中仅CubeSandbox |
| clone | 适用（composite） | 适用（composite / endpoint） | 适用（composite） | CubeSandbox与E2B均无原生fork端点（endpoint模式预期失败），仅AgentENV实测可用endpoint；版本基线以外的平台是否提供fork端点以实测为准；2种模式数字不可互比 |
| pause-resume | 适用 | 适用 | 适用 | pause实现机制及完成口径不同，数字不可跨平台并列 |
| multi-image | 适用 | 适用 | 适用 | 3个平台语义一致 |

### 预期失败的验收标准

在不支持某能力的平台上，**预期失败的场景跑出了干净失败，同样算验证通过**。判定标准如下。

- 报错信息明确（指向对应端点不可达或不支持）。
- 退出码非0。
- prepare阶段已创建的源资源被台账清理，零残留。

若失败时出现资源悬挂残留，则记录为问题。

注意：预期失败场景的退出码仍为1（存在失败事件），「验证通过」是使用者按上述标准的判断结论，不代表退出码为0。

反向情况：版本基线以外的平台若在「预期失败」场景中意外成功，说明该平台实测支持此能力，此时按正常场景解读数字，并据此更新对该平台的适用性认知。

### 跨平台引用建议

**表12** 跨平台引用建议

| 用途 | 推荐场景 |
| --- | --- |
| 跨平台横评（哪个平台快） | create / restore / multi-image（语义一致，post_ms 可直接对表） |
| 平台内纵评（优化前后对比） | 全部7个场景（同平台语义一致） |
| 引用快照/暂停成本 | snapshot / pause-resume只能分别引用各自平台的成本，不能并列排名 |
| 引用克隆成本 | clone的composite与endpoint 2种模式数字不可互比，跨平台并列时须注明所用模式 |

### 场景 × 平台推荐组合

- CubeSandbox：7个场景全部可用，可作全量基线测试的首选平台。
- AgentENV：6个场景可用（rollback不支持）；clone建议 `--clone-mode endpoint`（实测比3步组合快约26%）。
- E2B：跨平台横评用create / restore / multi-image；snapshot / pause-resume数字仅代表该平台自身口径；rollback、`--dirty-mb` 及clone的endpoint模式预期失败（详见[场景 × 平台适用性矩阵](#场景--平台适用性矩阵)）。

## 报告与日志

### 报告结构

```text
Report
├── generated_at
├── config                         # 运行配置（不含 API 密钥）
├── summary                        # 计划/成功/失败/未执行数、成功率、吞吐、分位数
│   └── wall_ms / e2e_ms           # 正式轮总和
├── delete_summary                  # 仅 create-delete 模式
├── rounds[]                        # 每轮明细：phase / operation / wall_ms / e2e_ms / events[]
├── before / after                  # 前后资源观测（存活数 + 主机内存）
├── memory_delta                    # 单位实例内存增量（或不可用原因）
└── residuals                       # 台账内未清理资源
```

终端始终显示测量汇总；指定 `--output` 时另写JSON文件，指定 `--markdown-output` 时另写Markdown文件。报告不保存API密钥。

### 日志与排查

日志写入stderr，报告写入stdout，可分别重定向，示例命令如下。

```bash
./sandbox-bench --scenario create --platform <平台取值> --log-level debug \
  > report.md 2> execution.log
```

`--log-level debug` 可看到每个请求的HTTP方法、路径、响应状态、就绪轮询与资源采样。异常排查关注同一请求的 `phase`、`seq`、`method`、`path`、`status`、`duration`、`timed_out`、`error` 字段。日志不记录API密钥与完整请求体。

## 故障排除

**表13** 常见问题

| 现象 | 可能原因 | 处理方法 |
| --- | --- | --- |
| 报错提示不支持的平台取值 | 平台名拼写错误（如误传 e2b） | E2B平台一律使用 --platform infra；合法取值为 mock / infra / agentenv / cubesandbox |
| 退出码2，未发起请求 | 参数校验失败 | 按报错信息修正参数；场景专用的快速失败校验（如clone传 --dirty-mb，启动时即校验退出）是避免参数被静默忽略的预期行为 |
| create场景大量408 / 端口绑定失败 | 平台健康探针不通过或网络组件异常 | 确认模板内探针路径返回200；检查平台网络组件状态，必要时按平台文档重启相关组件 |
| clone endpoint模式全部404 | 平台无原生fork端点 | 使用默认composite模式（不传参即可）；报错信息中已含切换提示 |
| rollback数字比snapshot场景大很多（带 --dirty-mb 时） | --dirty-mb 计入口径不同 | rollback的脏页写入按官方口径计入回滚计时，属预期行为 |
| restore / rollback报缺少snapshot-id | 未传必填参数 | 提供 --snapshot-id，且快照需预先存在 |
| 手工调用快照端点返回400 | 请求未携带空JSON请求体（部分E2B实现要求显式携带 {}） | 手工curl时加 -d '{}'；sandbox-bench已内置该行为，无需处理 |
| snapshot / rollback带 --dirty-mb 在准备阶段失败（连接拒绝或503） | 平台无CubeProxy数据面 /execute 通路（AgentENV、E2B平台均预期如此） | 去掉 --dirty-mb（默认0）即可正常运行；该参数仅在CubeSandbox上实测可用 |
| pause耗时远大于resume | pause含轮询至paused的完整状态保存耗时 | 预期行为；resume以受理为完成，两者本身不具有可比性 |
| AgentENV大批量测试异常提前结束 | 服务端沙箱TTL过短 | 测试前调大平台侧默认沙箱超时配置 |
| 与其他压测工具数字对不上 | 对比的指标口径不同 | 统一使用 post_ms（纯HTTP耗时）对表；duration_ms 含就绪等待，必然偏大 |
| 内存增量为负数 | 主机内存回收或其他进程活动 | 单点观测噪声，非工具异常；报告中已附说明 |
| 请求全部401，但密钥确认有效 | 个别E2B实现不认默认 X-API-Key 请求头 | 先用curl双头探测确认平台实际接受的认证头：curl -s -o /dev/null -w "%{http_code}\n" -H "X-E2B-API-Key: $E2B_API_KEY" "$E2B_API_URL/sandboxes"；若仅 X-E2B-API-Key 返回200，所有命令追加 --auth-header x-e2b-api-key；默认 x-api-key 在CubeSandbox、AgentENV、E2B平台（含官方E2B公有云）均已实测可用，通常无需调整 |

## 修订记录

| 文档版本 | 发布日期 | 修改说明 |
| --- | --- | --- |
| 01 | 2026-12-30 | 第一次正式发布。 |
