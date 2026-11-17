# CubeSandbox鲲鹏适配和优化 用户指南

本文档介绍CubeSandbox在鲲鹏950处理器上的适配与优化，涵盖环境要求检查、CubeSandbox安装与核心服务检查、ARM64模板制作与快照验证，以及KVM irqbypass优化补丁和vNMI兼容限制，适用于需要在鲲鹏950处理器上部署和使用CubeSandbox的用户。

## 简介

CubeSandbox是基于RustVMM和KVM的沙箱系统。在鲲鹏处理器上部署时，CubeSandbox使用其提供的ARM64虚拟化能力运行MicroVM。

CubeSandbox从v0.5.0开始提供ARM64全栈支持。本文以已在ARM64环境完成验证的CubeSandbox v0.5.1为例，其对应的Python SDK包版本为0.5.0。

除非特别说明，本文后续安装和测试命令均使用该版本组合。[性能优化](#性能优化)章节涉及的宿主机内核补丁和CubeSandbox用户态补丁会逐项标注来源与适配版本；这些补丁不等于官方同名release默认包含的功能。

本指南面向鲲鹏950处理器，介绍CubeSandbox的部署、模板制作、基础验证和性能优化过程，主要包含以下几个步骤。

1. 确认ARM64、KVM、XFS和基础软件版本满足要求。
2. 安装CubeSandbox并检查核心服务。
3. 制作ARM64模板，验证Sandbox和快照功能。
4. 测试启动延迟与并发扩展、基于Snapshot启动沙箱和Pause/Resume性能，记录性能基线。
5. 根据瓶颈选择宿主机内核或CubeSandbox用户态优化，验证实际生效路径和收益。
6. 确认目标内核是否涉及vNMI兼容问题。

## 环境要求

**表 1** 环境要求

| 项目 | 要求 |
| --- | --- |
| 处理器 | 鲲鹏950处理器 |
| CPU架构 | aarch64 |
| 虚拟化 | 宿主机已启用ARM64 KVM，并存在/dev/kvm |
| 操作系统 | openEuler 24.03 LTS SP3或满足本文要求的兼容ARM64操作系统 |
| 内核 | 与openEuler 24.03 LTS SP3宿主机及内核源码匹配的Linux 6.6系列内核 |
| 文件系统 | /data/cubelet使用支持reflink的XFS文件系统 |
| 磁盘空间 | /data/cubelet至少预留50 GB；制作多个模板时建议预留200 GB |
| ARM64支持下限 | CubeSandbox v0.5.0 |
| 已验证CubeSandbox版本 | v0.5.1 ARM64 release安装包 |
| 已验证Python SDK版本 | cubesandbox==0.5.0 |
| 已验证Docker版本 | 25.0.3 |
| 已验证Docker Compose版本 | v2.30.3 |
| 功能验证工具 | Python 3 |
| 可选性能评估工具 | CubeSandbox v0.7.1源码中的cube-bench及快照基准测试脚本；构建cube-bench需要Go 1.25.0或以上版本 |

执行以下步骤检查处理器架构、KVM、glibc和文件系统。

1. 检查处理器架构和型号。

   ```bash
   lscpu | grep -E 'Architecture|Vendor ID|Model name'
   ```

   期望`Architecture`为`aarch64`。处理器型号应与服务器资产信息一致，并确认使用鲲鹏950处理器。

2. 检查KVM设备。

   ```bash
   test -c /dev/kvm && echo '/dev/kvm is ready'
   ```

   期望输出`/dev/kvm is ready`。无输出表示`/dev/kvm`不存在或不是字符设备，不能继续安装CubeSandbox。

3. 检查KVM模块。

   ```bash
   lsmod | grep kvm
   ```

   KVM以模块方式提供时，期望看到`kvm`相关模块。KVM编译进内核时可能无输出，此时以`/dev/kvm`存在且可访问为最终判断依据。

4. 检查glibc版本。

   ```bash
   getconf GNU_LIBC_VERSION
   ```

   期望输出类似`glibc 2.38`，版本不得低于2.31。

5. 检查`/data/cubelet`文件系统类型。

   ```bash
   findmnt -no FSTYPE /data/cubelet
   ```

   期望输出`xfs`。无输出表示该路径尚未挂载；输出其他类型表示不满足CubeSandbox存储要求。

6. 检查XFS reflink能力。

   ```bash
   xfs_info /data/cubelet | grep 'reflink=1'
   ```

   期望输出包含`reflink=1`。无输出表示XFS未启用reflink，模板和快照功能不能正常使用。

## 注意事项

- [openEuler OLK-6.6 vNMI兼容补丁PR](https://gitcode.com/openeuler/kernel/pull/27059)用于限制vNMI场景下`ICH_AP1Rn_EL2`仅执行64位访问。
- 只有目标内核已经合入ARM64 vNMI系列时，才需要检查是否包含该修复；未合入vNMI系列的内核不受该问题影响。
- 当前CubeSandbox不支持ARM64 vNMI状态的64位保存和恢复，不得为Guest主动启用vNMI。
- 生产环境启用前，应在测试节点完成安装、模板、Sandbox和快照验证。

## 安装CubeSandbox

鲲鹏950处理器使用原生ARM64 KVM，不安装仅面向x86_64的PVM宿主机内核。本文使用已完成ARM64验证的CubeSandbox v0.5.1 ARM64 release安装包，并以root用户执行安装。

### 安装前检查

先完成[环境要求](#环境要求)中的架构、KVM、glibc和XFS检查，再执行以下补充检查。

1. 检查物理内存。

    ```bash
    awk '/MemTotal/ {printf "memory: %.1f GiB\n", $2/1024/1024}' /proc/meminfo
    ```

    期望内存不少于8 GiB。低于该容量时安装器会终止，且高并发测试也无法得到有效结果。

2. 检查数据盘空间。

    ```bash
    df -h /data/cubelet
    ```

    期望可用空间不少于50 GB；制作多个模板或执行高并发测试时建议不少于200 GB。

3. 检查内核是否支持bpffs。

    ```bash
    grep -w bpf /proc/filesystems
    ```

    期望输出包含`bpf`。无输出表示内核未启用bpf文件系统，CubeVS无法运行。

4. 检查bpffs挂载状态。

    ```bash
    findmnt -no FSTYPE /sys/fs/bpf
    ```

    期望输出`bpf`。无输出或输出其他类型时，执行`mount -t bpf bpf /sys/fs/bpf`完成挂载。

5. 检查cgroup类型和CPU控制器。

    ```bash
    stat -fc %T /sys/fs/cgroup
    ```

    使用cgroup v2时，期望输出`cgroup2fs`。使用cgroup v1时会输出其他文件系统类型，由安装器通过v1接口继续检查。

    使用cgroup v2时继续检查控制器。

    ```bash
    cat /sys/fs/cgroup/cgroup.controllers
    ```

    期望输出包含`cpu`。使用cgroup v1时不执行该命令。

6. 检查Docker。

    ```bash
    docker version --format '{{.Server.Version}}'
    docker info
    ```

    版本命令期望输出`25.0.3`。`docker info`应正常输出Server信息且不包含连接错误。Docker异常会导致控制面依赖和CubeEgress镜像无法启动。

7. 检查Docker Compose。

    ```bash
    docker compose version --short
    ```

    期望输出`2.30.3`。

### 规划沙箱网段

CubeSandbox默认使用`192.168.0.0/18`分配沙箱IP。该网段不能与宿主机接口、路由、容器网络或业务网络重叠。按照以下步骤检查并规划网段。

1. 检查宿主机接口地址。

    ```bash
    ip -4 address show
    ```

    确认宿主机接口地址不在计划使用的沙箱网段内。

2. 检查宿主机路由。

    ```bash
    ip -4 route show
    ```

    确认现有路由不覆盖计划使用的沙箱网段。

3. 检查Docker网络。

    ```bash
    docker network ls
    ```

    确认Docker网络未使用相同或重叠的网段。

4. 检查CubeSandbox默认端口。

    ```bash
    ss -lntp | grep -E ':(80|443|3000|3010|3306|6379|9000|9001|12088)\b' || true
    ```

    无输出表示这些默认端口未被占用；有输出时应确认占用服务是否会与CubeSandbox冲突。

5. 默认网段冲突时，选择未被使用的私有网段，并在安装时设置`CUBE_SANDBOX_NETWORK_CIDR`。掩码范围应为`/16`至`/24`，以下地址仅为示例，使用前仍需检查冲突。

    ```bash
    export CUBE_SANDBOX_NETWORK_CIDR=10.100.0.0/18
    ```

    不要通过`CUBE_SANDBOX_NETWORK_CIDR_SKIP_CONFLICT_CHECK=1`绕过已知冲突。网段冲突通常表现为模板探针超时、Sandbox网络不通或安装预检失败。

### 获取并安装ARM64版本

按照以下步骤获取并安装CubeSandbox ARM64版本。执行脚本前应审核安装包来源和`install.sh`内容。

1. 设置版本并从CubeSandbox官方release下载安装包。

    ```bash
    export CUBE_VERSION=v0.5.1
    curl -fLO \
      "https://github.com/TencentCloud/CubeSandbox/releases/download/${CUBE_VERSION}/cube-sandbox-one-click-${CUBE_VERSION}-arm64.tar.gz"
    ```

2. 检查压缩包是否完整。

    ```bash
    tar -tzf "cube-sandbox-one-click-${CUBE_VERSION}-arm64.tar.gz" >/dev/null
    ```

3. 解压安装包。

    ```bash
    tar -xzf "cube-sandbox-one-click-${CUBE_VERSION}-arm64.tar.gz"
    ```

4. 进入安装目录并审核安装脚本。

    ```bash
    cd "cube-sandbox-one-click-${CUBE_VERSION}-arm64"
    less install.sh
    ```

5. 执行安装并保存日志。

    ```bash
    set -o pipefail
    MIRROR=cn ./install.sh 2>&1 | tee cubesandbox-install.log
    ```

    国内网络使用`MIRROR=cn`选择CubeSandbox组件镜像。如果仍然拉取失败，应先验证Docker DNS、代理、镜像仓库连通性和剩余磁盘空间，再重新执行安装。

### 检查安装结果

安装完成后，按照以下步骤检查核心服务、监听端口、容器和一键部署健康状态。

1. 检查核心服务。

    ```bash
    systemctl list-units 'cube-*' --all --no-pager
    ```

    期望CubeSandbox核心单元的`LOAD`为`loaded`、`ACTIVE`为`active`、`SUB`为`running`。出现`failed`、`inactive`或缺少核心服务时，应查看对应单元日志。

2. 检查CubeAPI监听端口。

    ```bash
    ss -lntp | grep ':3000 '
    ```

    期望CubeAPI监听3000端口。

3. 检查依赖容器。

    ```bash
    docker ps --format 'table {{.Names}}\t{{.Status}}\t{{.Image}}'
    ```

    确认CubeSandbox依赖容器处于运行状态。

4. 执行一键部署健康检查。

    ```bash
    /usr/local/services/cubetoolbox/scripts/one-click/quickcheck.sh
    ```

    核心服务应为`active`，CubeAPI应监听3000端口，健康检查应通过。

5. 检查失败时，查看安装日志和对应服务日志。

    ```bash
    tail -n 200 cubesandbox-install.log
    journalctl \
      -u cube-sandbox-cube-api.service \
      -u cube-sandbox-cubemaster.service \
      -u cube-sandbox-cubelet.service \
      -n 100 --no-pager
    find /data/log/Cubelet /data/log/CubeVmm -maxdepth 2 -type f -print
    ```

### 配置SDK环境

按照以下步骤安装与CubeSandbox v0.5.1配套的Python SDK 0.5.0，并设置后续验证使用的API地址和密钥。

1. 安装Python SDK。

    ```bash
    python3 -m pip install 'cubesandbox==0.5.0'
    ```

2. 检查SDK版本。

    ```bash
    python3 -c 'from importlib.metadata import version; print(version("cubesandbox"))'
    ```

    期望输出`0.5.0`。

3. 在当前Shell中设置API地址和密钥。CubeAPI不在本机时，应将回环地址替换为实际地址。

    ```bash
    export CUBE_API_URL=http://127.0.0.1:3000
    export E2B_API_URL=http://127.0.0.1:3000
    export E2B_API_KEY=e2b_000000
    ```

    生产环境应将示例密钥替换为实际密钥，且不得将密钥提交到代码仓库。环境变量只在当前Shell中有效，新开Shell或重启宿主机后需要重新设置。

## 制作并验证模板

### 创建ARM64模板

按照以下步骤创建ARM64模板。`--image`应由用户指定，并且镜像必须支持ARM64；使用其他镜像时，还应根据镜像实际服务端口调整`--expose-port`和`--probe`。

1. 设置ARM64 OCI镜像地址。

    ```bash
    export CUBE_TEMPLATE_IMAGE='<your-arm64-oci-image>'
    ```

2. 创建模板。

    ```bash
    cubemastercli tpl create-from-image \
      --image "$CUBE_TEMPLATE_IMAGE" \
      --writable-layer-size 1G \
      --expose-port 49999 \
      --expose-port 49983 \
      --probe 49999
    ```

    例如，测试代码解释器模板时可以将`CUBE_TEMPLATE_IMAGE`设置为`cube-sandbox-cn.tencentcloudcr.com/cube-sandbox/sandbox-code:latest`。该地址仅用于演示，不是客户环境必须使用的镜像。

3. 命令会自动生成并输出`job_id`和`template_id`。记录这两个值，等待冷启动、快照和模板发布完成。

    ```bash
    cubemastercli tpl watch --job-id '<job-id>'
    ```

4. `watch`命令的完成信息中也会显示`template_id`。任务完成后，使用`create-from-image`或`watch`输出的模板ID检查模板状态。

    ```bash
    cubemastercli tpl info --template-id '<create-from-image输出的template-id>'
    ```

    模板状态应为`READY`，并至少存在一个状态为`READY`的副本。

5. 设置后续验证使用的模板ID。

    ```bash
    export CUBE_TEMPLATE_ID='<create-from-image输出的template-id>'
    ```

### 验证模板启动

以下脚本使用模板启动Sandbox并执行Python代码。

```bash
python3 - <<'PY'
import os
from cubesandbox import Sandbox

template_id = os.environ["CUBE_TEMPLATE_ID"]
with Sandbox.create(template=template_id, timeout=60) as sandbox:
    result = sandbox.run_code("print('kunpeng-template-start-ok')")
    output = "".join(result.logs.stdout).strip()
    print("sandbox_id:", sandbox.sandbox_id)
    print("output:", output)
    assert output == "kunpeng-template-start-ok"
PY
```

脚本无异常退出且输出`kunpeng-template-start-ok`，表示模板启动、Guest执行和结果返回正常。

### 验证快照启动

快照验证会覆盖ARM64 vGIC状态保存和恢复，是检查vNMI兼容性的必要步骤。

```bash
python3 - <<'PY'
import os
from cubesandbox import Sandbox

template_id = os.environ["CUBE_TEMPLATE_ID"]
restored = None
snapshot_id = None

try:
    with Sandbox.create(template=template_id, timeout=120) as source:
        source.run_code("open('/tmp/kunpeng-marker','w').write('snapshot-ok')")
        snapshot = source.create_snapshot()
        snapshot_id = snapshot.snapshot_id

    restored = Sandbox.create(template=snapshot_id, timeout=60)
    result = restored.run_code("print(open('/tmp/kunpeng-marker').read())")
    output = "".join(result.logs.stdout).strip()
    print("snapshot_id:", snapshot_id)
    print("restored_sandbox_id:", restored.sandbox_id)
    print("output:", output)
    assert output == "snapshot-ok"
finally:
    if restored is not None:
        restored.kill()
    if snapshot_id is not None:
        Sandbox.delete_snapshot(snapshot_id)
PY
```

脚本无异常退出且输出`snapshot-ok`，表示快照创建、恢复和状态继承正常。如果该步骤在vGIC寄存器保存或恢复阶段失败，应检查[vNMI兼容问题](#vnmi兼容问题)。

## 性能基准测试

模板和快照验证通过后，可以参考CubeSandbox官方[性能基准测试](https://cubesandbox.com/zh/blog/posts/2026-06-01-cubesandbox-perf-benchmark.html)的方法，补充验证以下三类场景：

- **启动延迟与并发扩展：** 从模板创建Sandbox的时延和吞吐量随并发数的变化。
- **基于Snapshot启动沙箱：** 从同一快照并发创建Sandbox的整批耗时。
- **Pause/Resume：** 并发暂停和并发恢复Sandbox的耗时。

本章结果同时作为[性能优化](#性能优化)前后对比的基线。

### 测试说明

- 官方博客的数据在x86_64服务器（Intel Xeon Platinum 8255C）上测得，不能作为鲲鹏950的期望值。本章只沿用其测试场景和档位，结果以本机实测为准。
- 测试会大量创建、暂停和删除Sandbox，测试间的清理步骤还会删除当前CubeSandbox中的全部Sandbox，只应在专用测试节点执行。
- 各档位依次串行执行，不要同时运行多个测试。对比不同版本或配置时，应使用相同的模板、并发档位、请求数或轮数，并保持服务器负载一致，否则结果不能直接比较。
- 时延单位均为ms，各指标含义如下：
    - avg、min、max、p95、p99：多个请求或多轮测试的平均值、最小值、最大值、第95百分位值和第99百分位值。
    - wall：一批并发操作从发出第一个请求到最后一个请求完成的端到端耗时。
    - 均摊耗时：wall除以该批操作数，即脚本输出中的`per_avg`、`per_pause`和`per_resume`。
    - 吞吐量：cube-bench统计的每秒成功创建的Sandbox数。

### 测试准备

1. 获取CubeSandbox v0.7.1源码，测试工具和测试脚本均从该源码中获取。优先从GitHub下载。

    ```bash
    git clone --depth 1 --branch v0.7.1 \
      https://github.com/TencentCloud/CubeSandbox.git CubeSandbox
    ```

    如果无法访问GitHub，使用CubeSandbox官方CNB镜像。两个仓库的`v0.7.1`标签指向同一个源码提交。

    ```bash
    git clone --depth 1 --branch v0.7.1 \
      https://cnb.cool/CubeSandbox/CubeSandbox.git CubeSandbox
    ```

    被测环境仍为CubeSandbox v0.5.1，此处只使用v0.7.1源码中的测试工具，原因如下：

    - v0.5.1的cube-bench在开始计时后才执行预热，预热耗时会计入测试总耗时，导致吞吐量偏低。v0.7.1已将预热移到计时开始之前。
    - v0.7.1的cube-bench在默认网络策略（`--network-policy none`）下发送的创建请求与v0.5.1相同，可以用于测试v0.5.1环境。不要使用`rules`策略，该策略会在创建请求中附带网络规则，不属于本章测试场景。
    - 后续使用的`bench_create_concurrency.py`和`bench_pause_resume_concurrency.py`在v0.5.1和v0.7.1中内容相同。

2. 使用Go 1.25.0或以上版本构建cube-bench。本章后续命令均在`CubeSandbox`源码根目录执行。

    ```bash
    cd CubeSandbox
    make -C examples/cube-bench
    ```

    期望输出`Built: bin/cube-bench`。不要使用从v0.5.1源码构建的cube-bench，否则吞吐量会因计入预热耗时而偏低。

3. 检查测试所需的环境变量。

    ```bash
    env | grep -E '^(CUBE_API_URL|E2B_API_URL|E2B_API_KEY|CUBE_TEMPLATE_ID)='
    ```

    期望四个变量均有输出。缺少时，按[配置SDK环境](#配置sdk环境)设置API地址和密钥，并将`CUBE_TEMPLATE_ID`设置为[创建ARM64模板](#创建arm64模板)中得到的模板ID。新开Shell或重启宿主机后需要重新设置。

4. 确认Cubelet配额满足最高并发档位。Cubelet实际加载的动态配置默认为`/usr/local/services/cubetoolbox/Cubelet/dynamicconf/conf.yaml`，其中`host.quota`各字段含义如下：`mcpu_limit`为整数，单位为毫核（mCPU，如`1000`表示1核），`0`表示按宿主机CPU自动计算节点配额；`mem_limit`为Kubernetes Quantity格式字符串（如`"64Gi"`、`"65536Mi"`），空串`""`表示按宿主机内存自动计算节点配额；`mvm_limit`为整数，表示最大MicroVM数量上限，`0`表示不通过该字段单独限制；`creation_concurrent_num`为非负整数，`0`表示不单独限制创建并发数。

    高并发档位因配额不足而创建失败时，合并调整上述配置项，不要覆盖整个配置文件：

    ```yaml
    host:
      quota:
        mcpu_limit: 0              # 单位毫核（mCPU），0表示按宿主机CPU自动计算
        mem_limit: ""              # 支持Mi/Gi等单位（如"64Gi"），""表示按宿主机内存自动计算
        mvm_limit: 0               # 最大MicroVM数量上限，0表示不单独限制
        creation_concurrent_num: 0 # 最大创建并发数（>=0），0表示不单独限制
    ```

    修改后重启Cubelet并确认服务处于`active`状态：

    ```bash
    systemctl restart cube-sandbox-cubelet.service
    systemctl is-active cube-sandbox-cubelet.service
    ```

5. 每完成一个档位后，删除当前CubeSandbox中的全部Sandbox（包括非本次测试创建的实例，只应在专用测试节点执行）。

    ```bash
    python3 - <<'PY'
    from cubesandbox import Sandbox

    for item in Sandbox.list():
        Sandbox.connect(item["sandboxID"]).kill()
    print("remaining:", len(Sandbox.list()))
    PY
    ```

    期望输出`remaining: 0`。

### 启动延迟与并发扩展

该场景使用cube-bench的`create-only`模式，测量从调用`POST /sandboxes`指定模板创建Sandbox，到Sandbox进入运行状态的时延。按照以下档位依次执行，每个档位预热3轮，预热结果不计入统计。

**表 2** 启动延迟测试档位

| 并发数 | 请求总数 |
| --- | --- |
| 1 | 20 |
| 10 | 200 |
| 20 | 300 |
| 50 | 500 |

以并发数50为例，执行以下命令。其他档位只修改`--concurrency`、`--total`和`--output`。

```bash
./examples/cube-bench/bin/cube-bench \
  --api-url "$E2B_API_URL" \
  --api-key "$E2B_API_KEY" \
  --template "$CUBE_TEMPLATE_ID" \
  --concurrency 50 \
  --total 500 \
  --warmup 3 \
  --mode create-only \
  --no-tui \
  --output report_c50.json
```

`create-only`模式不会删除测试创建的Sandbox。每个档位完成后，执行[测试准备](#测试准备)第5步清理Sandbox，再执行下一个档位。

记录每个档位的成功率、avg、min、p95、p99、max和吞吐量。成功率应为100%；存在失败请求时，应先根据JSON报告和Cubelet日志排查失败原因，不能直接使用该档位的时延数据。

### 基于Snapshot启动沙箱

该场景使用`bench_create_concurrency.py`脚本：先从模板创建一个Sandbox并制作快照，执行1次预热恢复后，每轮从该快照并发创建指定数量的Sandbox，统计整批wall耗时和均摊耗时。每轮结束后删除该轮创建的Sandbox，全部轮次结束后删除快照。

按并发数1、10、20、50依次执行，每个档位测量3轮。

```bash
python3 examples/snapshot-rollback-clone/bench_create_concurrency.py -c 1 -n 3
python3 examples/snapshot-rollback-clone/bench_create_concurrency.py -c 10 -n 3 --no-header
python3 examples/snapshot-rollback-clone/bench_create_concurrency.py -c 20 -n 3 --no-header
python3 examples/snapshot-rollback-clone/bench_create_concurrency.py -c 50 -n 3 --no-header
```

其中`-c`为并发数，`-n`为测量轮数。输出列依次为并发数、每轮Sandbox数、轮数、wall的avg、min、p95、max，以及均摊耗时`per_avg`。脚本异常退出时，应执行[测试准备](#测试准备)第5步清理残留Sandbox，并检查快照是否残留。

### Pause/Resume

该场景使用`bench_pause_resume_concurrency.py`脚本：每轮先创建指定数量的Sandbox，再并发执行Pause，然后并发执行Resume，分别统计两类操作的wall耗时和均摊耗时，最后删除这些Sandbox。脚本会先执行1轮预热，预热结果不计入统计。

按并发数1、5、10依次执行，每个档位测量5轮。

```bash
python3 examples/snapshot-rollback-clone/bench_pause_resume_concurrency.py -c 1 -n 5
python3 examples/snapshot-rollback-clone/bench_pause_resume_concurrency.py -c 5 -n 5 --no-header
python3 examples/snapshot-rollback-clone/bench_pause_resume_concurrency.py -c 10 -n 5 --no-header
```

输出列依次为并发数、轮数，Pause的avg、min、p95、max和均摊耗时`per_pause`，以及Resume的avg、min、p95、max和均摊耗时`per_resume`。

CubeSandbox v0.5.1的Pause采用全量内存拷贝方式，将Sandbox的全部匿名内存写入持久化存储，耗时与Sandbox内存大小相关；对比不同模板时应同时记录模板的内存规格。新版Pause/Resume机制的差异和相关优化见[Pause/Resume关键路径优化](#pauseresume关键路径优化)。

## 性能优化

本章介绍鲲鹏处理器上可选的CubeSandbox性能优化。各优化项都不是部署CubeSandbox的前置条件，实际收益取决于目标版本、并发规模和实际瓶颈。

优化分为以下两类，交付和回退方式不同，应分组评估：

- **宿主机内核优化：** 随宿主机内核构建和安装交付，不能通过只升级CubeSandbox组件获得。
- **CubeSandbox用户态优化：** 随CubeSandbox组件构建和安装交付，部分优化需要重建模板后才能生效。

建议按以下顺序评估：

1. 按[性能基准测试](#性能基准测试)在优化前采集基线数据。
2. 根据瓶颈从[宿主机内核优化](#宿主机内核优化)或[CubeSandbox用户态优化](#cubesandbox用户态优化)中选择优化项，每次只引入一组改动。
3. 按[补丁交付与生效核验](#补丁交付与生效核验)交付补丁，并确认实际运行路径已生效。
4. 使用相同参数复测，按[验收与回退](#验收与回退)判定收益或回退。

每个优化项依次说明作用机制、配置与核验、使用边界、来源与适配版本。适配版本是补丁自身的属性，标注某版本适配不代表该版本默认包含该功能，也不代表已完成运行验收。

### 宿主机内核优化

以下补丁均作用于宿主机内核，不改变CubeSandbox API、模板格式或日常操作方式。合入前应由操作系统或内核维护人员核对目标内核基线、硬件能力和已有等效实现。

**表 3** 宿主机内核优化补丁索引

| 补丁 | Linux主线合入状态 | 补丁获取 | 针对的瓶颈 |
| --- | --- | --- | --- |
| [KVM irqbypass XArray优化](#kvm-irqbypass-xarray优化) | 已合入，Linux v6.17起包含 | BoostKit [irqbypass XArray补丁](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/irqbypass/%5Birqbypass%5Dkvm-irqbypass-xarray-v2.patch) | 大量Sandbox并发创建或恢复时，irqbypass注册和注销的链表遍历与持锁 |
| [TLBI定向失效](#tlbi定向失效) | 未合入 | BoostKit cloud-virtual [PR #62](https://gitcode.com/boostkit/cloud-virtual/merge_requests/62) | 宿主机Stage-1与KVM Stage-2映射的TLB失效广播范围 |
| [fork/exec的FD遍历预取](#forkexec的fd遍历预取) | 未合入 | BoostKit cloud-virtual [PR #63](https://gitcode.com/boostkit/cloud-virtual/merge_requests/63) | fork/exec遍历较多FD时的缓存访问 |
| [FD表扩容使用expedited RCU](#fd表扩容使用expedited-rcu) | 未合入 | BoostKit cloud-virtual [PR #64](https://gitcode.com/boostkit/cloud-virtual/merge_requests/64) | FD表扩容期间其他FD分配线程的等待 |

未合入Linux主线的三项优化已从[juneuu/kernel_sandbox_base](https://gitcode.com/juneuu/kernel_sandbox_base/pulls)的PR中提取为独立patch，经`yuncongyue/cloud-virtual`提交到BoostKit cloud-virtual的`br-26.3.0-dev`分支，截至2026-11-16均待合入。三项补丁基于`OLK-6.6`提交`cbee1562dcea`，已核对可在该基线上依次应用，不依赖CubeSandbox v0.5.1或v0.7.1的特定用户态接口；尚未完成编译、启动、运行正确性和鲲鹏950性能验证，本指南不给出收益数字，也不表示任何发行版默认包含对应优化。

#### KVM irqbypass XArray优化

KVM irqbypass原实现使用全局链表保存producer和consumer。注册或注销对象时，需要在同一个mutex保护下遍历链表，并根据共享token匹配对象；对象数量增多时，遍历和持锁开销相应增加，大量Sandbox并发创建或恢复时表现为宿主机锁等待。该补丁使用XArray分别保存producer和consumer，并以共享token作为索引，注册时直接查找匹配对象，注销时直接删除对应项，从而减少线性遍历和持锁时间。补丁不改变现有回调关系和对外接口。

> **鲲鹏处理器测试结果：** 在鲲鹏处理器单节点、并发数为50、累计启动500个Sandbox的测试中，使用该优化后，测试记录的Sandbox启动时延从约1100 ms降低至约200 ms，降幅约82%。该结果仅作为同参数测试的参考，不代表所有环境都能获得固定收益。

- **配置与核验：** 不新增配置项，合入后随内核生效。核验时应确认运行中的内核包含该提交，并使用[启动延迟与并发扩展](#启动延迟与并发扩展)中并发数50、请求总数500的档位对比优化前后数据，该档位与上述测试结果的参数一致。
- **使用边界：** 实际收益取决于并发规模以及CPU、存储、网络和调度等瓶颈。低并发场景或irqbypass不是主要热点时，性能可能没有明显变化。回退需启动保留的原内核。
- **来源与适配版本：** 上游提交为[Linux v6.17 irqbypass XArray提交](https://git.kernel.org/pub/scm/linux/kernel/git/torvalds/linux.git/commit/?id=8394b32faecd9c63b3c436e78e62519e9548e530)，首次包含在Linux v6.17中。对于尚未包含该优化的Linux 6.6内核，可以直接考虑合入[BoostKit Linux 6.6 irqbypass XArray补丁](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/irqbypass/%5Birqbypass%5Dkvm-irqbypass-xarray-v2.patch)，合入方法可参考[openEuler irqbypass XArray合入参考PR](https://gitcode.com/openeuler/kernel/pull/26321)及其提交[openEuler OLK-6.6 irqbypass XArray适配参考提交](https://gitcode.com/openeuler/kernel/commit/c51917e52d7f267f75adeeeb747ce967adf6989b)。

#### TLBI定向失效

大量小规格Sandbox运行在多核宿主机上时，宿主机进程的用户ASID失效和KVM Stage-2失效都以TLBI广播到全部CPU，正在运行Guest的CPU也要承担这部分开销。该优化由两部分组成，分别缩小这两类失效的范围：

- **KVM Stage-2定向失效（patch 0001至0005）：** 将远程TLB刷新，以及Stage-2页表break-before-make、解除映射和延后范围刷新，改为向该VM的vCPU发送KVM_REQ_TLB_FLUSH请求，由各vCPU在重新进入Guest前执行本地失效；同时按pCPU跟踪vCPU迁移，避免迁移后残留旧表项。
- **宿主机Stage-1定向失效（patch 0006）：** 始终跟踪`mm_cpumask()`，开启后将用户ASID的range、page和mm失效改为向使用过该mm的CPU发送IPI，在目标CPU上执行本地TLBI。

- **配置与核验：** 两部分都需要同时开启编译选项和运行时开关，默认均为关闭，编入内核不等于已启用。两者只适用于VHE宿主机内核，不能用于Guest内核。

```text
CONFIG_KVM_ARM_DIRECT_TLBI=y
CONFIG_ARM64_TLBI_IPI=y
```

确认运行中的宿主机内核已启用上述编译选项：

```bash
grep -E 'CONFIG_(KVM_ARM_DIRECT_TLBI|ARM64_TLBI_IPI)=' "/boot/config-$(uname -r)" 2>/dev/null || zgrep -E 'CONFIG_(KVM_ARM_DIRECT_TLBI|ARM64_TLBI_IPI)=' /proc/config.gz
```

各项运行时参数如下，也可通过内核启动参数设置。

**表 4** TLBI定向失效运行时参数

| 参数 | 默认值 | 含义 |
| --- | --- | --- |
| `kvm.direct_tlbi` | `N` | KVM Stage-2定向失效开关。可通过`/sys/module/kvm/parameters/direct_tlbi`在运行时切换，切换后作用于已有VM的后续失效；非VHE宿主机上开启会失败 |
| `arm64_tlbi_ipi.flags` | `0` | 宿主机IPI失效路径关闭。正常模式位为`0x1` range、`0x2` page、`0x4` switch、`0x8` mm、`0x10` lazy；`0x1f`是这五项的组合，不是默认配置。也可使用等效启动参数`disable_tlbflush_is=range,page,switch,mm,lazy`关闭对应类型的Inner-Shareable广播刷新（等同于`flags=0x1f`） |
| `arm64_tlbi_ipi.max_targets` | `16` | 宿主机目标CPU数超过上限时回退广播；`0`表示不设上限 |
| `arm64_tlbi_ipi.stats` | `N` | 宿主机路径统计开关；开启后可从`arm64_tlbi_ipi.report`读取请求数、目标CPU数和各类回退次数 |

通过sysfs开启运行时参数并核验实际生效状态与宿主机IPI计数（非VHE宿主机写入`direct_tlbi`会失败，并在`dmesg`输出`direct_tlbi requires VHE`）：

```bash
echo Y > /sys/module/kvm/parameters/direct_tlbi
echo 0x1f > /sys/module/arm64_tlbi_ipi/parameters/flags
echo Y > /sys/module/arm64_tlbi_ipi/parameters/stats

cat /sys/module/kvm/parameters/direct_tlbi
cat /sys/module/arm64_tlbi_ipi/parameters/flags
cat /sys/module/arm64_tlbi_ipi/parameters/report
```

宿主机路径开启后，可同时开启`arm64_tlbi_ipi.stats`，在测试负载下检查`/sys/module/arm64_tlbi_ipi/parameters/report`中的`targets`和`fallback`等计数是否增长，以确认实际走了IPI路径。KVM路径没有统计计数，只能确认参数值，并通过[性能基准测试](#性能基准测试)对比评估。不能仅凭处理器型号或参数已开启就断言已走定向失效路径。

- **使用边界：**
    - KVM路径在nVHE、Realm和pKVM VM，以及调用方无法等待的场景保持广播。VM一旦挂载直通（VFIO）设备，在其生命周期内固定使用广播，避免与SMMU共享Stage-2时设备DMA访问已释放的页面。持有自旋锁的调用方（TLBID、HiSilicon DVMBM）也保持广播。
    - 宿主机路径在目标CPU数超过上限、关中断或内核地址空间的失效时回退广播，开启后不保证所有失效都走IPI路径。支持FEAT_TLBID的系统直接使用原有TLBIP路径，宿主机路径不生效。
    - `arm64_tlbi_ipi.flags`中的`0x80`是故意破坏正常失效行为的负向测试位，**不得用于部署配置**；也不要把未知模式位或不设目标数上限作为通用调优设置。
    - 启用`CONFIG_KVM_ARM_DIRECT_TLBI`会改变KVM内部结构，不属于稳定kABI构建，应由内核维护人员确认与发行版及模块的兼容性。
    - 将运行时开关恢复为关闭只停止定向失效，`mm_cpumask()`跟踪等编译期改动仍然保留；需要完整回退时，应启动保留的原内核。
- **来源与适配版本：** KVM Stage-2部分来自[juneuu/kernel_sandbox_base PR #4](https://gitcode.com/juneuu/kernel_sandbox_base/merge_requests/4)；宿主机部分来自[juneuu/kernel_sandbox_base PR #7](https://gitcode.com/juneuu/kernel_sandbox_base/pull/7)，是Fujitsu `disable_tlbflush_is`方案（LKML，2019）在`OLK-6.6`上的实现。两部分均未合入Linux主线，合并为6个patch后位于BoostKit cloud-virtual [PR #62](https://gitcode.com/boostkit/cloud-virtual/merge_requests/62)的`kernel/kernel-6.6.0/tlbi/`目录，需按编号顺序应用。本指南不再使用[juneuu/kernel_sandbox_base PR #1](https://gitcode.com/juneuu/kernel_sandbox_base/merge_requests/1)中的TLBI IPI实现。

#### fork/exec的FD遍历预取

该补丁在`dup_fd()`和`do_close_on_exec()`遍历FD时，提前四个描述符预取`struct file`引用计数所在缓存行，使取数与当前处理重叠，并保留原有RCU指针访问方式。它针对的是持有较多FD的进程fork/exec路径。

- **配置与核验：** 无新增Cubelet配置，也无独立运行开关，合入后随相应内核路径执行。核验应确认目标内核包含该提交，并在与生产一致的fork/exec负载下观察实际表现；仅凭补丁文件、构建日志或版本号不能推断该优化已生效。
- **使用边界：** 该优化针对内核FD对象的CPU缓存访问，**不是模板内存文件的预读或预写入**，也不会预先扩大Cubelet的FD表；未发生大量FD遍历时，不应预期固定收益。该补丁没有运行时关闭开关，回退需使用原内核或撤销补丁后重新构建。
- **来源与适配版本：** 来自[juneuu/kernel_sandbox_base PR #2](https://gitcode.com/juneuu/kernel_sandbox_base/merge_requests/2)，未合入Linux主线。补丁位于BoostKit cloud-virtual [PR #63](https://gitcode.com/boostkit/cloud-virtual/merge_requests/63)的`kernel/kernel-6.6.0/[fs]fs-prefetch-file-reference-counts-during-fork-and-exec.patch`。PR说明未提供鲲鹏950性能验收数据，本指南不据此给出收益结论。

#### FD表扩容使用expedited RCU

该补丁将`expand_fdtable()`中的`synchronize_rcu()`替换为`synchronize_rcu_expedited()`，缩短扩容期间其他FD分配线程的等待。等待只发生在扩容且共享`files_struct`（`files->count > 1`）的路径上。

- **配置与核验：** 无独立运行开关，非共享FD表或未发生扩容时行为不变。核验时应确认目标内核包含该提交，并在FD表扩容场景下同时观察其他FD分配线程的等待时间与加速RCU宽限期带来的IPI开销，不能只比较单一指标。
- **使用边界：** 该补丁只改变FD表扩容这一处RCU等待，不等于全局启用`rcu_expedited`，也不改变其他RCU同步点。补丁没有运行时关闭开关，回退需使用原内核或撤销补丁后重新构建。PR中的性能说明来自鲲鹏920，不能直接作为鲲鹏950的性能结论。
- **来源与适配版本：** 来自[juneuu/kernel_sandbox_base PR #3](https://gitcode.com/juneuu/kernel_sandbox_base/merge_requests/3)，未合入Linux主线（截至2026-11-16，主线`expand_fdtable()`仍使用`synchronize_rcu()`）。补丁位于BoostKit cloud-virtual [PR #64](https://gitcode.com/boostkit/cloud-virtual/merge_requests/64)的`kernel/kernel-6.6.0/[fs]fs-use-expedited-RCU-synchronization-when-expanding-the-fdtable.patch`。

### CubeSandbox用户态优化

以下优化随CubeSandbox组件交付，统一以[BoostKit/CubeSandbox](https://gitcode.com/boostkit/CubeSandbox)的`v0.7.1`分支为载体。该分支基于社区v0.7.1 release（`31d911e`），在其上合入面向鲲鹏的优化补丁；分支中的功能不等于社区官方v0.7.1 release的默认行为。表中合入状态截至2026-11-16，“已合入”只表示已进入对应分支，不代表已完成运行验收。

**表 5** 用户态优化项索引

| 优化项 | 针对的瓶颈 | BoostKit v0.7.1分支 | 社区上游 |
| --- | --- | --- | --- |
| [控制台输出路径（hvc0）](#控制台输出路径hvc0) | 普通控制台输出持续触发UART模拟开销 | 已合入，[!21](https://gitcode.com/boostkit/CubeSandbox/merge_requests/21) | 已合入`master`，[#1992](https://github.com/TencentCloud/CubeSandbox/pull/1992) |
| [队列通知缺失补偿（vsock超时）](#队列通知缺失补偿vsock超时) | 队列通知丢失后只能等下一次kick | 待合入，[!14](https://gitcode.com/boostkit/CubeSandbox/merge_requests/14) | — |
| [模板版本探针顺序（envd）](#模板版本探针顺序envd) | 冻结时残留异步连接，恢复后RPC等待 | 待合入，[!46](https://gitcode.com/boostkit/CubeSandbox/merge_requests/46) | 已合入`master`，[#2188](https://github.com/TencentCloud/CubeSandbox/pull/2188) |
| [Pause/Resume关键路径优化](#pauseresume关键路径优化) | Pause响应关键路径耗时，以及关闭连接与Guest冻结之间的竞态 | 已合入，[!28](https://gitcode.com/boostkit/CubeSandbox/merge_requests/28)、[!29](https://gitcode.com/boostkit/CubeSandbox/merge_requests/29)、[!32](https://gitcode.com/boostkit/CubeSandbox/merge_requests/32) | 异步释放和连接生命周期已合入`master`（[#1731](https://github.com/TencentCloud/CubeSandbox/pull/1731)、[#1925](https://github.com/TencentCloud/CubeSandbox/pull/1925)）；dirty-log来源于BoostKit !32 |

本指南的被测环境为v0.5.1。hvc0和vsock超时另有面向本指南基线源码`a164417f497234a0d787cb328b0ae96480b1569b`单独移植的v0.5.1适配补丁（`yuncongyue/CubeSandbox_6071`），属独立产物，见各优化项说明；envd探针修复和Pause/Resume关键路径优化没有v0.5.1适配。BoostKit v0.7.1分支中其他尚未合入或仍为WIP的PR不在本指南范围内。

#### 控制台输出路径（hvc0）

CubeSandbox默认用UART模拟承载Guest控制台，普通控制台输出会持续触发UART模拟开销，影响冷启动和模板制作路径。hvc0补丁把控制台切换到virtio-console，内核参数默认使用`console=hvc0`，以减少这部分开销。

- **配置与核验：** Guest镜像需支持virtio-console。更新Shim后在新Guest中回读`/proc/cmdline`，确认控制台为`hvc0`；改动前后分别记录相同模板、相同并发下的启动时延。
- **使用边界：** 只影响新的冷启动和重建的模板，恢复已有模板不会自动更换控制台。
- **来源与适配版本：** 已通过[!21](https://gitcode.com/boostkit/CubeSandbox/merge_requests/21)合入BoostKit v0.7.1分支；社区于2026-11-09在[#1992](https://github.com/TencentCloud/CubeSandbox/pull/1992)（`ba4c0d50202fc2b7b5dbd58b1406fb2f9c376da6`）合入`master`。v0.5.1适配见[!10](https://gitcode.com/yuncongyue/CubeSandbox_6071/merge_requests/10)。

#### 队列通知缺失补偿（vsock超时）

VMM的TX/RX队列依赖对端kick推进，通知一旦丢失，原实现只能等下一次kick，表现为偶发长尾时延。超时补偿在固定超时后主动重新处理TX/RX队列，把无限等待变为有界延迟。

- **配置与核验：** 固定20 ms epoll超时，无运行开关。核对实际运行的VMM版本及该超时处理路径是否生效，不能只凭版本号判断。
- **使用边界：** 20 ms不是启动时延承诺；开启后增加周期性唤醒，空闲场景也要计入这部分开销。低并发且队列通知稳定时，收益通常不明显。
- **来源与适配版本：** 面向BoostKit v0.7.1分支的[!14](https://gitcode.com/boostkit/CubeSandbox/merge_requests/14)截至2026-11-16仍待合入；v0.5.1适配见[!9](https://gitcode.com/yuncongyue/CubeSandbox_6071/merge_requests/9)。移植时需包含该补丁的后续正确性修复，不应只取早期提交。

#### 模板版本探针顺序（envd）

制作应用模板时，`collectEnvdVersion()`通过containerd exec执行`envd --version`，使用的独立vsock连接异步关闭。若紧接着冻结Guest，尚未完成关闭的连接可能被保存进模板，恢复后agent RPC等待，造成同镜像、同配置模板的启动时延不一致。

修复把版本采集移到**快照捕获完成且Guest成功恢复之后、销毁临时Cubebox之前**，使探针创建的连接不再进入模板。该修复不增加固定等待时间、不新增配置开关，并保留版本探测的best-effort行为。

- **配置与核验：** 无新增配置。更新包含修复的Cubelet后重建受影响的应用模板，观察同一模板多次冷启动的时延离散度是否收敛；仅更新组件不会修复已有模板。
- **使用边界：** 该修复只调整版本探针的位置，不改变快照前的其他等待逻辑，也不能修复与探针连接无关的启动时延波动。
- **来源与适配版本：** 面向BoostKit v0.7.1分支的回移[!46](https://gitcode.com/boostkit/CubeSandbox/merge_requests/46)截至2026-11-16仍待合入；社区于2026-11-09在[#2188](https://github.com/TencentCloud/CubeSandbox/pull/2188)（`4521d5a45e5ea8c3f560c0b01058dc24165e61e4`）合入`master`。该修复未包含在历史core6组合中，如用于v0.5.1需单独适配和验证。

#### Pause/Resume关键路径优化

以下三项针对新版Pause/Resume机制设计，依赖相应的VM拆除、连接恢复和快照管理流程才能发挥预期作用，应与该机制整体评估。

**表 6** Pause/Resume关键路径优化项

| 优化 | 作用机制 | 来源与适配版本 |
| --- | --- | --- |
| Pause尾部异步释放 | 完成VM停止和vCPU退出后，把Guest RAM解除映射、KVM句柄最终释放移出Pause响应关键路径 | 社区[#1731](https://github.com/TencentCloud/CubeSandbox/pull/1731)（2026-10-08合入）；BoostKit v0.7.1 [!28](https://gitcode.com/boostkit/CubeSandbox/merge_requests/28) |
| Pause连接与日志生命周期 | 保留agent及监控连接跨冻结，配合恢复侧连接重置与重连处理，避免关闭连接与冻结之间的竞态 | 社区[#1925](https://github.com/TencentCloud/CubeSandbox/pull/1925)（2026-10-19合入）；BoostKit v0.7.1 [!29](https://gitcode.com/boostkit/CubeSandbox/merge_requests/29) |
| dirty-log快照路径（可选） | 在支持相应快照机制的版本中，用KVM脏页记录减少符合条件的内存扫描 | BoostKit v0.7.1分支 [!32](https://gitcode.com/boostkit/CubeSandbox/merge_requests/32)；策略`host.memory.dirty_log`默认关闭 |

- **回移限制：** 不建议向v0.5.1孤立回移这组优化。v0.5.1使用不同的生命周期路径，单独叠加不能获得完整的新机制收益，还可能导致Pause性能回退。此前的六项回移组合（core6）含Pause释放、连接/日志生命周期和dirty-log补丁，仅作为历史记录，不再作为推荐方案；其构建及静态校验通过不能证明Pause收益，也不能排除回退。
- **需要这些优化时：** 升级到包含新版Pause/Resume机制及完整修复的版本，而不是向旧版本打补丁。连接优化应以包含恢复尾延迟修复的#1925为依据，不能只取曾被回退的早期#1771实现。
- **dirty-log的边界：** v0.5.1普通Pause仍请求full snapshot，回移dirty-log或打开开关不会将其变成新版增量Pause；新版脏页保存也需满足快照类型和兼容基础内存镜像等前提，对恢复VM的全量请求仍需写出完整内存。
- **dirty-log配置方式：** 该开关位于`/usr/local/services/cubetoolbox/Cubelet/dynamicconf/conf.yaml`的`host.memory.dirty_log`字段，类型为布尔值（`true`或`false`，默认为`false`）。Cubelet每隔10秒热加载该配置文件，并在后续快照恢复时随请求下发至CubeShim；如需立即生效并与已运行组件状态保持一致，修改后可执行`systemctl restart cube-sandbox-cubelet.service`。

    ```yaml
    host:
      memory:
        dirty_log: true
    ```

- **版本核对：** 社区主线、BoostKit分支与下游适配补丁分别维护，“主线已合入”不等于任一旧release已包含；具体release需逐项核对其包含的提交。

### 补丁交付与生效核验

内核补丁随宿主机内核构建和安装交付；用户态补丁通过CubeSandbox原有构建和安装流程交付，不修改社区安装器行为。默认安装根目录为`/usr/local/services/cubetoolbox`，主要用户态组件与版本化副本路径如下：

- Cubelet：`/usr/local/services/cubetoolbox/Cubelet/bin/cubelet`。
- CubeMaster、CubeAPI与network-agent：分别位于`/usr/local/services/cubetoolbox/CubeMaster/bin/cubemaster`、`/usr/local/services/cubetoolbox/CubeAPI/bin/cube-api`、`/usr/local/services/cubetoolbox/network-agent/bin/network-agent`。
- CubeShim与CubeRuntime：`/usr/local/services/cubetoolbox/cube-shim/bin/containerd-shim-cube-rs`、`/usr/local/services/cubetoolbox/cube-shim/bin/cube-runtime`，并在`/usr/local/bin/`下建立同名软链接。
- 模板恢复使用的版本化组件副本：位于`/usr/local/services/cubetoolbox/<组件名>/<版本号>/`，由`VersionedBaseDir`配置决定，默认根目录为`/usr/local/services/cubetoolbox`。

- **记录：** 更换内核或组件前备份原内核启动项、二进制、配置和模板依赖，记录源码commit、补丁集合及产物SHA256；多补丁组合逐项记录，不把组合结果当作单项证明。
- **核对：** 替换二进制后按节点角色重启对应systemd服务（计算节点仅需重启`cube-sandbox-network-agent.service`和`cube-sandbox-cubelet.service`），并核对已安装文件、版本化组件副本、运行中进程路径及内核版本，不能仅凭安装目录或版本文本认定已生效。

```bash
# 1. 重启核心服务使新二进制生效
systemctl restart cube-sandbox-cubemaster.service cube-sandbox-cube-api.service cube-sandbox-network-agent.service cube-sandbox-cubelet.service

# 2. 核对关键二进制及版本化组件副本（如有）的SHA256
sha256sum /usr/local/services/cubetoolbox/Cubelet/bin/cubelet \
  /usr/local/services/cubetoolbox/cube-shim/bin/containerd-shim-cube-rs \
  /usr/local/services/cubetoolbox/cube-shim/bin/cube-runtime

# 3. 核对运行中进程路径与宿主机内核版本
ps -ef | grep -E 'cubelet|containerd-shim-cube-rs|cube-runtime'
uname -r
```

- **选取：** BoostKit优化分支按版本机制选取补丁及其后续正确性修复，固定源码提交，不将分支功能视为官方v0.7.1默认行为。

### 验收与回退

- **对照方式：** hvc0和envd探针修复会改变模板生成过程。先保留旧模板，用相同镜像和资源规格创建新的模板ID；区分“同一模板只换运行时”的对照与“各组重建模板”的组合对照。
- **功能判定：** 使用新版Pause优化后，恢复必须保持Guest状态，日志转发不得重复或永久中断；异步资源释放要确认没有累积内存、FD、TAP或后台清理错误。
- **性能判定：** 按[性能基准测试](#性能基准测试)中与优化项相关的场景，在同一模板和相同测试参数下复测：启动延迟场景比较成功率、平均时延、P95、P99和吞吐量，Snapshot启动和Pause/Resume场景比较wall耗时和均摊耗时。任一指标明显回退时先排查生效路径，而不是继续叠加补丁。
- **回退方式：** 带开关的优化恢复原配置；通过进程环境配置的还需重启相应组件。没有开关的补丁换回原组件。之后重新核对实际运行副本SHA256及日志，不只回改YAML。
- **内核改动：** 保留可启动的旧内核和回退启动项，先在测试节点验证；内核替换与用户态补丁分组评估。不得为了复现旧案例破坏当前已验证部署。

## vNMI兼容问题

本章说明一项快照正确性约束，不属于性能优化。只有目标内核已合入[ARM64 KVM vNMI patchset](https://mailweb.openeuler.org/archives/list/kernel@openeuler.org/thread/ZRW2NMY5DXWIF25JSZRHM7W7XFC3RTQH/)，并在支持FEAT_NMI的宿主机上向Guest启用vNMI时，才需要处理该问题；目标内核未合入vNMI系列时只使用低32位，不受影响。

**问题原因：** CubeSandbox v0.5.1在ARM64 vGIC快照中以32位数据保存和恢复`ICC_AP1Rn_EL1`，`ICH_AP1Rn_EL2`高32位中的NMI优先级状态可能无法被完整保存和恢复，导致快照恢复异常。

**处理方法：**

- 使用CubeSandbox v0.5.1时不得为Guest启用vNMI。
- 确认目标内核包含vNMI系列后，可以直接考虑合入[BoostKit ARM64 vNMI兼容补丁](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/%5Bkvm%5Darm64-vgic-v3-Restrict-ICH_AP1Rn_EL2-accesses-to-64-bit-only-with-vNMI.patch)，合入方法可参考openEuler kernel [PR #27059](https://gitcode.com/openeuler/kernel/pull/27059)。合入前应由操作系统或内核维护人员审核补丁适配性。

## 故障排除

### 常见安装问题

**表 7** CubeSandbox常见安装问题

| 问题 | 典型现象 | 处理方法 |
| --- | --- | --- |
| 安装包架构错误 | 启动组件时报Exec format error | 确认uname -m为aarch64，并下载文件名包含arm64的安装包 |
| KVM不可用 | 预检提示/dev/kvm not found | 使用开启虚拟化能力的物理机或裸金属服务器，检查KVM模块和设备权限 |
| XFS或reflink不满足 | 预检提示not XFS，模板制作失败 | 将独立XFS数据盘挂载到/data/cubelet，并确认xfs_info显示reflink=1 |
| bpffs未挂载 | eBPF或CubeVS初始化失败 | 确认内核支持bpf文件系统并挂载/sys/fs/bpf |
| cgroup CPU控制器不可用 | Cubelet CPU配额初始化失败 | 检查cgroup版本及cgroup.controllers，按发行版要求启用CPU控制器 |
| 沙箱网段冲突 | 安装预检失败、模板探针超时或Sandbox网络不通 | 设置不冲突的CUBE_SANDBOX_NETWORK_CIDR后重新安装 |
| 镜像拉取失败 | Docker返回超时、DNS或TLS错误 | 使用MIRROR=cn，检查Docker DNS、代理、仓库连通性和磁盘空间 |
| 端口占用 | 服务启动失败或监听检查不通过 | 使用ss -lntp定位占用进程，释放端口或按安装配置修改端口 |
| 核心服务未启动 | systemctl is-active不是active | 查看安装日志、journalctl及/data/log/Cubelet、/data/log/CubeVmm |

### 模板或快照启动失败的解决方法

**问题现象：** 模板长时间不是`READY`，或者从模板、快照创建Sandbox失败。

**原因分析：** 常见原因包括ARM64镜像不可用、`/data/cubelet`未启用XFS reflink、KVM不可用、模板探针失败、Cubelet或VMM异常。

快照恢复失败还可能是宿主机默认启用vNMI，但CubeSandbox仍按32位保存和恢复`ICC_AP1Rn_EL1`。

**解决方法：** 依次检查`/dev/kvm`、`xfs_info /data/cubelet`、模板任务状态，以及`/data/log/Cubelet/`、`/data/log/CubeVmm/`下的业务日志。

修复环境或镜像问题后，模板应进入`READY`状态。

如果目标内核包含vNMI系列，vGIC状态错误还需确认内核包含openEuler kernel PR #27059对应修复，并确认CubeSandbox Guest没有启用vNMI。

## 参考资料

- [CubeSandbox源码仓库](https://github.com/TencentCloud/CubeSandbox)
- [CubeSandbox 快速开始](https://cubesandbox.com/zh/guide/quickstart.html)
- [CubeSandbox ARM64裸金属部署](https://cubesandbox.com/zh/guide/bare-metal-deploy.html)
- [CubeSandbox v0.5.0 Release](https://github.com/TencentCloud/CubeSandbox/releases/tag/v0.5.0)
- [CubeSandbox v0.5.1 Release](https://github.com/TencentCloud/CubeSandbox/releases/tag/v0.5.1)
- [CubeSandbox v0.5.1 Python SDK版本信息](https://github.com/TencentCloud/CubeSandbox/blob/v0.5.1/sdk/python/pyproject.toml)
- [CubeSandbox官方CNB镜像](https://cnb.cool/CubeSandbox/CubeSandbox)
- [CubeSandbox 模板概览](https://cubesandbox.com/zh/guide/templates.html)
- [CubeSandbox 快照、回滚与克隆](https://cubesandbox.com/zh/guide/snapshot-rollback-clone.html)
- [CubeSandbox 服务管理与日志](https://cubesandbox.com/zh/guide/service-management.html)
- [CubeSandbox部署排障](https://github.com/TencentCloud/CubeSandbox/blob/v0.5.1/docs/zh/guide/troubleshooting/deployment.md)
- [CubeSandbox沙箱网段冲突排障](https://github.com/TencentCloud/CubeSandbox/blob/v0.5.1/docs/zh/guide/troubleshooting/local-network-cidr-conflict.md)
- [cube-bench 使用说明](https://github.com/TencentCloud/CubeSandbox/tree/v0.7.1/examples/cube-bench)
- [CubeSandbox快照、回滚与克隆示例及基准测试脚本](https://github.com/TencentCloud/CubeSandbox/tree/v0.7.1/examples/snapshot-rollback-clone)
- [CubeSandbox性能基准测试](https://cubesandbox.com/zh/blog/posts/2026-06-01-cubesandbox-perf-benchmark.html)
- [CubeSandbox v0.5.1 ARM64 vGIC状态实现](https://github.com/TencentCloud/CubeSandbox/blob/v0.5.1/hypervisor/hypervisor/src/kvm/aarch64/gic/icc_regs.rs)
- [社区PR #1731：Pause尾部异步释放](https://github.com/TencentCloud/CubeSandbox/pull/1731)
- [社区PR #1925：保留Pause连接并修复恢复尾延迟](https://github.com/TencentCloud/CubeSandbox/pull/1925)
- [社区PR #1992：ARM64使用virtio-console](https://github.com/TencentCloud/CubeSandbox/pull/1992)
- [社区PR #2188：快照后采集envd版本](https://github.com/TencentCloud/CubeSandbox/pull/2188)
- [BoostKit PR !46：envd版本探针顺序修复的v0.7.1回移](https://gitcode.com/boostkit/CubeSandbox/merge_requests/46)
- [Linux v6.17 irqbypass XArray提交](https://git.kernel.org/pub/scm/linux/kernel/git/torvalds/linux.git/commit/?id=8394b32faecd9c63b3c436e78e62519e9548e530)
- [BoostKit Linux 6.6 irqbypass XArray补丁](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/irqbypass/%5Birqbypass%5Dkvm-irqbypass-xarray-v2.patch)
- [openEuler irqbypass XArray合入参考PR](https://gitcode.com/openeuler/kernel/pull/26321)
- [openEuler OLK-6.6 irqbypass XArray适配参考提交](https://gitcode.com/openeuler/kernel/commit/c51917e52d7f267f75adeeeb747ce967adf6989b)
- [OLK-6.6内核优化补丁PR列表](https://gitcode.com/juneuu/kernel_sandbox_base/pulls)
- [BoostKit cloud-virtual PR #62：TLBI定向失效补丁](https://gitcode.com/boostkit/cloud-virtual/merge_requests/62)
- [BoostKit cloud-virtual PR #63：fork/exec的FD遍历预取补丁](https://gitcode.com/boostkit/cloud-virtual/merge_requests/63)
- [BoostKit cloud-virtual PR #64：FD表扩容使用expedited RCU补丁](https://gitcode.com/boostkit/cloud-virtual/merge_requests/64)
- [ARM64 KVM vNMI patchset](https://mailweb.openeuler.org/archives/list/kernel@openeuler.org/thread/ZRW2NMY5DXWIF25JSZRHM7W7XFC3RTQH/)
- [BoostKit ARM64 vNMI兼容补丁](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/%5Bkvm%5Darm64-vgic-v3-Restrict-ICH_AP1Rn_EL2-accesses-to-64-bit-only-with-vNMI.patch)
- [openEuler OLK-6.6 vNMI兼容补丁PR](https://gitcode.com/openeuler/kernel/pull/27059)

## 修订记录

| 文档版本 | 发布日期   | 修改说明         |
| -------- | ---------- | ---------------- |
| 01       | 2026-12-30 | 第一次正式发布。 |
