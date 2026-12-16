# CubeSandbox鲲鹏适配和优化 用户指南

本文档介绍CubeSandbox在鲲鹏950服务器上的适配与优化，涵盖环境要求检查、CubeSandbox安装与核心服务检查、ARM64模板制作与快照验证，以及KVM irqbypass优化补丁和vNMI兼容限制，适用于需要在鲲鹏950服务器上部署和使用CubeSandbox的用户。

## 简介

CubeSandbox是基于RustVMM和KVM的沙箱系统。在鲲鹏服务器上部署时，CubeSandbox使用鲲鹏处理器提供的ARM64虚拟化能力运行MicroVM。

CubeSandbox从v0.5.0开始提供ARM64全栈支持。本文以已在ARM64环境完成验证的CubeSandbox v0.5.1为例，其对应的Python SDK包版本为0.5.0。

除非特别说明，本文后续安装和测试命令均使用该版本组合。

本指南面向鲲鹏950处理器，介绍CubeSandbox的部署、模板制作和基础验证过程，主要包含以下几个步骤。

1. 确认ARM64、KVM、XFS和基础软件版本满足要求。
2. 安装CubeSandbox并检查核心服务。
3. 制作ARM64模板，验证Sandbox和快照功能。
4. 了解KVM irqbypass优化补丁和vNMI兼容限制。

## 环境要求

**表 1** 环境要求

| 项目 | 要求 |
| --- | --- |
| 处理器 | 鲲鹏950处理器 |
| CPU架构 | AArch64 |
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

鲲鹏950处理器使用原生ARM64 KVM，不安装仅面向x86_64的PVM宿主机内核。本文使用已完成ARM64验证的CubeSandbox v0.5.1 ARM64 release安装包，并以root用户执行安装。

### 准备Docker和Docker Compose

本文使用Docker 25.0.3和Docker Compose v2.30.3。若openEuler 24.03 LTS SP3的软件源仅提供Docker 18.09.0和docker-compose 1.22.0，直接安装这两个软件包不能得到本文的已验证版本组合。请参考以下官方说明准备指定版本，再执行后续安装前检查。

