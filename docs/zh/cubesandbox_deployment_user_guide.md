# CubeSandbox鲲鹏适配和优化 用户指南

本文档介绍CubeSandbox在鲲鹏950服务器上的适配与优化，涵盖环境要求检查、CubeSandbox安装与核心服务检查、ARM64模板制作与快照验证，以及KVM irqbypass优化补丁和vNMI兼容限制，适用于需要在鲲鹏950服务器上部署和使用CubeSandbox的用户。

## 简介

CubeSandbox是基于RustVMM和KVM的沙箱系统。在鲲鹏服务器上部署时，CubeSandbox使用鲲鹏处理器提供的ARM64虚拟化能力运行MicroVM。

CubeSandbox从v0.5.0开始提供ARM64全栈支持。本文以已在ARM64环境完成验证的CubeSandbox v0.5.1为例，其对应的Python SDK包版本为0.5.0。

除非特别说明，本文后续安装和测试命令均使用该版本组合。[性能优化](#性能优化)章节另外说明已确认的v0.7.1优化补丁及其v0.5.1回移范围；这些补丁不等于官方同名release默认包含的功能。

本指南面向鲲鹏950处理器，介绍CubeSandbox的部署、模板制作、基础验证和性能优化过程，主要包含以下几个步骤。

1. 确认ARM64、KVM、XFS和基础软件版本满足要求。
2. 安装CubeSandbox并检查核心服务。
3. 制作ARM64模板，验证Sandbox和快照功能。
4. 了解irqbypass、TLBI IPI和FD路径内核优化，以及vNMI兼容限制。
5. 根据瓶颈选择版本对应的性能补丁，验证配置、实际生效路径和收益。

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
| 可选性能评估工具 | cube-bench；构建时需要Go 1.25.0或以上版本 |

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

鲲鹏950服务器使用原生ARM64 KVM，不安装仅面向x86_64的PVM宿主机内核。本文使用已完成ARM64验证的CubeSandbox v0.5.1 ARM64 release安装包，并以root用户执行安装。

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

按照以下步骤安装与CubeSandbox v0.5.1配套的Python SDK 0.5.0，并检查安装结果。

API地址和密钥在内核安装、重启后的[采集性能数据](#采集性能数据)步骤中设置，避免重启导致环境变量丢失。

1. 安装Python SDK。

    ```bash
    python3 -m pip install 'cubesandbox==0.5.0'
    ```

2. 检查SDK版本。

    ```bash
    python3 -c 'from importlib.metadata import version; print(version("cubesandbox"))'
    ```

    期望输出`0.5.0`。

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

脚本无异常退出且输出`snapshot-ok`，表示快照创建、恢复和状态继承正常。如果该步骤在vGIC寄存器保存或恢复阶段失败，应检查后文所述的vNMI兼容问题。

## 内核优化与兼容性补丁

本章说明宿主机内核侧的改动：KVM irqbypass优化及其压测方法、面向`OLK-6.6`的三项内核补丁，以及vNMI兼容约束。内核补丁的收益取决于目标内核基线和硬件条件，本章不给出未经核验的收益数字。

### KVM irqbypass优化补丁

#### 优化效果

> **鲲鹏服务器测试结果：** 在鲲鹏服务器单节点、并发数为50、累计启动500个Sandbox的测试中，使用KVM irqbypass XArray优化后，测试记录的Sandbox启动时延从约1100 ms降低至约200 ms。

该结果对应的时延降幅约为82%，仅作为同参数测试的参考，不代表所有环境都能获得固定收益。

KVM irqbypass XArray优化可能减少大量Sandbox并发创建或恢复时的宿主机锁等待，从而改善创建或恢复延迟及吞吐量。该优化不改变CubeSandbox API、模板格式或日常操作方式。

实际收益取决于并发规模以及CPU、存储、网络和调度等瓶颈。低并发场景或irqbypass不是主要热点时，性能可能没有明显变化。

因此，不能将该优化视为固定收益或CubeSandbox部署的前置条件。

#### 构建压测工具

使用与验证环境一致的CubeSandbox v0.5.1源码构建cube-bench。优先从GitHub下载。

```bash
git clone --depth 1 --branch v0.5.1 \
  https://github.com/TencentCloud/CubeSandbox.git CubeSandbox
```

如果无法访问GitHub，使用CubeSandbox官方CNB镜像。两个仓库的`v0.5.1`标签指向同一个源码提交。

```bash
git clone --depth 1 --branch v0.5.1 \
  https://cnb.cool/CubeSandbox/CubeSandbox.git CubeSandbox
```

使用Go 1.25.0或以上版本构建。

```bash
cd CubeSandbox/examples/cube-bench
make
```

#### 采集性能数据

内核安装并重启后，在当前Shell中设置API地址、密钥和前文记录的模板ID。CubeAPI不在本机时，应将回环地址替换为实际地址。

```bash
export CUBE_API_URL=http://127.0.0.1:3000
export E2B_API_URL=http://127.0.0.1:3000
export E2B_API_KEY=e2b_000000
export CUBE_TEMPLATE_ID='<create-from-image输出的template-id>'
```

生产环境应将示例密钥替换为实际密钥，且不得将密钥提交到代码仓库。

优化前后应使用相同的模板、并发数、请求总数和预热次数。以下参考参数与前述结果一致：并发数50、请求总数500、预热3轮，并采用`create-only`模式。

```bash
./bin/cube-bench \
  --api-url "$E2B_API_URL" \
  --api-key "$E2B_API_KEY" \
  --template "$CUBE_TEMPLATE_ID" \
  --concurrency 50 \
  --total 500 \
  --warmup 3 \
  --mode create-only \
  --no-tui \
  --output result.json
```

分别记录优化前后的成功率、平均时延、P95、P99和吞吐量。只有测试参数及服务器负载条件一致时，结果才可用于评估优化收益。

#### 基本原理

KVM irqbypass原实现使用全局链表保存producer和consumer。注册或注销对象时，需要在同一个mutex保护下遍历链表，并根据共享token匹配对象；对象数量增多时，遍历和持锁开销会相应增加。

优化补丁使用XArray分别保存producer和consumer，并以共享token作为索引。注册时可直接查找匹配对象，注销时可直接删除对应项，从而减少线性遍历和锁占用时间。

补丁不改变现有回调关系和对外接口。

#### 上游和下游补丁

该优化的上游提交为[Linux v6.17 irqbypass XArray提交](https://git.kernel.org/pub/scm/linux/kernel/git/torvalds/linux.git/commit/?id=8394b32faecd9c63b3c436e78e62519e9548e530)，首次包含在Linux v6.17中。

对于尚未包含该优化的Linux 6.6内核，可以直接考虑合入[BoostKit Linux 6.6 irqbypass XArray补丁](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/irqbypass/%5Birqbypass%5Dkvm-irqbypass-xarray-v2.patch)。

补丁合入方法可参考[openEuler irqbypass XArray合入参考PR](https://gitcode.com/openeuler/kernel/pull/26321)及其提交[openEuler OLK-6.6 irqbypass XArray适配参考提交](https://gitcode.com/openeuler/kernel/commit/c51917e52d7f267f75adeeeb747ce967adf6989b)。

合入前应由操作系统或内核维护人员确认目标内核基线与补丁适配。

### OLK-6.6内核优化补丁

宿主机侧的TLB失效广播、进程fork/exec时的FD遍历以及FD表扩容，在大量Sandbox并发创建或恢复时都会放大宿主机开销。[juneuu/kernel_sandbox_base](https://gitcode.com/juneuu/kernel_sandbox_base/pulls)提供以下三项面向`OLK-6.6`的宿主机内核补丁，分别针对上述三条路径。三项补丁不依赖CubeSandbox v0.5.1或v0.7.1的特定用户态接口，也不改变CubeSandbox API、模板格式或日常操作方式。

截至2026-11-10，下列三个PR均为**待合入**。表中的源码提交用于固定本次说明的源码范围，不代表已完成生产验收，也不表示任何发行版默认包含对应优化。

**表 2** OLK-6.6内核优化补丁索引

| 补丁 | 源码提交 | 针对的瓶颈 |
| --- | --- | --- |
| [!1：ARM64/KVM定向TLBI IPI](https://gitcode.com/juneuu/kernel_sandbox_base/merge_requests/1) | `b08a26de8ba2` | 宿主机与KVM Stage-2映射的TLB失效广播范围 |
| [!2：fork/exec的FD遍历预取](https://gitcode.com/juneuu/kernel_sandbox_base/merge_requests/2) | `1e79e2b0de78` | fork/exec遍历较多FD时的缓存访问 |
| [!3：FD表扩容使用expedited RCU](https://gitcode.com/juneuu/kernel_sandbox_base/merge_requests/3) | `2fe4f78644da` | FD表扩容期间其他FD分配线程的等待 |

#### ARM64/KVM定向TLBI IPI（!1）

该补丁针对宿主机用户地址空间和KVM VHE Stage-2映射，向相关CPU发送IPI执行本地TLB失效，减少广播范围；未解除有效叶子映射时，跳过不必要的延后Stage-2失效。两条IPI路径在条件不满足时保留广播回退。

- **配置与核验：** 需要同时满足编译配置和运行时参数，补丁中的默认值均为`n`，编入内核不等于已启用。宿主机路径要求运行于VHE宿主环境；KVM路径还会检查默认虚拟化模式、DVM广播过滤能力、保护VM及固定VMID等条件，不能仅凭处理器型号或参数为开启就断言走了IPI路径。KVM开关在VM创建及失效操作时读取，关闭期间创建的VM没有该路径所需的状态，之后打开开关不会自动将这些VM切换到IPI路径，应对后续新建VM核验。该配置只用于宿主机内核，不能直接用于Guest内核。

```text
CONFIG_ARM64_TLBI_IPI=y
CONFIG_KVM_ARM_TLBI_IPI=y
```

各项运行时参数如下，也可通过内核启动参数设置。两个IPI开关默认关闭，目标CPU数上限默认为`16`。

**表 3** TLBI IPI运行时参数

| 参数 | 默认值 | 含义 |
| --- | --- | --- |
| `arm64_tlbi_ipi.flags` | `0` | 宿主机IPI失效路径关闭。正常模式位为`0x1` range、`0x2` page、`0x4` switch、`0x8` mm、`0x10` lazy；`31`（`0x1f`）是这五项的组合，不是默认配置 |
| `kvm-arm.tlbi_ipi` | `0` | KVM Stage-2 IPI路径关闭；设为`1`时，为符合条件的新建VM启用该路径 |
| `arm64_tlbi_ipi.max_targets` | `16` | 宿主机目标CPU数超过上限时回退广播；`0`表示不设上限 |
| `kvm-arm.tlbi_ipi_max_targets` | `16` | KVM目标CPU数超过上限时回退广播；`0`表示不设上限 |

- **使用边界：** 目标CPU数超过上限、模式或调用上下文不受支持时回退广播，开启后不保证所有失效都走IPI路径。`flags`中的`0x80`是故意破坏正常失效行为的负向测试位，**不得用于部署配置**；也不要把未知模式位或不设目标数上限作为通用调优设置。启用KVM配置会改变内部结构，不属于稳定kABI构建，应由内核维护人员确认与发行版及模块的兼容性。PR中记录了相关文件编译、完整ARM64 RPM构建和包完整性检查，但尚未记录启动、运行正确性及性能测试，不能将构建成功当作运行验收。将`arm64_tlbi_ipi.flags`恢复为`0`、`kvm-arm.tlbi_ipi`恢复为`0`只关闭对应IPI路径，不撤销补丁中的CPU跟踪和Stage-2空解除映射优化；需要完整回退时，应启动保留的原内核。
- **来源与适配版本：** [juneuu/kernel_sandbox_base !1](https://gitcode.com/juneuu/kernel_sandbox_base/merge_requests/1)，源码提交`b08a26de8ba2`，截至2026-11-10仍待合入。补丁面向`OLK-6.6`宿主机内核，需与目标内核基线逐项核对后再评估合入；“待合入”表示尚未进入上游主线，不代表任何发行版已默认包含该优化。

#### fork/exec的FD遍历预取（!2）

该补丁在`dup_fd()`和`do_close_on_exec()`遍历FD时，提前四个描述符预取`struct file`引用计数所在缓存行，使取数与当前处理重叠，并保留原有RCU指针访问方式。它针对的是持有较多FD的进程fork/exec路径。

- **配置与核验：** 无新增Cubelet配置，也无独立运行开关，合入后随相应内核路径执行。核验应确认目标内核包含该提交，并在与生产一致的fork/exec负载下观察实际表现；仅凭补丁文件、构建日志或版本号不能推断该优化已生效。
- **使用边界：** 该优化针对内核FD对象的CPU缓存访问，**不是模板内存文件的预读或预写入**，也不会预先扩大Cubelet的FD表；未发生大量FD遍历时，不应预期固定收益。该补丁没有运行时关闭开关，回退需使用原内核或撤销补丁后重新构建。
- **来源与适配版本：** [juneuu/kernel_sandbox_base !2](https://gitcode.com/juneuu/kernel_sandbox_base/merge_requests/2)，源码提交`1e79e2b0de78`，截至2026-11-10仍待合入。PR说明未提供鲲鹏950性能验收数据，本指南不据此给出收益结论。

#### FD表扩容使用expedited RCU（!3）

该补丁将`expand_fdtable()`中的`synchronize_rcu()`替换为`synchronize_rcu_expedited()`，缩短扩容期间其他FD分配线程的等待。等待只发生在扩容且共享`files_struct`（`files->count > 1`）的路径上。

- **配置与核验：** 无独立运行开关，非共享FD表或未发生扩容时行为不变。核验时应确认目标内核包含该提交，并在FD表扩容场景下同时观察其他FD分配线程的等待时间与加速RCU宽限期带来的IPI开销，不能只比较单一指标。
- **使用边界：** 该补丁只改变FD表扩容这一处RCU等待，不等于全局启用`rcu_expedited`，也不改变其他RCU同步点。补丁没有运行时关闭开关，回退需使用原内核或撤销补丁后重新构建。PR中的性能说明来自鲲鹏920，不能直接作为鲲鹏950的性能结论。
- **来源与适配版本：** [juneuu/kernel_sandbox_base !3](https://gitcode.com/juneuu/kernel_sandbox_base/merge_requests/3)，源码提交`2fe4f78644da`，截至2026-11-10仍待合入。补丁面向`OLK-6.6`宿主机内核，合入前需由内核维护人员确认基线适配。

**范围说明：** 上述三项均为宿主机内核补丁，不能通过只升级CubeSandbox组件获得；合入前应核对目标内核基线、硬件能力和已有等效实现。本指南仅记录补丁机制、配置和适用条件，不新增未经核验的收益数字。

### vNMI兼容问题（可选）

CubeSandbox v0.5.1在ARM64 vGIC快照中以32位数据保存和恢复`ICC_AP1Rn_EL1`。目标内核未合入vNMI系列时只使用低32位，不存在该兼容问题。

如果目标内核合入了[ARM64 KVM vNMI patchset](https://mailweb.openeuler.org/archives/list/kernel@openeuler.org/thread/ZRW2NMY5DXWIF25JSZRHM7W7XFC3RTQH/)，并在支持FEAT_NMI的宿主机上向Guest启用vNMI，可能触发兼容问题。

`ICH_AP1Rn_EL2`高32位中的NMI优先级状态可能无法被CubeSandbox完整保存和恢复。

只有确认目标内核包含vNMI系列时，才需要处理该兼容问题。

可以直接考虑合入[BoostKit ARM64 vNMI兼容补丁](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/%5Bkvm%5Darm64-vgic-v3-Restrict-ICH_AP1Rn_EL2-accesses-to-64-bit-only-with-vNMI.patch)。

补丁合入方法可参考openEuler kernel [PR #27059](https://gitcode.com/openeuler/kernel/pull/27059)。

使用CubeSandbox v0.5.1时不得为Guest启用vNMI。合入前应由操作系统或内核维护人员确认目标内核已经包含vNMI系列，并审核补丁适配性。

## 性能优化

本章按优化所针对的瓶颈组织，逐个补丁说明作用机制、配置与生效核验、使用边界和来源与适配版本。适配版本是补丁自身的属性，随补丁一并给出，不用来划分章节；标注某版本适配，也不代表该版本默认包含该功能或已完成运行验收。宿主机内核侧的[kvm irqbypass优化补丁](#kvm-irqbypass优化补丁)和[OLK-6.6内核优化补丁](#olk-66内核优化补丁)见前一章，与本章的用户态补丁分开评估。

**来源与适配的约定**

- **来源：** 该优化首次合入的位置，以及合入状态（社区`master`、BoostKit分支或待合入）。
- **适配：** 已针对哪个版本打包，以及该适配产物是否为独立移植。
- **v0.5.1适配：** 面向本指南基线源码`a164417f497234a0d787cb328b0ae96480b1569b`单独移植并验证的补丁（`yuncongyue/CubeSandbox_6071`），属独立产物，不等同于任何官方release已包含该优化。
- **合入状态：** 标注的合入状态取自对应仓库的合并请求记录；未标注状态的项，以该仓库当前状态为准。“已合入”指已进入对应主线或分支，不代表任何release默认包含该补丁或已完成运行验收。

**表 4** 用户态优化项索引

| 优化项 | 针对的瓶颈 | 来源与适配版本 | 使用边界 |
| --- | --- | --- | --- |
| 控制台输出路径（hvc0） | 普通控制台输出持续触发UART模拟开销 | 来源：社区[#1992](https://github.com/TencentCloud/CubeSandbox/pull/1992)（`ba4c0d5`，2026-11-09合入）；适配：BoostKit v0.7.1 [!21](https://gitcode.com/boostkit/CubeSandbox/merge_requests/21)、v0.5.1 [!10](https://gitcode.com/yuncongyue/CubeSandbox_6071/merge_requests/10) | Guest需支持virtio-console；须重建模板 |
| 队列通知缺失补偿（vsock超时） | 队列通知丢失后只能等下一次kick | 来源：BoostKit [!14](https://gitcode.com/boostkit/CubeSandbox/merge_requests/14)（待合入）；适配：v0.5.1 [!9](https://gitcode.com/yuncongyue/CubeSandbox_6071/merge_requests/9) | 固定20 ms超时，增加周期性唤醒 |
| 模板冻结前状态观察（settle gate） | 冻结时Guest仍有活跃工作，瞬时状态进入模板 | 来源：BoostKit [!27](https://gitcode.com/boostkit/CubeSandbox/merge_requests/27)（已合入v0.7.1分支）；适配：BoostKit v0.7.1、v0.5.1 [!11](https://gitcode.com/yuncongyue/CubeSandbox_6071/merge_requests/11) | best-effort，增加模板制作等待 |
| 模板版本探针顺序（envd） | 冻结时残留异步连接，恢复后RPC等待 | 来源：社区[#2188](https://github.com/TencentCloud/CubeSandbox/pull/2188)（`4521d5a`，2026-11-09合入）；适配：BoostKit v0.7.1回移 [!46](https://gitcode.com/boostkit/CubeSandbox/merge_requests/46)（待合入） | 只修复新制作的模板 |
| Pause尾部异步释放 | Pause响应关键路径包含Guest RAM解除映射与KVM句柄释放 | 来源：社区[#1731](https://github.com/TencentCloud/CubeSandbox/pull/1731)（2026-10-08合入）；适配：BoostKit v0.7.1 [!28](https://gitcode.com/boostkit/CubeSandbox/merge_requests/28) | 依赖新版Pause/Resume机制 |
| Pause连接与日志生命周期 | 关闭连接与Guest冻结之间的竞态 | 来源：社区[#1925](https://github.com/TencentCloud/CubeSandbox/pull/1925)（2026-10-19合入）；适配：BoostKit v0.7.1 [!29](https://gitcode.com/boostkit/CubeSandbox/merge_requests/29) | 依赖新版机制；须含恢复尾延迟修复 |
| dirty-log快照路径（可选） | 全量内存扫描 | 来源：BoostKit [!32](https://gitcode.com/boostkit/CubeSandbox/merge_requests/32)；适配：v0.7.1分支，策略`host.memory.dirty_log`默认关闭，无v0.5.1适配 | 依赖快照机制，v0.5.1不适用 |

**范围说明：** 本指南不提供FD表预扩和GIC可写缓冲区修复的v0.5.1适配，不应套用它们的效果或正确性结论。[vNMI兼容补丁](#vnmi兼容问题可选)属于正确性约束，不作为性能收益项。

### 控制台输出路径（hvc0）

CubeSandbox默认用UART模拟承载Guest控制台，普通控制台输出会持续触发UART模拟开销，影响冷启动和模板制作路径。hvc0补丁把控制台切换到virtio-console，内核参数默认使用`console=hvc0`，以减少这部分开销。

- **配置与核验：** Guest镜像需支持virtio-console。更新Shim后在新Guest中回读`/proc/cmdline`，确认控制台为`hvc0`；改动前后分别记录相同模板、相同并发下的启动时延。
- **使用边界：** 只影响新的冷启动和重建的模板，恢复已有模板不会自动更换控制台。
- **来源与适配版本：** 社区于2026-11-09在[#1992](https://github.com/TencentCloud/CubeSandbox/pull/1992)（`ba4c0d50202fc2b7b5dbd58b1406fb2f9c376da6`）合入`master`；BoostKit v0.7.1为[!21](https://gitcode.com/boostkit/CubeSandbox/merge_requests/21)；v0.5.1适配见[!10](https://gitcode.com/yuncongyue/CubeSandbox_6071/merge_requests/10)。

### 队列通知缺失补偿（vsock超时）

VMM的TX/RX队列依赖对端kick推进，通知一旦丢失，原实现只能等下一次kick，表现为偶发长尾时延。超时补偿在固定超时后主动重新处理TX/RX队列，把无限等待变为有界延迟。

- **配置与核验：** 固定20 ms epoll超时，无运行开关。核对实际运行的VMM版本及该超时处理路径是否生效，不能只凭版本号判断。
- **使用边界：** 20 ms不是启动时延承诺；开启后增加周期性唤醒，空闲场景也要计入这部分开销。低并发且队列通知稳定时，收益通常不明显。
- **来源与适配版本：** BoostKit [!14](https://gitcode.com/boostkit/CubeSandbox/merge_requests/14)截至2026-11-10仍待合入；v0.5.1适配见[!9](https://gitcode.com/yuncongyue/CubeSandbox_6071/merge_requests/9)。移植时需包含该补丁的后续正确性修复，不应只取早期提交。

### 模板冻结前状态观察（settle gate）

AppSnapshot在Guest仍有活跃工作时冻结，会把瞬时状态写入模板，导致同镜像、同配置的模板启动时延不一致。settle gate在冻结前通过宿主机vCPU线程的CPU时间观察一个相对安静的窗口，再执行快照。

- **配置位置：** 合并到Cubelet**实际加载**的动态配置中，不要覆盖整个配置文件。默认路径为`/usr/local/services/cubetoolbox/Cubelet/dynamicconf/conf.yaml`；使用自定义启动参数时以实际路径为准。

```yaml
common:
  template_settle:
    enabled: true
    poll_interval: 200ms
    quiet_window: 2s
    min_wait: 1s
    max_wait: 60s
    busy_threshold: 0.1
    quiet_ratio: 0.8
    bail_after: 10s
```

- **参数含义：** 上例为ARM64默认值。`busy_threshold`是按一个CPU折算的vCPU总忙碌比例阈值，`quiet_ratio`是窗口内安静样本比例，不要理解为每个vCPU必须连续空闲2秒。
- **优先级：** 内置默认值 < YAML < `CUBE_TEMPLATE_SETTLE_*`环境变量。YAML热更新作用于后续AppSnapshot；改YAML未生效时应检查Cubelet进程环境，例如`CUBE_TEMPLATE_SETTLE_ENABLED`、`CUBE_TEMPLATE_SETTLE_MAX_WAIT_MS`。
- **生效核验：** 先按默认值制作新模板，检查`settle-gate: guest settled`日志。出现`skipped`、`timeout`或`bailing early`时记录实际退出原因，不能因模板变为`READY`就认定已通过安静窗口。
- **使用边界：** best-effort机制，跳过或超时后继续制作，不能作为模板必然稳定的保证；会增加模板制作等待，时限紧张时可缩短`max_wait`，关闭使用`enabled: false`并同时排除环境变量覆盖。
- **来源与适配版本：** BoostKit [!27](https://gitcode.com/boostkit/CubeSandbox/merge_requests/27)已合入BoostKit v0.7.1分支；v0.5.1适配见[!11](https://gitcode.com/yuncongyue/CubeSandbox_6071/merge_requests/11)。配置项只在已包含该补丁的组件上有效。

### 模板版本探针顺序（envd）

制作应用模板时，`collectEnvdVersion()`通过containerd exec执行`envd --version`，使用的独立vsock连接异步关闭。若紧接着冻结Guest，尚未完成关闭的连接可能被保存进模板，恢复后agent RPC等待，造成同镜像、同配置模板的启动时延不一致。

修复把版本采集移到**快照捕获完成且Guest成功恢复之后、销毁临时Cubebox之前**，使探针创建的连接不再进入模板。该修复不增加固定等待时间、不新增配置开关，并保留版本探测的best-effort行为。

- **配置与核验：** 无新增配置。更新包含修复的Cubelet后重建受影响的应用模板，观察同一模板多次冷启动的时延离散度是否收敛；仅更新组件不会修复已有模板。
- **使用边界：** 与模板settle gate不能相互替代——该修复保留了快照前的`waitGuestSettled()`，只调整版本探针的位置。
- **来源与适配版本：** 社区于2026-11-09在[#2188](https://github.com/TencentCloud/CubeSandbox/pull/2188)（`4521d5a45e5ea8c3f560c0b01058dc24165e61e4`）合入`master`；面向v0.7.1的回移[!46](https://gitcode.com/boostkit/CubeSandbox/merge_requests/46)截至2026-11-10待合入，也未包含在历史core6组合中，如用于v0.5.1需单独适配和验证。

### Pause/Resume关键路径优化

以下三项针对新版Pause/Resume机制设计，依赖相应的VM拆除、连接恢复和快照管理流程才能发挥预期作用，应与该机制整体评估。

**表 5** Pause/Resume关键路径优化项

| 优化 | 作用机制 | 来源与适配版本 |
| --- | --- | --- |
| Pause尾部异步释放 | 完成VM停止和vCPU退出后，把Guest RAM解除映射、KVM句柄最终释放移出Pause响应关键路径 | 社区[#1731](https://github.com/TencentCloud/CubeSandbox/pull/1731)（2026-10-08合入）；BoostKit v0.7.1 [!28](https://gitcode.com/boostkit/CubeSandbox/merge_requests/28) |
| Pause连接与日志生命周期 | 保留agent及监控连接跨冻结，配合恢复侧连接重置与重连处理，避免关闭连接与冻结之间的竞态 | 社区[#1925](https://github.com/TencentCloud/CubeSandbox/pull/1925)（2026-10-19合入）；BoostKit v0.7.1 [!29](https://gitcode.com/boostkit/CubeSandbox/merge_requests/29) |
| dirty-log快照路径（可选） | 在支持相应快照机制的版本中，用KVM脏页记录减少符合条件的内存扫描 | BoostKit v0.7.1分支 [!32](https://gitcode.com/boostkit/CubeSandbox/merge_requests/32)；策略`host.memory.dirty_log`默认关闭 |

- **回移限制：** 不建议向v0.5.1孤立回移这组优化。v0.5.1使用不同的生命周期路径，单独叠加不能获得完整的新机制收益，还可能导致Pause性能回退。此前的六项回移组合（core6）含Pause释放、连接/日志生命周期和dirty-log补丁，仅作为历史记录，不再作为推荐方案；其构建及静态校验通过不能证明Pause收益，也不能排除回退。
- **需要这些优化时：** 升级到包含新版Pause/Resume机制及完整修复的版本，而不是向旧版本打补丁。连接优化应以包含恢复尾延迟修复的#1925为依据，不能只取曾被回退的早期#1771实现。
- **dirty-log的边界：** v0.5.1普通Pause仍请求full snapshot，回移dirty-log或打开开关不会将其变成新版增量Pause；新版脏页保存也需满足快照类型和兼容基础内存镜像等前提，对恢复VM的全量请求仍需写出完整内存。
- **版本核对：** 社区主线、BoostKit分支与下游适配补丁分别维护，“主线已合入”不等于任一旧release已包含；具体release需逐项核对其包含的提交。

### 补丁交付与生效核验

性能补丁通过原有构建和安装流程交付，不修改社区安装器行为。

- **记录：** 更换组件前备份原二进制、配置和模板依赖，记录源码commit、补丁集合及产物SHA256；多补丁组合逐项记录，不把组合结果当作单项证明。
- **核对：** 更换后确认实际进程、以及模板恢复时所选的版本化组件副本均为新版本，不能仅凭安装目录或版本文本认定已生效。
- **选取：** BoostKit优化分支按版本机制选取补丁及其后续正确性修复，固定源码提交，不将分支功能视为官方v0.7.1默认行为。

### 验收与回退

- **对照方式：** hvc0和模板settle会改变模板生成过程。先保留旧模板，用相同镜像和资源规格创建新的模板ID；区分“同一模板只换运行时”的对照与“各组重建模板”的组合对照。
- **功能判定：** 使用新版Pause优化后，恢复必须保持Guest状态，日志转发不得重复或永久中断；异步资源释放要确认没有累积内存、FD、TAP或后台清理错误。
- **性能判定：** 同一模板、并发数、请求总数和预热次数下比较成功率、平均时延、P95、P99和吞吐量，任一指标明显回退时先排查生效路径，而不是继续叠加补丁。
- **回退方式：** 带开关的优化恢复原配置；通过进程环境配置的还需重启相应组件。没有开关的补丁换回原组件。之后重新核对实际运行副本SHA256及日志，不只回改YAML。
- **内核改动：** 保留可启动的旧内核和回退启动项，先在测试节点验证；内核替换与用户态补丁分组评估。不得为了复现旧案例破坏当前已验证部署。

## 故障排除

### 常见安装问题

**表 6** CubeSandbox常见安装问题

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
- [cube-bench 使用说明](https://github.com/TencentCloud/CubeSandbox/tree/v0.5.1/examples/cube-bench)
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
- [ARM64 KVM vNMI patchset](https://mailweb.openeuler.org/archives/list/kernel@openeuler.org/thread/ZRW2NMY5DXWIF25JSZRHM7W7XFC3RTQH/)
- [BoostKit ARM64 vNMI兼容补丁](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/%5Bkvm%5Darm64-vgic-v3-Restrict-ICH_AP1Rn_EL2-accesses-to-64-bit-only-with-vNMI.patch)
- [openEuler OLK-6.6 vNMI兼容补丁PR](https://gitcode.com/openeuler/kernel/pull/27059)

## 修订记录

| 文档版本 | 发布日期   | 修改说明         |
| -------- | ---------- | ---------------- |
| 01       | 2026-09-30 | 第一次正式发布。 |
| 02       | 2026-11-10 | 增加性能优化章节，按优化项（hvc0、vsock超时、settle gate、envd探针、Pause关键路径）说明机制、配置和核验，版本仅作为补丁属性标注；增加OLK-6.6内核补丁说明；明确Pause优化依赖新版机制，不建议回移到v0.5.1。 |
| 03       | 2026-11-16 | 按“作用机制→配置与核验→使用边界→来源与适配版本”重写OLK-6.6内核补丁小节，拆分为!1、!2、!3三个补丁；统一表题与表序号；补充合入状态与版本适配的区别说明，避免将补丁适配误读为某版本默认包含。 |