1. 安装Docker Engine 25.0.3。

    参考Docker官方[Linux静态二进制安装说明](https://docs.docker.com/engine/install/binaries/#install-daemon-and-client-binaries-on-linux)，选用[Docker 25.0.3 aarch64安装包](https://download.docker.com/linux/static/stable/aarch64/docker-25.0.3.tgz)。按说明解压、安装并启动Docker daemon，随后检查服务端版本和连接状态。

    CubeSandbox的容器服务依赖`docker.service`。使用静态二进制安装时，还需配置与二进制路径匹配的systemd单元，并参考[Docker开机启动配置](https://docs.docker.com/engine/install/linux-postinstall/#configure-docker-to-start-on-boot-with-systemd)启用服务；继续安装CubeSandbox前，确认`systemctl is-active docker.service`输出`active`。

2. 安装Docker Compose v2.30.3插件。

    参考Docker官方[手动安装Compose插件说明](https://docs.docker.com/compose/install/linux/#install-the-plugin-manually)，将示例中的版本指定为`v2.30.3`、架构指定为`aarch64`，使用[Compose v2.30.3 Linux aarch64二进制文件](https://github.com/docker/compose/releases/download/v2.30.3/docker-compose-linux-aarch64)。按说明以`docker-compose`为文件名安装到`/usr/local/lib/docker/cli-plugins/`，并赋予可执行权限，供执行CubeSandbox安装的root用户使用。

    本文使用的命令是`docker compose`。通过`docker-compose --version`查看旧版独立程序的版本，不能代替Compose插件检查。

上述Docker静态二进制安装方式用于本文测试环境。Docker官方不建议将其用于生产环境，因为它不提供自动安全更新；手动安装的Compose插件也需要自行维护更新。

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

2. 校验安装包的SHA256值。

    在[CubeSandbox v0.5.1官方发布信息](https://api.github.com/repos/TencentCloud/CubeSandbox/releases/tags/v0.5.1)的`assets`列表中找到`cube-sandbox-one-click-v0.5.1-arm64.tar.gz`。`digest`字段中`sha256:`后的值即为以下命令使用的期望值。

    ```bash
    echo "78a49aea514532d43975b028fbd489044fadf321842076e4f6184023d1953d70  cube-sandbox-one-click-${CUBE_VERSION}-arm64.tar.gz" | sha256sum -c -
    ```

    仅在校验通过后继续。若SHA256值不一致或校验命令执行失败，立即停止安装，不要解压安装包或执行`install.sh`。

3. 执行解压前的结构检查，并立即查看命令返回值。

    ```bash
    tar -tzf "cube-sandbox-one-click-${CUBE_VERSION}-arm64.tar.gz" >/dev/null
    echo $?
    ```

    返回值为`0`表示结构检查通过。若返回值非`0`，请根据错误信息排查文件问题。重新下载安装包后，须重新校验SHA256值并检查归档结构，两项检查都通过后再解压。`echo $?`必须紧接在`tar`命令之后执行，中间不要插入其他命令；不能仅凭没有错误输出判断检查通过。

4. 解压安装包。

    ```bash
    tar -xzf "cube-sandbox-one-click-${CUBE_VERSION}-arm64.tar.gz"
    ```

5. 进入安装目录并审核安装脚本。

    ```bash
    cd "cube-sandbox-one-click-${CUBE_VERSION}-arm64"
    less install.sh
    ```

6. 执行安装并保存日志。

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

    本文单机部署使用`cube-sandbox-control.target`，同时在本机运行控制面和计算服务。应根据单元类型判断状态，正常状态如下。

    | 单元 | LOAD | ACTIVE | SUB | 说明 |
    | --- | --- | --- | --- | --- |
    | 常驻服务，例如cube-sandbox-cube-api.service、cube-sandbox-cubemaster.service、cube-sandbox-cubelet.service、cube-sandbox-network-agent.service及本机依赖容器服务 | loaded | active | running | 服务进程持续运行 |
    | cube-sandbox-dns.service、cube-sandbox-cube-egress-net.service | loaded | active | exited | 这两个单元为Type=oneshot且配置RemainAfterExit=yes，设置网络规则后退出属于正常状态 |
    | cube-sandbox-control.target | loaded | active | active | 单机部署启用的服务分组；target本身不是常驻进程 |
    | cube-sandbox-compute.target | loaded | inactive | dead | 本文单机部署未启用独立计算节点分组，属于正常状态；不代表本机Cubelet未运行 |

    上表适用于本文默认单机部署。如果安装的是独立计算节点，应按该角色检查`cube-sandbox-compute.target`为`active/active`。本部署角色所需的服务出现`failed`、持续处于`activating`、意外为`inactive`，或单元未加载、缺失时，才应按异常排查并查看对应单元日志。仅看到target为`active`还不能证明其成员服务全部正常，仍需逐项检查服务及执行后续健康检查。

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
    echo $?
    ```

    本部署角色所需的单元应符合上述状态，CubeAPI应监听3000端口；健康检查应输出`[quickcheck] OK`，且紧接着执行的`echo $?`应输出`0`。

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

### KVM irqbypass优化补丁

#### 优化效果

>![](public_sys-resources/icon-note.gif) **说明：** 
>
> **鲲鹏服务器测试结果：** 在鲲鹏服务器单节点、并发数为50、累计启动500个Sandbox的测试中，使用KVM irqbypass XArray优化后，测试记录的Sandbox启动时延从约1100 ms降低至约200ms。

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

### vNMI兼容问题（可选）

CubeSandbox v0.5.1在ARM64 vGIC快照中以32位数据保存和恢复`ICC_AP1Rn_EL1`。目标内核未合入vNMI系列时只使用低32位，不存在该兼容问题。

如果目标内核合入了[ARM64 KVM vNMI patchset](https://mailweb.openeuler.org/archives/list/kernel@openeuler.org/thread/ZRW2NMY5DXWIF25JSZRHM7W7XFC3RTQH/)，并在支持FEAT_NMI的宿主机上向Guest启用vNMI，可能触发兼容问题。

`ICH_AP1Rn_EL2`高32位中的NMI优先级状态可能无法被CubeSandbox完整保存和恢复。

只有确认目标内核包含vNMI系列时，才需要处理该兼容问题。

可以直接考虑合入[BoostKit ARM64 vNMI兼容补丁](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/%5Bkvm%5Darm64-vgic-v3-Restrict-ICH_AP1Rn_EL2-accesses-to-64-bit-only-with-vNMI.patch)。

补丁合入方法可参考openEuler kernel [PR #27059](https://gitcode.com/openeuler/kernel/pull/27059)。

使用CubeSandbox v0.5.1时不得为Guest启用vNMI。合入前应由操作系统或内核维护人员确认目标内核已经包含vNMI系列，并审核补丁适配性。

## 故障排除

### 常见安装问题

**表 2** CubeSandbox常见安装问题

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
| 核心服务未启动 | 本部署角色所需的服务为failed或意外为inactive | 按“检查安装结果”区分常驻服务、oneshot服务和target，再查看安装日志、journalctl及/data/log/Cubelet、/data/log/CubeVmm |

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
- [CubeSandbox v0.5.1 systemd单元定义](https://github.com/TencentCloud/CubeSandbox/tree/v0.5.1/deploy/one-click/systemd)
- [Docker Engine静态二进制安装](https://docs.docker.com/engine/install/binaries/)
- [Docker Compose插件安装](https://docs.docker.com/compose/install/linux/)
- [Docker Compose v2.30.3 Release](https://github.com/docker/compose/releases/tag/v2.30.3)
- [CubeSandbox部署排障](https://github.com/TencentCloud/CubeSandbox/blob/v0.5.1/docs/zh/guide/troubleshooting/deployment.md)
- [CubeSandbox沙箱网段冲突排障](https://github.com/TencentCloud/CubeSandbox/blob/v0.5.1/docs/zh/guide/troubleshooting/local-network-cidr-conflict.md)
- [cube-bench 使用说明](https://github.com/TencentCloud/CubeSandbox/tree/v0.5.1/examples/cube-bench)
- [CubeSandbox v0.5.1 ARM64 vGIC状态实现](https://github.com/TencentCloud/CubeSandbox/blob/v0.5.1/hypervisor/hypervisor/src/kvm/aarch64/gic/icc_regs.rs)
- [Linux v6.17 irqbypass XArray提交](https://git.kernel.org/pub/scm/linux/kernel/git/torvalds/linux.git/commit/?id=8394b32faecd9c63b3c436e78e62519e9548e530)
- [BoostKit Linux 6.6 irqbypass XArray补丁](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/irqbypass/%5Birqbypass%5Dkvm-irqbypass-xarray-v2.patch)
- [openEuler irqbypass XArray合入参考PR](https://gitcode.com/openeuler/kernel/pull/26321)
- [openEuler OLK-6.6 irqbypass XArray适配参考提交](https://gitcode.com/openeuler/kernel/commit/c51917e52d7f267f75adeeeb747ce967adf6989b)
- [ARM64 KVM vNMI patchset](https://mailweb.openeuler.org/archives/list/kernel@openeuler.org/thread/ZRW2NMY5DXWIF25JSZRHM7W7XFC3RTQH/)
- [BoostKit ARM64 vNMI兼容补丁](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/%5Bkvm%5Darm64-vgic-v3-Restrict-ICH_AP1Rn_EL2-accesses-to-64-bit-only-with-vNMI.patch)
- [openEuler OLK-6.6 vNMI兼容补丁PR](https://gitcode.com/openeuler/kernel/pull/27059)

## 修订记录

| 文档版本 | 发布日期   | 修改说明         |
| -------- | ---------- | ---------------- |
| 01       | 2026-12-30 | 第一次正式发布。 |
