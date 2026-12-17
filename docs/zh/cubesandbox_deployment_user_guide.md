# CubeSandbox鲲鹏适配和优化用户指南

本文档介绍CubeSandbox在鲲鹏950处理器上的适配与优化，涵盖环境要求检查、CubeSandbox安装与核心服务检查、ARM64模板制作与快照验证、性能基准测试、宿主机内核与用户态性能优化及vNMI兼容限制，适用于需要在鲲鹏950处理器上部署和使用CubeSandbox的用户。

## 简介

CubeSandbox是基于RustVMM和KVM的沙箱系统。在鲲鹏处理器上部署时，CubeSandbox使用其提供的ARM64虚拟化能力运行MicroVM。

CubeSandbox从v0.5.0开始提供ARM64全栈支持。本文以已在ARM64环境完成验证的CubeSandbox v0.5.1为例，其对应的Python SDK包版本为0.5.0。

除非特别说明，本文后续安装和测试命令均使用该版本组合。[性能优化](#性能优化)章节涉及的宿主机内核补丁和CubeSandbox用户态补丁均为可选优化，不等于官方同名release默认包含的功能。

本指南面向鲲鹏950处理器，介绍CubeSandbox的部署、模板制作、基础验证和性能优化过程，主要包含以下几个步骤。

1. 确认ARM64、KVM、XFS和基础软件版本满足要求。
2. 安装CubeSandbox并检查核心服务。
3. 制作ARM64模板，验证Sandbox和快照功能。
4. 测试启动延迟与并发扩展、基于快照启动Sandbox和Pause/Resume性能，记录性能基线。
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
| 内存 | 不少于8 GiB |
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

   期望输出`xfs`。如果`/data/cubelet`不是独立挂载点（无输出），可检查其所在根分区的文件系统类型：

   ```bash
   findmnt -T /data/cubelet -no FSTYPE || findmnt -no FSTYPE /
   ```

   输出不是`xfs`表示不满足CubeSandbox存储要求。

6. 检查XFS reflink能力。

   ```bash
   xfs_info /data/cubelet | grep 'reflink=1'
   ```

   如果`/data/cubelet`不是独立挂载点，先定位其底层块设备再执行检查：

   ```bash
   xfs_info "$(findmnt -T /data/cubelet -no SOURCE)" | grep 'reflink=1'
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

7. 检查Docker Compose（插件模式使用`docker compose`，独立安装模式使用`docker-compose`）。

    ```bash
    docker compose version --short 2>/dev/null || docker-compose version --short
    ```

    期望输出`2.30.3`（或`v2.30.3`）。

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

4. 检查CubeSandbox默认端口（`80`/`443`为CubeProxy，`3000`为CubeAPI，`3010`为CubeOps，`3306`为MySQL，`6379`为Redis，`9000`/`9001`为MinIO，`12088`为WebUI；此外CubeMaster默认监听`8089`）。

    ```bash
    ss -lntp | grep -E ':(80|443|3000|3010|3306|6379|8089|9000|9001|12088)\b' || true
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

    在[CubeSandbox v0.5.1官方发布信息](https://api.github.com/repos/TencentCloud/CubeSandbox/releases/tags/v0.5.1)的`assets`列表中找到`cube-sandbox-one-click-v0.5.1-arm64.tar.gz`。以下命令中的期望值取自该文件的`digest`字段，已去掉`sha256:`前缀。更改`CUBE_VERSION`时，须同步更新为对应版本ARM64安装包的期望值。

    ```bash
    echo "78a49aea514532d43975b028fbd489044fadf321842076e4f6184023d1953d70  cube-sandbox-one-click-${CUBE_VERSION}-arm64.tar.gz" | sha256sum -c -
    ```

    仅在校验通过后继续。若SHA256值不一致或校验命令执行失败，立即停止安装，不要解压安装包或执行`install.sh`。

3. 执行解压前的结构检查。

    ```bash
    tar -tzf "cube-sandbox-one-click-${CUBE_VERSION}-arm64.tar.gz" >/dev/null && echo 'archive structure checked'
    ```

    仅在输出`archive structure checked`后解压。若检查失败，请重新下载安装包，再次校验SHA256值并检查归档结构。

4. 解压安装包。

    ```bash
    tar -xzf "cube-sandbox-one-click-${CUBE_VERSION}-arm64.tar.gz"
    ```

5. 进入安装目录并审核安装脚本。重点确认：默认安装路径为`/usr/local/services/cubetoolbox`、镜像仓库地址受`MIRROR=cn`控制、默认沙箱网段（`CUBE_SANDBOX_NETWORK_CIDR`）与当前环境无冲突、无非预期的外部下载或高危系统修改。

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

    期望CubeSandbox核心单元的`LOAD`为`loaded`、`ACTIVE`为`active`、`SUB`为`running`。出现`failed`、`inactive`或缺少核心服务时，应查看对应单元日志。

2. 检查CubeAPI监听端口。

    ```bash
    ss -lntp | grep ':3000 '
    ```

    期望CubeAPI监听3000端口。

3. 检查依赖容器。

    ```bash
    docker ps -a --format 'table {{.Names}}\t{{.Status}}\t{{.Image}}'
    ```

    确认单机部署所需的MySQL、Redis、CoreDNS、CubeProxy、WebUI等依赖容器均处于`Up`（运行中）或`healthy`状态；如出现`Exited`容器，需结合`docker logs <容器名>`排查异常原因。

4. 执行一键部署健康检查。

    ```bash
    /usr/local/services/cubetoolbox/scripts/one-click/quickcheck.sh
    ```

    核心服务应为`active`，CubeAPI应监听3000端口，健康检查应通过。

5. 检查失败时，在安装包解压目录（`cube-sandbox-one-click-${CUBE_VERSION}-arm64`）查看安装日志及对应服务日志。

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

3. 在当前Shell中设置API地址和密钥。其中`CUBE_API_URL`供`cubesandbox` Python SDK读取，`E2B_API_URL`与`E2B_API_KEY`供`cube-bench`及E2B兼容接口使用；CubeAPI不在本机时，应将回环地址替换为实际地址。生产环境应将示例密钥替换为实际密钥，且不得将密钥提交到代码仓库。

    ```bash
    export CUBE_API_URL=http://127.0.0.1:3000
    export E2B_API_URL=http://127.0.0.1:3000
    export E2B_API_KEY=e2b_000000
    ```

    环境变量只在当前Shell中有效，新开Shell或重启宿主机后需要重新设置。

## 制作并验证模板

### 创建ARM64模板

按照以下步骤创建ARM64模板。`cubemastercli`默认安装于`/usr/local/services/cubetoolbox/CubeMaster/bin/cubemastercli`，控制节点或单机部署时已软链接至`/usr/local/bin/cubemastercli`，默认连接本机`0.0.0.0:8089`的CubeMaster服务（远端可使用`-a`/`-p`指定地址和端口）。使用自定义镜像时，须支持ARM64并按镜像实际服务端口调整`--expose-port`和`--probe`。

1. 设置ARM64 OCI镜像地址。例如，测试代码解释器模板时可以将`CUBE_TEMPLATE_IMAGE`设置为`cube-sandbox-cn.tencentcloudcr.com/cube-sandbox/sandbox-code:latest`（该地址仅用于演示，不是客户环境必须使用的镜像）。

    ```bash
    export CUBE_TEMPLATE_IMAGE='<your-arm64-oci-image>'
    ```

2. 创建模板。其中`--writable-layer-size`为必填参数，指定模板可写层ext4容量（如`1G`或`20Gi`，大镜像或大文件场景需相应调大）；`49999`为示例镜像的代码执行/Jupyter服务端口（同时作为`--probe` HTTP就绪探测端口），`49983`为Sandbox内`envd`代理端口（供SDK执行命令与文件操作）。

    ```bash
    cubemastercli tpl create-from-image \
      --image "$CUBE_TEMPLATE_IMAGE" \
      --writable-layer-size 1G \
      --expose-port 49999 \
      --expose-port 49983 \
      --probe 49999
    ```

    命令会自动生成并输出`job_id`和`template_id`，记录这两个值供后续步骤使用。

3. 等待冷启动、快照和模板发布完成。

    ```bash
    cubemastercli tpl watch --job-id '<job-id>'
    ```

    `watch`命令的完成信息中也会显示`template_id`。

4. 任务完成后，使用`create-from-image`或`watch`输出的模板ID检查模板状态。

    ```bash
    cubemastercli tpl info --template-id '<create-from-image输出的template-id>'
    ```

    模板状态应为`READY`，并至少存在1个状态为`READY`的副本。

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

模板和快照验证通过后，可以参考CubeSandbox官方[CubeSandbox性能基准测试](https://cubesandbox.com/zh/blog/posts/2026-06-01-cubesandbox-perf-benchmark.html)的方法，补充验证以下3类场景：

- **启动延迟与并发扩展：** 从模板创建Sandbox的时延和吞吐量随并发数的变化。
- **基于快照启动Sandbox：** 从同一快照并发创建Sandbox的整批耗时。
- **Pause/Resume：** 并发暂停和并发恢复Sandbox的耗时。

本章结果同时作为[性能优化](#性能优化)前后对比的基线。

### 测试约束与指标定义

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

2. 确认Go版本为1.25.0或以上后构建cube-bench。本章后续命令均在`CubeSandbox`源码根目录执行。

    ```bash
    go version
    cd CubeSandbox
    make -C examples/cube-bench
    ```

    期望输出`Built: bin/cube-bench`。不要使用从v0.5.1源码构建的cube-bench，否则吞吐量会因计入预热耗时而偏低。

3. 检查测试所需的环境变量。

    ```bash
    env | grep -E '^(CUBE_API_URL|E2B_API_URL|E2B_API_KEY|CUBE_TEMPLATE_ID)='
    ```

    期望4个变量均有输出。缺少时，按[配置SDK环境](#配置sdk环境)设置API地址和密钥，并将`CUBE_TEMPLATE_ID`设置为[创建ARM64模板](#创建arm64模板)中得到的模板ID。新开Shell或重启宿主机后需要重新设置。

4. 确认Cubelet配额满足最高并发档位。Cubelet实际加载的动态配置默认为`/usr/local/services/cubetoolbox/Cubelet/dynamicconf/conf.yaml`，其中`host.quota`各字段含义如下：

    - `mcpu_limit`：整数，单位为毫核（mCPU，如`1000`表示1核），`0`表示按宿主机CPU自动计算节点配额。
    - `mem_limit`：Kubernetes Quantity格式字符串（如`"64Gi"`、`"65536Mi"`），空串`""`表示按宿主机内存自动计算节点配额。
    - `mvm_limit`：整数，表示最大MicroVM数量上限，`0`表示不通过该字段单独限制。
    - `creation_concurrent_num`：非负整数，表示最大创建并发数，`0`表示不单独限制。

    高并发档位因配额不足而创建失败时，合并调整上述配置项，不要覆盖整个配置文件：

    ```yaml
    host:
      quota:
        mcpu_limit: 0
        mem_limit: ""
        mvm_limit: 0
        creation_concurrent_num: 0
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

### 基于快照启动Sandbox

该场景使用`bench_create_concurrency.py`脚本：先从模板创建一个Sandbox并制作快照，执行1次预热恢复后，每轮从该快照并发创建指定数量的Sandbox，统计整批wall耗时和均摊耗时。每轮结束后删除该轮创建的Sandbox，全部轮次结束后删除快照。

按并发数1、10、20、50依次执行，每个档位测量3轮。

```bash
python3 examples/snapshot-rollback-clone/bench_create_concurrency.py -c 1 -n 3
python3 examples/snapshot-rollback-clone/bench_create_concurrency.py -c 10 -n 3 --no-header
python3 examples/snapshot-rollback-clone/bench_create_concurrency.py -c 20 -n 3 --no-header
python3 examples/snapshot-rollback-clone/bench_create_concurrency.py -c 50 -n 3 --no-header
```

其中`-c`为并发数，`-n`为测量轮数。输出列依次为并发数、每轮Sandbox数、轮数、wall的avg、min、p95、max，以及均摊耗时`per_avg`。脚本异常退出时，应执行[测试准备](#测试准备)第5步清理残留Sandbox，并检查快照是否残留。

### Pause/Resume并发耗时

该场景使用`bench_pause_resume_concurrency.py`脚本：每轮先创建指定数量的Sandbox，再并发执行Pause，然后并发执行Resume，分别统计两类操作的wall耗时和均摊耗时，最后删除这些Sandbox。脚本会先执行1轮预热，预热结果不计入统计。

按并发数1、5、10依次执行，每个档位测量5轮。

```bash
python3 examples/snapshot-rollback-clone/bench_pause_resume_concurrency.py -c 1 -n 5
python3 examples/snapshot-rollback-clone/bench_pause_resume_concurrency.py -c 5 -n 5 --no-header
python3 examples/snapshot-rollback-clone/bench_pause_resume_concurrency.py -c 10 -n 5 --no-header
```

输出列依次为并发数、轮数，Pause的avg、min、p95、max和均摊耗时`per_pause`，以及Resume的avg、min、p95、max和均摊耗时`per_resume`。

CubeSandbox v0.5.1的Pause采用全量内存拷贝方式，将Sandbox的全部匿名内存写入持久化存储，耗时与Sandbox内存大小相关；对比不同模板时应同时记录模板的内存规格。

## 性能优化

本章介绍鲲鹏处理器上可选的CubeSandbox性能优化。各优化项都不是部署CubeSandbox的前置条件，实际收益取决于目标版本、并发规模和实际瓶颈。

优化分为以下两类，交付和回退方式不同，应分组评估：

- **宿主机内核优化：** 随宿主机内核构建和安装交付，不能通过只升级CubeSandbox组件获得。
- **CubeSandbox用户态优化：** 随CubeSandbox组件构建和安装交付，部分优化需要重建模板后才能生效。

建议按以下顺序评估：

1. 按[性能基准测试](#性能基准测试)在优化前采集基线数据。
2. 根据瓶颈从[宿主机内核优化](#宿主机内核优化)或[CubeSandbox用户态优化](#cubesandbox用户态优化)中选择优化项，每次只引入一组改动。
3. 如选择CubeSandbox用户态补丁，按[CubeSandbox补丁合入与构建](#cubesandbox补丁合入与构建)合入补丁并构建离线安装包或单组件二进制；随后按[补丁交付与生效核验](#补丁交付与生效核验)完成部署并确认实际运行路径已生效。
4. 使用相同参数按[性能基准测试](#性能基准测试)复测验证收益；如出现异常或性能回退，按[CubeSandbox的卸载与回退](#cubesandbox的卸载与回退)撤回对应改动。

每个优化项依次说明作用机制、配置与核验和使用边界；各优化项的补丁获取与合入状态见索引表，标注某版本适配不代表该版本默认包含该功能，也不代表已完成运行验收。

### 宿主机内核优化

以下补丁均作用于宿主机内核，不改变CubeSandbox API、模板格式或日常操作方式。合入前应由操作系统或内核维护人员核对目标内核基线、硬件能力和已有等效实现。

**表 3** 宿主机内核优化补丁索引

| 补丁 | Linux主线合入状态 | 补丁获取 | 针对的瓶颈 |
| --- | --- | --- | --- |
| [KVM irqbypass XArray优化](#kvm-irqbypass-xarray优化) | 已合入，Linux v6.17起包含 | [BoostKit Linux 6.6 irqbypass XArray补丁](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/irqbypass/%5Birqbypass%5Dkvm-irqbypass-xarray-v2.patch) | 大量Sandbox并发创建或恢复时，irqbypass注册和注销的链表遍历与持锁 |
| [TLBI定向失效](#tlbi定向失效) | 未合入 | [BoostKit cloud-virtual !62：TLBI定向失效补丁](https://gitcode.com/boostkit/cloud-virtual/merge_requests/62) | 宿主机Stage-1与KVM Stage-2映射的TLB失效广播范围 |
| [fork/exec的FD遍历预取](#forkexec的fd遍历预取) | 未合入 | [BoostKit cloud-virtual !63：fork/exec的FD遍历预取补丁](https://gitcode.com/boostkit/cloud-virtual/merge_requests/63) | fork/exec遍历较多FD时的缓存访问 |

未合入Linux主线的两项补丁均位于BoostKit cloud-virtual仓库的`br-26.3.0-dev`分支，可从**表 3**对应链接获取并应用于`OLK-6.6`内核源码（不表示发行版默认包含对应优化）。

> **宿主机内核补丁合入与构建概览：** 在openEuler 24.03 LTS SP3（OLK-6.6）宿主机上合入上述内核补丁时，可按以下通用步骤构建并保留原内核回退启动项：
>
> 1. 获取与当前宿主机版本匹配的`OLK-6.6`内核源码（如从openEuler kernel仓库检出对应分支或基线提交），并将当前内核配置复制到源码根目录：`cp "/boot/config-$(uname -r)" .config`。
> 2. 从**表 3**对应仓库获取目标补丁文件，按编号顺序使用`git am <patch>`或`patch -p1 < <patch>`应用至内核源码。
> 3. 若合入TLBI定向失效补丁，使用`./scripts/config --enable CONFIG_KVM_ARM_DIRECT_TLBI --enable CONFIG_ARM64_TLBI_IPI`开启编译选项，再执行`make olddefconfig`。
> 4. 执行`make -j"$(nproc)" Image modules && make modules_install && make install`安装新内核，确认`/boot/grub2/grub.cfg`（或UEFI路径`/boot/efi/EFI/openEuler/grub.cfg`）同时保留原有内核启动项后再重启进入新内核，并执行`uname -r`确认内核版本。

#### KVM irqbypass XArray优化

KVM irqbypass原实现使用全局链表保存producer和consumer。注册或注销对象时，需要在同一个mutex保护下遍历链表，并根据共享token匹配对象；对象数量增多时，遍历和持锁开销相应增加，大量Sandbox并发创建或恢复时表现为宿主机锁等待。该补丁使用XArray分别保存producer和consumer，并以共享token作为索引，注册时直接查找匹配对象，注销时直接删除对应项，从而减少线性遍历和持锁时间，且不改变现有回调关系和对外接口。该优化已合入Linux v6.17（[Linux v6.17 irqbypass XArray提交](https://git.kernel.org/pub/scm/linux/kernel/git/torvalds/linux.git/commit/?id=8394b32faecd9c63b3c436e78e62519e9548e530)）；尚未包含该优化的Linux 6.6内核可直接合入[BoostKit Linux 6.6 irqbypass XArray补丁](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/irqbypass/%5Birqbypass%5Dkvm-irqbypass-xarray-v2.patch)，合入方法可参考[openEuler irqbypass XArray合入参考PR](https://gitcode.com/openeuler/kernel/pull/26321)。

> **鲲鹏处理器测试结果：** 在鲲鹏处理器单节点、并发数为50、累计启动500个Sandbox的测试中，使用该优化后，测试记录的Sandbox启动时延从约1.1 s降低至约200 ms，降幅约82%。该结果仅作为同参数测试的参考，不代表所有环境都能获得固定收益。

- **配置与核验：** 不新增配置项，合入后随内核生效。核验时确认当前运行内核已包含该优化（Linux v6.17及以上已默认包含；openEuler/OLK-6.6可核对内核版本、源码提交或内核包变更日志），再按[启动延迟与并发扩展](#启动延迟与并发扩展)中并发数50、请求总数500的档位对比优化前后数据：

    ```bash
    # 1. 确认当前运行内核版本，并在构建源码目录或内核包日志中核对 irqbypass 补丁已合入
    uname -r
    rpm -q --changelog "kernel-$(uname -r)" 2>/dev/null | grep -i irqbypass | head -n 5 || true
    # 若为源码自编译内核，在内核源码目录执行：
    # git log --grep='irqbypass' --oneline -n 5

    # 2. 使用与上述测试结果一致的档位（并发 50、请求 500）对比优化前后启动时延
    ./examples/cube-bench/bin/cube-bench \
      --api-url "$E2B_API_URL" \
      --api-key "$E2B_API_KEY" \
      --template "$CUBE_TEMPLATE_ID" \
      --concurrency 50 --total 500 --warmup 3 --mode create-only --no-tui
    ```

- **使用边界：** 实际收益取决于并发规模以及CPU、存储、网络和调度等瓶颈。低并发场景或irqbypass不是主要热点时，性能可能没有明显变化。

#### TLBI定向失效

大量小规格Sandbox运行在多核宿主机上时，宿主机进程的用户ASID失效和KVM Stage-2失效都以TLBI广播到全部CPU，正在运行Guest的CPU也要承担这部分开销。该优化未合入Linux主线，由两部分共6个补丁组成（位于[BoostKit cloud-virtual !62：TLBI定向失效补丁](https://gitcode.com/boostkit/cloud-virtual/merge_requests/62)的`kernel/kernel-6.6.0/sandbox_opt/`目录，需按编号顺序应用），分别缩小这两类失效的范围：

- **KVM Stage-2定向失效（patch 0001至0005）：** 将远程TLB刷新，以及Stage-2页表break-before-make、解除映射和延后范围刷新，改为向该VM的vCPU发送KVM_REQ_TLB_FLUSH请求，由各vCPU在重新进入Guest前执行本地失效；同时按pCPU跟踪vCPU迁移，避免迁移后残留旧表项。
- **宿主机Stage-1定向失效（patch 0006）：** 始终跟踪`mm_cpumask()`，开启后将用户ASID的range、page和mm失效改为向使用过该mm的CPU发送IPI，在目标CPU上执行本地TLBI。

**配置与核验**

两部分都需要同时开启编译选项和运行时开关，默认均为关闭，编入内核不等于已启用。两者只适用于VHE宿主机内核，不能用于Guest内核。

> **注意：**
>
> - 启用`CONFIG_KVM_ARM_DIRECT_TLBI`会改变KVM内部结构，不属于稳定kABI构建，合入前应由内核维护人员确认与发行版及第三方模块的兼容性。
> - `arm64_tlbi_ipi.flags`中的`0x80`是故意破坏正常失效行为的负向测试位，**不得用于部署配置**；也不建议将未知模式位或不设目标数上限（`max_targets=0`）作为通用调优设置。

```text
CONFIG_KVM_ARM_DIRECT_TLBI=y
CONFIG_ARM64_TLBI_IPI=y
```

确认运行中的宿主机内核已启用上述编译选项：

```bash
grep -E 'CONFIG_(KVM_ARM_DIRECT_TLBI|ARM64_TLBI_IPI)=' "/boot/config-$(uname -r)" 2>/dev/null || zgrep -E 'CONFIG_(KVM_ARM_DIRECT_TLBI|ARM64_TLBI_IPI)=' /proc/config.gz
```

各项运行时参数及推荐设置如下，可通过sysfs动态调整，也可通过内核启动参数持久化设置（推荐配置：`kvm.direct_tlbi=1 arm64_tlbi_ipi.flags=31`）。

**表 4** TLBI定向失效运行时参数

| 参数 | 默认值 | 推荐值 | 含义 |
| --- | --- | --- | --- |
| kvm.direct_tlbi | `N` | `1` | KVM Stage-2定向失效开关。写入`1`（等效`Y`）开启，可通过`/sys/module/kvm/parameters/direct_tlbi`在运行时切换，切换后作用于已有VM的后续失效；非VHE宿主机上开启会失败 |
| arm64_tlbi_ipi.flags | `0` | `31` | 宿主机IPI定向失效模式位掩码（默认`0`表示关闭）。正常模式位为`0x1` range、`0x2` page、`0x4` switch、`0x8` mm、`0x10` lazy；推荐值`31`（即十六进制`0x1f`）表示同时启用上述5项正常模式位，也可使用等效启动参数`disable_tlbflush_is=range,page,switch,mm,lazy` |
| arm64_tlbi_ipi.max_targets | `16` | `16` | 宿主机目标CPU数超过上限时回退广播；建议保持默认值`16`，`0`表示不设上限 |
| arm64_tlbi_ipi.stats | `N` | 按需开启 | 宿主机路径统计开关；核验阶段可写入`1`（等效`Y`）开启，开启后可从`arm64_tlbi_ipi.report`读取请求数、目标CPU数和各类回退次数 |

通过sysfs按推荐参数开启运行时开关并核验实际生效状态与宿主机IPI计数（非VHE宿主机写入`direct_tlbi`会失败，并在`dmesg`输出`direct_tlbi requires VHE`）：

```bash
# 按推荐参数开启：direct_tlbi=1，flags=31（即 0x1f）
echo 1 > /sys/module/kvm/parameters/direct_tlbi
echo 31 > /sys/module/arm64_tlbi_ipi/parameters/flags
# 核验阶段按需开启统计开关
echo 1 > /sys/module/arm64_tlbi_ipi/parameters/stats

cat /sys/module/kvm/parameters/direct_tlbi
cat /sys/module/arm64_tlbi_ipi/parameters/flags
cat /sys/module/arm64_tlbi_ipi/parameters/report
```

期望`direct_tlbi`读回为`Y`、`flags`读回为`31`（对应十六进制`0x1f`）。如需重启后持续生效，通过`grubby`将启动参数持久化写入宿主机内核引导项：

```bash
grubby --update-kernel=DEFAULT --args="kvm.direct_tlbi=1 arm64_tlbi_ipi.flags=31"
grubby --info=DEFAULT | grep '^args='
```

重启宿主机后，核对内核启动参数与对应sysfs节点内容一致，以确认TLBI参数已使能成功：

```bash
cat /proc/cmdline
cat /sys/module/arm64_tlbi_ipi/parameters/flags
cat /sys/module/kvm/parameters/direct_tlbi
```

期望`/proc/cmdline`中包含`kvm.direct_tlbi=1`和`arm64_tlbi_ipi.flags=31`，且`flags`读回为`31`、`direct_tlbi`读回为`Y`（与`cmdline`中设置一致）。

宿主机路径开启后，可同时开启`arm64_tlbi_ipi.stats`，在测试负载下检查`/sys/module/arm64_tlbi_ipi/parameters/report`中的`targets`和`fallback`等计数是否增长，以确认实际走了IPI路径。KVM路径没有统计计数，只能确认参数值，并通过[性能基准测试](#性能基准测试)对比评估。

**使用边界**

- KVM路径在nVHE、Realm和pKVM VM，以及调用方无法等待的场景保持广播。VM一旦挂载直通（VFIO）设备，在其生命周期内固定使用广播，避免与SMMU共享Stage-2时设备DMA访问已释放的页面。持有自旋锁的调用方（TLBID、HiSilicon DVMBM）也保持广播。
- 宿主机路径在目标CPU数超过上限、关中断或内核地址空间的失效时回退广播，开启后不保证所有失效都走IPI路径。支持FEAT_TLBID的系统直接使用原有TLBIP路径，宿主机路径不生效。
- 关闭运行时开关仅停止定向失效，`mm_cpumask()`跟踪等内核编译期改动仍会保留。

#### fork/exec的FD遍历预取

该补丁在`dup_fd()`和`do_close_on_exec()`遍历FD时，提前4个描述符预取`struct file`引用计数所在缓存行，使取数与当前处理重叠，并保留原有RCU指针访问方式，针对持有较多FD的进程fork/exec路径。补丁获取见[BoostKit cloud-virtual !63：fork/exec的FD遍历预取补丁](https://gitcode.com/boostkit/cloud-virtual/merge_requests/63)。

> **测试结果：** 在CubeSandbox高密度Sandbox启动测试（如并发50、请求500，并发100、请求800）中，该补丁有10%以上的优化效果。该结果仅作为同类测试的参考，不代表所有环境都能获得固定收益。

- **配置与核验：** 无新增Cubelet配置，也无独立运行开关，合入后随相应内核路径执行。核验时确认当前运行内核为合入该补丁后的构建版本，并在高并发启动场景下对比优化前后启动时延：

    ```bash
    # 1. 确认运行中的内核版本为已合入补丁的新内核（自编译内核可在源码目录核对 fs/file.c 提交）
    uname -r
    # 在内核源码目录执行：git log -n 5 --oneline fs/file.c

    # 2. 在高并发档位下对比优化前后启动时延
    ./examples/cube-bench/bin/cube-bench \
      --api-url "$E2B_API_URL" \
      --api-key "$E2B_API_KEY" \
      --template "$CUBE_TEMPLATE_ID" \
      --concurrency 50 --total 500 --warmup 3 --mode create-only --no-tui
    ```

- **使用边界：** 该优化针对内核FD对象的CPU缓存访问，**不是模板内存文件的预读或预写入**，也不会预先扩大Cubelet的FD表；未发生大量FD遍历时，不应预期固定收益。

### CubeSandbox用户态优化

以下优化随CubeSandbox组件交付，统一以[BoostKit/CubeSandbox](https://gitcode.com/boostkit/CubeSandbox)的`v0.7.1`分支为载体。该分支基于社区v0.7.1 release（`31d911e`），在其上合入面向鲲鹏的优化补丁；分支中的功能不等于社区官方v0.7.1 release的默认行为。表中“已合入”只表示已进入对应分支，不代表已完成运行验收；实际合入状态以仓库最新记录为准。

**表 5** 用户态优化项索引

| 优化项 | 针对的瓶颈 | BoostKit v0.7.1分支 | 社区上游 |
| --- | --- | --- | --- |
| [控制台输出路径（hvc0）](#控制台输出路径hvc0) | 普通控制台输出持续触发UART模拟开销 | 已合入，[!21](https://gitcode.com/boostkit/CubeSandbox/merge_requests/21) | 已合入`master`，[社区PR #1992：ARM64使用virtio-console](https://github.com/TencentCloud/CubeSandbox/pull/1992) |
| [队列通知缺失补偿（vsock超时）](#队列通知缺失补偿vsock超时) | 队列通知丢失后只能等下一次kick | 待合入，[!14](https://gitcode.com/boostkit/CubeSandbox/merge_requests/14) | 未合入 |
| [跳过Firecracker MMDS探测（envd的-isnotfc选项）](#跳过firecracker-mmds探测envd的-isnotfc选项) | 私有化环境中`envd`访问不存在的MMDS导致`/init`超时延迟 | 已随v0.7.1基线包含 | 已合入，[社区PR #1232：envd默认追加-isnotfc跳过MMDS探测](https://github.com/TencentCloud/CubeSandbox/pull/1232)（自v0.7.0起默认包含） |

本指南的被测环境为v0.5.1，使用上述用户态优化时需注意版本适配边界：

- `envd -isnotfc`为`envd`原生参数，可在v0.5.1模板镜像中通过入口脚本直接追加（基于`cube-entrypoint.sh`的基础镜像也可通过`ENVD_EXTRA_ARGS`透传）启用。
- `hvc0`与`vsock`超时补偿在v0.5.1源码中对应相同的文件路径（`CubeShim/shim/src/hypervisor/config.rs`与`hypervisor/virtio-devices/src/vsock/device.rs`），向v0.5.1移植时需手工核对上下文差异并重新编译`CubeShim`后验证。
- 若直接切换为BoostKit v0.7.1分支整包构建部署，需同步适配v0.7.1变更（如网络运行时已并入`Cubelet`、无独立`network-agent`服务，需升级配套Python SDK并按[创建ARM64模板](#创建arm64模板)重建模板，不建议与v0.5.1历史模板混用）。BoostKit v0.7.1分支中其他尚未合入或仍处于开发中的特性不在本指南范围内。

#### 控制台输出路径（hvc0）

CubeSandbox默认用UART模拟承载Guest控制台，普通控制台输出会持续触发UART模拟开销，影响冷启动和模板制作路径。hvc0补丁（已合入BoostKit v0.7.1分支[!21](https://gitcode.com/boostkit/CubeSandbox/merge_requests/21)及社区主线[社区PR #1992：ARM64使用virtio-console](https://github.com/TencentCloud/CubeSandbox/pull/1992)）把控制台切换到virtio-console，内核参数默认使用`console=hvc0`，以减少这部分开销。

- **配置与核验：** Guest镜像需支持virtio-console。更新Shim并按[创建ARM64模板](#创建arm64模板)重建模板启动新Sandbox后，在计算节点通过`cubecli exec`（或`cube-runtime login <sandbox-id>`）回读Guest内核命令行，确认控制台已切换为`hvc0`，再对比相同模板、相同并发下的启动时延：

    ```bash
    cubecli cubebox ls
    cubecli exec <sandbox-id> -- cat /proc/cmdline
    ```

    期望输出中包含`console=hvc0`（未合入该补丁前为`console=ttyAMA0,115200`）。

- **使用边界：** 只影响新的冷启动和重建的模板，恢复已有模板不会自动更换控制台。

#### 队列通知缺失补偿（vsock超时）

VMM的TX/RX队列依赖对端kick推进，通知一旦丢失，原实现只能等下一次kick，表现为偶发长尾时延。超时补偿（对应BoostKit v0.7.1分支[!14](https://gitcode.com/boostkit/CubeSandbox/merge_requests/14)）在固定超时后主动重新处理TX/RX队列，把无限等待变为有界延迟；移植时需包含该补丁的后续正确性修复，不应只取早期提交。

- **配置方式：** 固定20 ms epoll超时，无运行开关，合入补丁并重新编译替换`CubeShim`后即生效。
- **使用边界：** 20 ms不是启动时延承诺；开启后增加周期性唤醒，空闲场景也要计入这部分开销。低并发且队列通知稳定时，收益通常不明显。

#### 跳过Firecracker MMDS探测（envd的-isnotfc选项）

CubeSandbox基于RustVMM与KVM实现`cube-hypervisor`，并不使用Firecracker，但模板镜像内的`envd`（源自`e2b-dev/infra`）默认按Firecracker模式运行，在初始化（`/init`）阶段会尝试向Firecracker MMDS地址`169.254.169.254`查询元数据并启用对应的HTTP日志上报逻辑。在私有化部署或openEuler等非公有云裸金属节点上，Guest访问`169.254.169.254`往往不会立即返回拒绝连接，而是进入数秒至约10 s的超时等待，导致`envd`的`/init`耗时显著增加，甚至超出Cubelet的初始化超时预算，引发带环境变量创建Sandbox失败。

启动`envd`时传入`-isnotfc`选项，可显式声明运行环境非Firecracker，跳过对`169.254.169.254`的MMDS探测和相关初始化等待，消除该无效网络超时开销。

- **配置与核验：** 按模板镜像的构建方式选择以下任一配置方法，配置后须重新构建镜像并重建模板：
    - **使用CubeSandbox基础镜像（`docker/cube-entrypoint.sh`）：** CubeSandbox基础镜像的`docker/cube-entrypoint.sh`支持读取`ENVD_EXTRA_ARGS`并透传给`envd`。v0.7.0及以上版本已包含[社区PR #1232：envd默认追加-isnotfc跳过MMDS探测](https://github.com/TencentCloud/CubeSandbox/pull/1232)，未包含`-isnotfc`时会自动追加；v0.5.1基础镜像不会自动追加，可在合入该PR后重建基础镜像，或在保留`cube-entrypoint.sh`作为容器入口的Dockerfile中显式设置环境变量：

      ```dockerfile
      ENV ENVD_EXTRA_ARGS="-isnotfc"
      ```

      若镜像自定义或覆写了`ENTRYPOINT`而不再经过`cube-entrypoint.sh`，上述环境变量不会生效，须改用下方自定义启动脚本方式。

    - **自定义启动脚本或直接启动`envd`：** 在启动命令或`ENTRYPOINT`中显式追加`-isnotfc`参数：

      ```bash
      /usr/bin/envd -port 49983 -isnotfc >/var/log/envd.log 2>&1 &
      ```

      直接以`envd`作为容器入口时，在Dockerfile中使用：

      ```dockerfile
      ENTRYPOINT ["/usr/bin/envd", "-isnotfc"]
      ```

    - **生效核验：** 重建镜像并按[创建ARM64模板](#创建arm64模板)生成新模板、启动目标Sandbox后，在该Sandbox所在的计算节点通过`cubecli exec`进入沙箱容器执行命令，核验`-isnotfc`已生效：

      ```bash
      # 1. 查看本机运行中的 Sandbox ID（多节点部署先在控制节点执行 cubemastercli info --sandboxid <sandbox-id> 定位节点）
      cubecli cubebox ls

      # 2. 单次非交互执行命令（使用 -- 分隔容器内命令参数）
      cubecli exec <sandbox-id> -- sh -c "ps -ef | grep '[e]nvd'; tail -n 20 /var/log/envd.log 2>/dev/null || true"

      # 3. 或交互式进入沙箱容器 Shell
      cubecli exec -it <sandbox-id> bash
      ```

      交互式进入沙箱容器后，可执行以下命令逐项确认：

      ```bash
      # 确认 envd 启动命令行包含 -isnotfc
      ps -ef | grep '[e]nvd'

      # 查看 envd 运行日志（默认路径 /var/log/envd.log，确认无访问 169.254.169.254 的超时报错）
      tail -n 30 /var/log/envd.log

      # 可选对照：确认私有化节点 Guest 访问 169.254.169.254 本身仍会超时，证明是由 -isnotfc 跳过探测而非外部网络变化
      curl -v -m 3 http://169.254.169.254/ || true
      ```

      期望`ps -ef`输出中`envd`命令行包含`-isnotfc`，在私有化/openEuler节点上带`env_vars`创建Sandbox不再出现约10 s的MMDS探测等待或`/init`超时失败。

      > **说明：** `cubecli exec`进入的是沙箱容器/rootfs视角，适合排查`envd`进程、日志与容器内环境变量；如需从底层MicroVM视角检查Guest内核参数（如核验`hvc0`时的`/proc/cmdline`）或Guest网络接口，可在该计算节点执行`cube-runtime login <sandbox-id>`登录Guest debug console。
- **使用边界：** 该优化作用于模板镜像内的`envd`启动参数（`-isnotfc`为`envd`原生支持的选项，社区自v0.7.0起在入口脚本中默认启用，v0.5.1模板镜像可按上述方式直接配置），只对更新镜像并重建后的模板生效，仅升级宿主机CubeSandbox组件不会修改已有模板。`-isnotfc`仅跳过Firecracker MMDS探测，不改变宿主机或Guest网络路由，也不能解决非MMDS原因引起的其他`/init`超时。

### CubeSandbox补丁合入与构建

合入CubeSandbox用户态补丁后，统一通过仓库自带的`builder`容器镜像（`cube-sandbox-builder:ubuntu2004`）完成编译，以确保Go、Rust、protobuf、libseccomp与eBPF工具链版本与社区一致。本节前两小节为共同前置步骤，完成后按部署诉求从「方式一」与「方式二」中二选一执行。

> **前提与备份提示：**
>
> - CubeSandbox构建工具链按构建机架构**原生编译**，不做跨架构交叉编译，请在与目标节点一致的ARM64（`aarch64`）构建机上执行（建议8核以上CPU、16 GiB以上内存，并预留充足磁盘空间），提前确认Docker与`make`可用。
> - 替换或重装组件前，应先备份目标节点原有二进制、配置和模板依赖，并记录源码commit、补丁集合、`builder`镜像digest及产物SHA256，便于核验与回退。

#### 获取源码并合入补丁

1. 获取目标版本的CubeSandbox源码。如需直接基于BoostKit优化分支构建，克隆[BoostKit/CubeSandbox](https://gitcode.com/boostkit/CubeSandbox)的`v0.7.1`分支；如需在社区指定版本（如`v0.5.1`或`v0.7.1`）上按需合入单个补丁，克隆社区仓库对应标签（GitHub不可达时可使用[CubeSandbox官方CNB镜像](https://cnb.cool/CubeSandbox/CubeSandbox)对应的Git地址）：

    ```bash
    # 方式A：获取社区指定版本源码（以 v0.5.1 为例；如需 v0.7.1 将标签替换为 v0.7.1）
    git clone --branch v0.5.1 https://github.com/TencentCloud/CubeSandbox.git CubeSandbox
    cd CubeSandbox
    git checkout -b local-opt-v0.5.1

    # 方式B：直接获取 BoostKit v0.7.1 优化分支
    # git clone --branch v0.7.1 https://gitcode.com/boostkit/CubeSandbox.git CubeSandbox
    # cd CubeSandbox
    ```

2. 合入所需的用户态补丁。根据补丁交付形式选择`git am`/`git apply`或`git cherry-pick`：

    ```bash
    # 情况 1：应用导出的标准 patch 文件（保留提交记录）
    git am /path/to/0001-perf-patch.patch

    # 或仅应用补丁到工作区（适用于非 mailbox 格式的 diff 文件）
    # git apply --check /path/to/patch.diff && git apply /path/to/patch.diff

    # 情况 2：从已添加的 BoostKit 或社区远端按提交 cherry-pick
    # git remote add boostkit https://gitcode.com/boostkit/CubeSandbox.git
    # git fetch boostkit v0.7.1
    # git cherry-pick <commit-sha>
    ```

    若跨版本移植（例如向`v0.5.1`合入源自`v0.7.1`的补丁）出现冲突，需按目标版本代码结构手工解决冲突后再执行`git am --continue`或`git cherry-pick --continue`，并通过`git status`与`git log -n 5 --oneline`确认工作区与合入提交准确无误。

    > **说明：** 如果仅调整了模板镜像层的`envd -isnotfc`配置（如修改`docker/cube-entrypoint.sh`），属于模板镜像构建内容，无需重新编译宿主机组件，重新构建基础镜像并重建模板即可生效。

#### 准备统一builder镜像

在源码根目录准备`cube-sandbox-builder:ubuntu2004`镜像，推荐直接从社区镜像仓库拉取预构建ARM64镜像，避免在构建机上从头编译工具链与底层依赖：

1. 获取`builder`镜像（以下方式二选一）：

    - **方式A（推荐，直接拉取社区预构建ARM64镜像）：** 从社区GHCR拉取ARM64预构建镜像，记录镜像digest以供审计与复现，并标记为`Makefile`默认使用的镜像名`cube-sandbox-builder:ubuntu2004`（也可不重打标签，在后续构建命令中通过`BUILDER_IMAGE=...`显式指定）：

      ```bash
      docker pull ghcr.io/tencentcloud/cubesandbox-builder:ubuntu2004-arm64
      # 记录拉取镜像的不可变 digest（生产或高安全审计环境建议直接按 @sha256:<digest> 固定拉取）
      docker inspect --format '{{index .RepoDigests 0}}' ghcr.io/tencentcloud/cubesandbox-builder:ubuntu2004-arm64
      docker tag ghcr.io/tencentcloud/cubesandbox-builder:ubuntu2004-arm64 cube-sandbox-builder:ubuntu2004
      docker images cube-sandbox-builder:ubuntu2004
      ```

      > **说明：** `ubuntu2004-arm64`为可变标签，在生产或对构建链完整性有严格审计要求的环境中，建议核对来源后按不可变digest（`docker pull ghcr.io/tencentcloud/cubesandbox-builder@sha256:<digest>`）拉取，或采用方式B基于已审核源码在本地构建。此外，如果预构建镜像与当前源码版本的`CubeS3lvol`依赖标签不一致，v0.7.1及以上版本的`make`目标可能会触发自动重建，此时可按方式B本地构建与当前源码严格匹配的镜像。

    - **方式B（备选，本地构建）：** 当构建机无法访问GHCR或需要按当前源码的`docker/Dockerfile.builder`自行构建时，在源码根目录执行`make builder-image`：

      ```bash
      # CubeSandbox v0.7.1 及以上版本在国内网络建议附加 MIRROR=cn 切换 APT/LLVM/Rustup 国内源
      MIRROR=cn make builder-image

      # CubeSandbox v0.5.1 默认已在 Dockerfile.builder 中配置国内源，直接执行：
      # make builder-image
      ```

      构建完成后，执行`docker images cube-sandbox-builder:ubuntu2004`确认镜像已就绪。若后续更新了工具链或`CubeS3lvol`依赖，可设置`BUILDER_FORCE_REBUILD=1 make builder-image`强制重建。

2. 配置依赖缓存与私有网络代理（可选）：`Makefile`默认将宿主机`$HOME/.cache/cube-sandbox-builder`挂载到容器内`/home/builder`，用于持久化Go module与Cargo缓存，二次构建无需重复下载依赖。处于内网或需自定义Go/Rust镜像源时，先在宿主机进入builder容器：

    ```bash
    make builder-shell
    ```

    进入容器后按需配置`GOPROXY`或`~/.cargo/config.toml`并退出：

    ```bash
    go env -w GOPROXY=https://goproxy.cn,direct
    exit
    ```

#### 方式一：构建one-click离线安装包

需要全新部署、全量升级，或将合入补丁后的完整产物拷贝至无编译环境的ARM64节点安装时，使用`deploy/one-click/build-release-bundle-builder.sh`构建`one-click`离线安装包。除Docker与`make`外，构建机还需安装`tar`、`python3`、`truncate`、`ldd`和支持`-d`参数的`mkfs.ext4`。

1. 准备ARM64 Guest内核文件`vmlinux`，并放入`deploy/one-click/assets/kernel-artifacts/vmlinux`（未提供该文件时打包会立即失败；也可通过环境变量`ONE_CLICK_CUBE_KERNEL_VMLINUX=/abs/path/to/vmlinux`覆盖路径）。可任选以下一种来源：

    ```bash
    mkdir -p deploy/one-click/assets/kernel-artifacts

    # 来源 1：从已安装同架构 CubeSandbox 的节点直接复用
    cp /usr/local/services/cubetoolbox/cube-kernel-scf/vmlinux \
      deploy/one-click/assets/kernel-artifacts/vmlinux

    # 来源 2：从社区 kernel-release-* 下载预编译 ARM64 Guest 内核（具体 tag 见仓库 deploy/release-assets.yaml）
    # curl -fL -o deploy/one-click/assets/kernel-artifacts/vmlinux \
    #   "https://cnb.cool/CubeSandbox/CubeSandbox/-/releases/download/<kernel-release-tag>/vmlinux-arm64"

    # 来源 3：使用 builder 镜像从内核源码编译（产物位于 _output/kernel/aarch64/vmlinux）
    # make guest-kernel KERNEL_SRC=/path/to/linux
    # cp _output/kernel/aarch64/vmlinux deploy/one-click/assets/kernel-artifacts/vmlinux
    ```

2. 按需复制并编辑构建环境文件（无需覆盖默认配置时可跳过）：

    ```bash
    # CubeSandbox v0.7.1 及以上版本使用 build.env
    cp deploy/one-click/build.env.example deploy/one-click/build.env

    # CubeSandbox v0.5.1 使用 .env
    # cp deploy/one-click/env.example deploy/one-click/.env
    ```

    常见可选参数如下：

    - `BUILDER_IMAGE`：自定义builder镜像名称。
    - `ONE_CLICK_CUBE_KERNEL_VMLINUX`：自定义`vmlinux`文件路径。
    - `ONE_CLICK_DIST_VERSION`：自定义发布包版本后缀。
    - `ONE_CLICK_GUEST_IMAGE_TAR`（v0.7.1及以上版本支持）：复用预构建Guest镜像以跳过本地Docker与mkfs重建。
    - `ONE_CLICK_BUILD_JOBS`（v0.7.1及以上版本支持）：限制并发编译任务数，防止低内存构建机OOM。

3. 在源码根目录执行一键构建脚本：

    ```bash
    ./deploy/one-click/build-release-bundle-builder.sh
    ```

    该脚本会依次执行以下动作：

    - 检查本地是否存在`cube-sandbox-builder:ubuntu2004`，不存在时自动调用`make builder-image`构建。
    - 在builder容器内编译全部核心组件，并将产物写入`deploy/one-click/.work/prebuilt/`。
    - 返回宿主机调用`deploy/one-click/build-release-bundle.sh`，将预编译二进制、Guest镜像（`cube-guest-image-cpu.img`）、Guest内核（`cube-kernel-scf.zip`）、WebUI静态资源、内置`mkcert`、`systemd`单元文件及安装脚本组装为最终发布包。

4. 校验并记录生成的离线安装包：

    ```bash
    ls -lh deploy/one-click/dist/cube-sandbox-one-click-*.tar.gz
    tar -tzf deploy/one-click/dist/cube-sandbox-one-click-*.tar.gz >/dev/null
    sha256sum deploy/one-click/dist/cube-sandbox-one-click-*.tar.gz
    ```

5. 将`deploy/one-click/dist/cube-sandbox-one-click-<version>.tar.gz`拷贝至目标ARM64节点并执行安装：

    ```bash
    tar -xzf cube-sandbox-one-click-<version>.tar.gz
    cd cube-sandbox-one-click-<version>
    cp env.example .env
    # 按需编辑 .env（例如配置 CUBE_SANDBOX_NETWORK_CIDR 或 CUBE_SANDBOX_NODE_IP）
    MIRROR=cn ./install.sh
    ```

    计算节点部署时将最后一条命令替换为`MIRROR=cn ./install-compute.sh`。

    > **离线部署补充说明：** 该安装包已内置全部CubeSandbox自研二进制、Guest镜像、内核及`mkcert`，目标机无需编译环境；如果目标机完全无法访问外部容器镜像仓库，还需提前通过`docker save`/`docker load`或私有镜像仓库导入MySQL、Redis、CoreDNS、CubeProxy、WebUI、CubeEgress等依赖容器镜像，并在`.env`中覆盖对应镜像地址。

#### 方式二：直接编译系统组件

目标节点已完成one-click部署、仅合入特定组件补丁（如仅修改`CubeShim`/`hypervisor`或`Cubelet`）时，可直接通过根目录`Makefile`目标在builder容器内单独编译对应组件，产物统一输出到`_output/bin/`目录。

**表 6** CubeSandbox用户态组件编译目标与安装路径对照

| Make目标 | 产出二进制（位于`_output/bin/`） | 默认安装路径（位于`/usr/local/services/cubetoolbox/`） | 典型适用补丁与说明 |
| --- | --- | --- | --- |
| `make shim` | `containerd-shim-cube-rs`、`cube-runtime` | `cube-shim/bin/`（`/usr/local/bin/`下保留软链接） | 同时编译`CubeShim`与`hypervisor`，适用于`hvc0`控制台、vsock超时补偿等补丁 |
| `make cubelet` | `cubelet`、`cubecli` | `Cubelet/bin/` | 内部自动构建`cubecow-sdk`并生成proto/eBPF代码，适用于Cubelet侧补丁 |
| `make cubemaster` | `cubemaster`、`cubemastercli` | `CubeMaster/bin/` | 适用于CubeMaster调度与模板编排改动 |
| `make cubeapi` | `cube-api` | `CubeAPI/bin/` | 适用于CubeAPI接口与服务层改动 |
| `make network-agent` | `network-agent` | `network-agent/bin/` | 仅适用于v0.5.1等独立部署版本；v0.7.1起网络运行时已内置于`cubelet`，无此独立目标 |
| `make all` / `make manual-release` | 全部核心组件；`manual-release`额外生成`_output/release/cube-manual-update-*.tar.gz`与`deploy-manual.sh` | 对应各组件默认安装路径（`manual-release`不含`cube-shim/bin/`） | `manual-release`仅打包控制面/数据面Go核心二进制，不含`containerd-shim-cube-rs`与`cube-runtime` |

以合入`hvc0`或`vsock`超时补丁后仅编译并替换`CubeShim`/`hypervisor`为例：

1. 在构建机的CubeSandbox源码根目录编译目标组件：

    ```bash
    # 编译 CubeShim 与 hypervisor（产出 _output/bin/containerd-shim-cube-rs 和 cube-runtime）
    make shim

    # 如同时修改了 Cubelet，可继续执行：
    # make cubelet
    ```

    如需在builder容器内调试单个crate或Go子包，也可通过`make builder-shell`进入容器手动执行`cargo build --release --locked`或`go build`。

2. 若构建机与目标节点分离，先将`_output/bin/`下的编译产物拷贝至目标节点并将下方`BIN_SRC_DIR`设为产物所在目录（若在目标节点本机编译，于CubeSandbox源码根目录执行时保持`BIN_SRC_DIR="_output/bin"`即可）；随后在目标节点备份原有二进制并使用`install`原子替换（避免直接`cp`覆盖运行中的可执行文件触发`Text file busy`）：

    ```bash
    # 1. 指定新二进制所在目录（同机编译默认 _output/bin；跨机拷贝时改为实际存放目录）
    BIN_SRC_DIR="_output/bin"

    # 2. 备份当前二进制
    BACKUP_DIR="/usr/local/services/cubetoolbox/.backup/custom-$(date +%Y%m%d-%H%M%S)"
    mkdir -p "$BACKUP_DIR"
    cp -a /usr/local/services/cubetoolbox/cube-shim/bin/containerd-shim-cube-rs \
      /usr/local/services/cubetoolbox/cube-shim/bin/cube-runtime \
      "$BACKUP_DIR/"

    # 3. 替换编译产物
    install -m 0755 "${BIN_SRC_DIR}/containerd-shim-cube-rs" \
      /usr/local/services/cubetoolbox/cube-shim/bin/containerd-shim-cube-rs
    install -m 0755 "${BIN_SRC_DIR}/cube-runtime" \
      /usr/local/services/cubetoolbox/cube-shim/bin/cube-runtime
    ```

    若替换`cubelet`、`cubemaster`、`cube-api`或`network-agent`，同样先备份至`$BACKUP_DIR`，再使用`install -m 0755`写入**表 6**对应的默认安装路径。

    > **版本化组件副本说明：** 已有模板恢复时可能按模板绑定的版本号加载版本化组件副本（具体目录见下方「补丁交付与生效核验」），仅替换主安装路径不会自动更新历史版本化副本。如需使新补丁生效于模板启动，建议保留旧模板并按[创建ARM64模板](#创建arm64模板)重建新模板，或在确认快照格式兼容且完成备份的前提下同步更新目标模板绑定的对应版本化目录。

### 补丁交付与生效核验

内核补丁随宿主机内核构建和安装交付；用户态补丁按[CubeSandbox补丁合入与构建](#cubesandbox补丁合入与构建)通过离线安装包或单组件二进制交付，不修改社区安装器行为。默认安装根目录为`/usr/local/services/cubetoolbox`，除**表 6**列出的主安装路径外，模板恢复使用的版本化组件副本在v0.5.1默认位于`/usr/local/services/cubetoolbox/<组件名>/<版本号>/`（由`VersionedBaseDir`配置决定），在v0.7.1及以上版本位于`/data/cubelet/root/component_versions/<组件名>/<版本号>/`。

- **记录：** 保留操作前备份并记录源码commit、补丁集合、`builder`镜像digest及产物SHA256；多补丁组合逐项记录，不把组合结果当作单项证明。
- **核对：** 替换二进制后按节点角色重启对应systemd服务（v0.5.1计算节点需重启`cube-sandbox-network-agent.service`和`cube-sandbox-cubelet.service`；v0.7.1起网络运行时已内置于Cubelet，无独立`network-agent`服务），并核对主安装路径、版本化组件副本、运行中进程路径及内核版本。

```bash
# 1. 重启核心服务使新二进制生效（v0.7.1及以上版本移除 cube-sandbox-network-agent.service）
systemctl restart cube-sandbox-cubemaster.service cube-sandbox-cube-api.service cube-sandbox-network-agent.service cube-sandbox-cubelet.service

# 2. 核对主路径及版本化组件副本（如有）的SHA256
sha256sum /usr/local/services/cubetoolbox/Cubelet/bin/cubelet \
  /usr/local/services/cubetoolbox/cube-shim/bin/containerd-shim-cube-rs \
  /usr/local/services/cubetoolbox/cube-shim/bin/cube-runtime
find /usr/local/services/cubetoolbox /data/cubelet/root/component_versions \
  -maxdepth 4 -type f \( -name 'containerd-shim-cube-rs' -o -name 'cube-runtime' \) \
  -exec sha256sum {} + 2>/dev/null || true

# 3. 核对运行中进程实际启动路径与宿主机内核版本
ps -ef | grep -E 'cubelet|containerd-shim-cube-rs|cube-runtime'
uname -r
```

- **选取：** BoostKit优化分支按版本机制选取补丁及其后续正确性修复，固定源码提交，不将分支功能视为官方v0.7.1默认行为。

## CubeSandbox的卸载与回退

本章介绍CubeSandbox在鲲鹏节点上的服务下线、完整卸载，以及优化参数、用户态组件和宿主机内核的回退方法。

### 停止与卸载CubeSandbox

1. **仅停止服务（保留数据）：** 如需临时下线维护并保留`/data/cubelet`中的模板、快照与数据库数据，可在安装包目录执行`./down.sh`，或直接停止对应角色的systemd target（同时触发`dns-host-route-down.sh`恢复宿主机DNS路由）：

    ```bash
    # 在安装包目录执行（自动按节点角色停止）
    ./down.sh

    # 或直接停止对应角色的 systemd target（单机/控制节点使用 control，计算节点使用 compute）
    systemctl stop cube-sandbox-control.target
    # systemctl stop cube-sandbox-compute.target
    ```

    后续需恢复运行时，执行`systemctl start cube-sandbox-control.target`（计算节点为`cube-sandbox-compute.target`）即可。

2. **完全卸载CubeSandbox：** 如需彻底移除CubeSandbox服务与安装文件，先按上一步停止服务，再依次移除systemd单元、清理依赖容器与安装目录：

    ```bash
    # 1. 移除全部 cube-sandbox-* systemd 单元并重载守护进程
    /usr/local/services/cubetoolbox/scripts/systemd/remove-units.sh

    # 2. 清理残留的 CubeSandbox 依赖容器
    docker ps -a --filter 'name=cube-' --format '{{.Names}}' | xargs -r docker rm -f

    # 3. 删除 /usr/local/bin 软链接、安装目录与运行时临时目录
    rm -f /usr/local/bin/containerd-shim-cube-rs \
      /usr/local/bin/cube-runtime \
      /usr/local/bin/cubecli \
      /usr/local/bin/cubemastercli \
      /usr/local/bin/cubevsmapdump \
      /usr/local/bin/cubeopscli
    rm -rf /usr/local/services/cubetoolbox /var/run/cube-sandbox-one-click /var/log/cube-sandbox-one-click
    ```

    > **注意：** 以上步骤默认保留`/data/cubelet`与`/data/log`下的业务数据。如需彻底清空模板、快照、业务日志及容器数据卷（**操作不可逆，执行前请确认数据已备份或不再需要**），再按需执行：

    ```bash
    rm -rf /data/cubelet/* /data/log/Cubelet /data/log/CubeVmm /data/log/CubeOps /data/snapshot_pack
    ```

3. **确认卸载结果：** 检查无残留单元、容器及监听端口：

    ```bash
    systemctl list-units 'cube-*' --all --no-pager
    docker ps -a --filter 'name=cube-'
    ss -lntp | grep ':3000 ' || echo 'port 3000 is free'
    ```

### 优化项与组件回退

保留CubeSandbox部署、仅撤回性能优化或组件升级改动时，按改动类型分别回退：

1. **回退运行时开关与配置（如TLBI定向失效）：** 恢复原配置或将sysfs开关置为关闭；若已在内核启动参数中持久化`kvm.direct_tlbi=1 arm64_tlbi_ipi.flags=31`，同步移除并更新GRUB配置：

    ```bash
    echo 0 > /sys/module/kvm/parameters/direct_tlbi
    echo 0 > /sys/module/arm64_tlbi_ipi/parameters/flags
    echo 0 > /sys/module/arm64_tlbi_ipi/parameters/stats
    ```

    说明：关闭运行时开关仅停止定向失效，`mm_cpumask()`跟踪等内核编译期改动仍保留，完整回退需按第4步切回原内核。

2. **回退单组件二进制与模板：** 从替换前备份目录`$BACKUP_DIR`使用`install -m 0755`恢复原二进制（如曾同步修改版本化组件副本一并恢复），重启对应systemd服务并核对SHA256与运行中进程路径，不只回改配置文件：

    ```bash
    # 以恢复 CubeShim 与 cube-runtime 为例（将 <备份目录> 替换为实际备份路径）
    BACKUP_DIR="/usr/local/services/cubetoolbox/.backup/<备份目录>"
    install -m 0755 "${BACKUP_DIR}/containerd-shim-cube-rs" \
      /usr/local/services/cubetoolbox/cube-shim/bin/containerd-shim-cube-rs
    install -m 0755 "${BACKUP_DIR}/cube-runtime" \
      /usr/local/services/cubetoolbox/cube-shim/bin/cube-runtime

    # 重启核心服务（v0.7.1及以上版本移除 cube-sandbox-network-agent.service）
    systemctl restart cube-sandbox-cubemaster.service cube-sandbox-cube-api.service cube-sandbox-network-agent.service cube-sandbox-cubelet.service

    # 复核二进制 SHA256 与服务健康状态
    sha256sum /usr/local/services/cubetoolbox/cube-shim/bin/containerd-shim-cube-rs \
      /usr/local/services/cubetoolbox/cube-shim/bin/cube-runtime
    /usr/local/services/cubetoolbox/scripts/one-click/quickcheck.sh
    ```

    涉及模板层改动（如`hvc0`或`envd -isnotfc`）时，直接切回优化前保留的旧模板ID即可快速恢复原有运行行为。

3. **回退离线安装包版本：** 如通过新构建的`one-click`离线安装包进行了整包升级，解压原已验证版本（如`v0.5.1`）安装包重新执行`MIRROR=cn ./install.sh`（计算节点执行`./install-compute.sh`）覆盖回退，完成后执行`quickcheck.sh`核验。

4. **回退宿主机内核：** 始终保留可启动的原内核启动项，需回退时使用`grubby`切回原内核并重启宿主机，随后复核内核版本与基础快照功能：

    ```bash
    # 查看当前已安装的内核启动项
    grubby --info=ALL | grep -E '^(index|kernel|title)='

    # 将默认启动项切换为保留的原内核（替换为实际 vmlinuz 路径）
    grubby --set-default /boot/vmlinuz-<原内核版本>
    grubby --default-kernel
    reboot
    ```

    宿主机重启后执行`uname -r`确认已切回原内核，并按[验证模板启动](#验证模板启动)和[验证快照启动](#验证快照启动)确认基本功能恢复正常。

## vNMI兼容问题

本章说明一项快照正确性约束，不属于性能优化。只有目标内核已合入[ARM64 KVM vNMI patchset](https://mailweb.openeuler.org/archives/list/kernel@openeuler.org/thread/ZRW2NMY5DXWIF25JSZRHM7W7XFC3RTQH/)，并在支持FEAT_NMI的宿主机上向Guest启用vNMI时，才需要处理该问题；目标内核未合入vNMI系列时，ARM64 vGIC相关寄存器（`ICH_AP1Rn_EL2`）只使用低32位，不受影响。

**问题原因：** CubeSandbox v0.5.1在ARM64 vGIC快照中以32位数据保存和恢复`ICC_AP1Rn_EL1`，`ICH_AP1Rn_EL2`高32位中的NMI优先级状态可能无法被完整保存和恢复，导致快照恢复异常。

**处理方法：**

- 使用CubeSandbox v0.5.1时不得为Guest启用vNMI。
- 确认目标内核包含vNMI系列后，可合入[BoostKit ARM64 vNMI兼容补丁](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/%5Bkvm%5Darm64-vgic-v3-Restrict-ICH_AP1Rn_EL2-accesses-to-64-bit-only-with-vNMI.patch)，合入方法可参考[openEuler OLK-6.6 vNMI兼容补丁PR](https://gitcode.com/openeuler/kernel/pull/27059)。合入前应由操作系统或内核维护人员审核补丁适配性。

## 故障排除

### 常见安装问题

**表 7** CubeSandbox常见安装问题

| 问题 | 典型现象 | 处理要点 |
| --- | --- | --- |
| [安装包架构错误](#安装包架构错误) | 启动组件时报`Exec format error` | 确认`uname -m`为`aarch64`，并重新下载`arm64`安装包 |
| [KVM不可用](#kvm不可用) | 预检提示`/dev/kvm not found`或权限拒绝 | 确认裸金属虚拟化、KVM模块及`/dev/kvm`设备权限 |
| [XFS或reflink不满足](#xfs或reflink不满足) | 预检提示`not XFS`或`reflink=0`，模板制作失败 | 将启用`reflink=1`的独立XFS数据盘挂载到`/data/cubelet` |
| [bpffs未挂载](#bpffs未挂载) | eBPF或CubeVS初始化失败 | 确认内核支持`bpf`并挂载`/sys/fs/bpf` |
| [cgroup CPU控制器不可用](#cgroup-cpu控制器不可用) | Cubelet CPU配额初始化失败 | 检查cgroup版本与`cgroup.controllers`，启用CPU控制器 |
| [沙箱网段冲突](#沙箱网段冲突) | 安装预检失败、模板探针超时或Sandbox网络不通 | 排查宿主机与Docker路由，配置不冲突的`CUBE_SANDBOX_NETWORK_CIDR` |
| [镜像拉取失败](#镜像拉取失败) | Docker返回超时、DNS、TLS或磁盘满错误 | 使用`MIRROR=cn`，排查Docker网络、代理、证书与磁盘空间 |
| [端口占用](#端口占用) | 服务启动失败或监听检查不通过 | 使用`ss -lntp`定位占用进程，释放端口或在`.env`中修改端口 |
| [CoreDNS或宿主机DNS路由启动失败](#coredns或宿主机dns路由启动失败) | `cube-sandbox-coredns.service`或`cube-sandbox-dns.service`启动失败 | 在`dns-host-route-up.sh`补充`nmcli general reload`，或切换`standalone`模式 |
| [核心服务未启动](#核心服务未启动) | `systemctl is-active`不是`active`或`quickcheck.sh`失败 | 结合`journalctl`、依赖容器日志及业务日志定位并恢复 |

#### 安装包架构错误

**典型现象：** 执行`./install.sh`或启动组件时，报错`Exec format error`、`cannot execute binary file: Exec format error`，或服务启动后立即异常退出。常见于在ARM64（鲲鹏）服务器上误下载了`amd64`/`x86_64`安装包。

**排查与处理：**

1. 确认宿主机架构与已安装二进制的文件架构：

    ```bash
    uname -m
    file /usr/local/services/cubetoolbox/Cubelet/bin/cubelet
    ```

    期望`uname -m`输出`aarch64`，二进制架构包含`ARM aarch64`（若显示`x86-64`说明下载了错误架构的安装包）。

2. 按照[获取并安装ARM64版本](#获取并安装arm64版本)重新下载文件名包含`arm64`的安装包。SHA256校验和归档结构检查均通过后，再解压并重新安装。

#### KVM不可用

**典型现象：** 安装预检提示`/dev/kvm not found`、`KVM is not available`，或启动MicroVM时报错`Permission denied`、`failed to open /dev/kvm`。常见于在不支持嵌套虚拟化的虚拟机上部署、BIOS未开启虚拟化，或未加载KVM模块。

**排查与处理：**

1. 确认当前环境为支持ARM64 KVM的物理机或裸金属服务器，并检查`/dev/kvm`、内核模块及启动日志：

    ```bash
    systemd-detect-virt || true
    ls -l /dev/kvm
    lsmod | grep kvm
    dmesg | grep -iE 'kvm|hyp|el2' | tail -n 30
    ```

    期望`systemd-detect-virt`输出`none`，且`/dev/kvm`为字符设备（权限通常为`crw-rw----`或`crw-rw-rw-`）。

2. 若内核以模块方式提供KVM且尚未加载，手动加载模块并复查`/dev/kvm`：

    ```bash
    modprobe kvm
    test -c /dev/kvm && echo '/dev/kvm is ready'
    ```

3. 若`dmesg`显示宿主机未运行在EL2（未开启虚拟化），需在服务器BIOS中启用虚拟化能力后重启；若当前环境为普通虚拟机，需更换为鲲鹏物理机或裸金属服务器。

#### XFS或reflink不满足

**典型现象：** 安装预检提示`/data/cubelet is not XFS`或`reflink is not enabled`，或制作模板、创建快照时报错`operation not supported`、`FICLONE failed`。

**排查与处理：**

1. 检查`/data/cubelet`当前挂载的文件系统类型与reflink属性：

    ```bash
    findmnt -no TARGET,FSTYPE,SOURCE /data/cubelet
    xfs_info /data/cubelet | grep -E 'reflink=|crc='
    ```

    期望文件系统类型为`xfs`且包含`reflink=1`。

2. 若尚未挂载独立数据盘或原文件系统不是支持`reflink=1`的XFS，准备一块空闲数据盘（以下以`/dev/nvme1n1`为例；**注意：`mkfs.xfs`会清空目标块设备上的全部数据，执行前须反复确认设备名无误且无重要数据**）：

    ```bash
    # 1. 确认空闲数据盘设备名与分区情况
    lsblk -f

    # 2. 格式化为启用 reflink 的 XFS 文件系统（替换为实际空闲数据盘）
    mkfs.xfs -m reflink=1 -f /dev/nvme1n1

    # 3. 挂载到 /data/cubelet 并写入 /etc/fstab 持久化
    mkdir -p /data/cubelet
    mount /dev/nvme1n1 /data/cubelet
    BLK_UUID=$(blkid -s UUID -o value /dev/nvme1n1)
    echo "UUID=${BLK_UUID} /data/cubelet xfs defaults 0 0" >> /etc/fstab

    # 4. 复查文件系统与 reflink 状态
    findmnt -no FSTYPE /data/cubelet
    xfs_info /data/cubelet | grep 'reflink=1'
    ```

#### bpffs未挂载

**典型现象：** 安装阶段或`cube-sandbox-network-agent.service`、`cube-sandbox-cubelet.service`启动时，报错`failed to mount bpffs`、`bpf filesystem not mounted`、`CubeVS init failed`或无法在`/sys/fs/bpf`下pin eBPF对象。

**排查与处理：**

1. 检查内核是否支持`bpf`文件系统以及`/sys/fs/bpf`当前挂载状态：

    ```bash
    grep -w bpf /proc/filesystems
    findmnt -no FSTYPE /sys/fs/bpf
    ```

    若第一条命令无输出，说明当前内核未启用BPF支持，需更换支持eBPF的Linux 6.6内核。

2. 若支持`bpf`但尚未挂载，手动挂载并写入`/etc/fstab`持久化，再重启网络与Cubelet服务：

    ```bash
    mount -t bpf bpf /sys/fs/bpf
    grep -q '/sys/fs/bpf' /etc/fstab || echo 'bpffs /sys/fs/bpf bpf defaults 0 0' >> /etc/fstab
    findmnt -no FSTYPE /sys/fs/bpf
    systemctl restart cube-sandbox-network-agent.service cube-sandbox-cubelet.service
    ```

    注：CubeSandbox v0.7.1及以上版本无独立`cube-sandbox-network-agent.service`，仅重启`cube-sandbox-cubelet.service`即可。

#### cgroup CPU控制器不可用

**典型现象：** `cube-sandbox-cubelet.service`启动失败，日志报错`cpu controller not enabled`、`failed to initialize cgroup`或创建Sandbox时无法写入CPU配额文件。

**排查与处理：**

1. 检查宿主机cgroup版本及CPU控制器状态：

    ```bash
    stat -fc %T /sys/fs/cgroup
    cat /sys/fs/cgroup/cgroup.controllers 2>/dev/null || ls /sys/fs/cgroup/cpu
    cat /proc/cmdline | tr ' ' '\n' | grep -i cgroup || true
    ```

    使用cgroup v2（输出`cgroup2fs`）时，期望`cgroup.controllers`包含`cpu`；使用cgroup v1时，期望存在`/sys/fs/cgroup/cpu`挂载目录。

2. 若cgroup v2根目录下已存在`cpu`但子层级未开启，开启`subtree_control`后重启Cubelet：

    ```bash
    cat /sys/fs/cgroup/cgroup.subtree_control
    echo '+cpu' > /sys/fs/cgroup/cgroup.subtree_control
    systemctl restart cube-sandbox-cubelet.service
    systemctl is-active cube-sandbox-cubelet.service
    ```

3. 若`/proc/cmdline`中存在`cgroup_disable=cpu`或内核未编译CPU控制器，需移除对应禁用启动参数或更换内核后重启宿主机。

#### 沙箱网段冲突

**典型现象：** 安装预检提示`CUBE_SANDBOX_NETWORK_CIDR conflicts with ...`，或安装虽完成但模板健康探针持续超时、宿主机无法访问Sandbox IP、容器网络异常。

**排查与处理：**

1. 排查宿主机网卡地址、路由表及Docker网桥使用的网段，确认是否与默认`192.168.0.0/18`重叠：

    ```bash
    ip -4 address show
    ip -4 route show
    docker network ls -q | xargs -r docker network inspect \
      -f '{{.Name}}: {{range .IPAM.Config}}{{.Subnet}} {{end}}'
    ```

2. 选择一个与上述地址和业务网络均不重叠的私有网段（掩码范围`/16`至`/24`，以下以`10.100.0.0/18`为例），在安装包目录重新配置并执行安装：

    ```bash
    cd "cube-sandbox-one-click-${CUBE_VERSION}-arm64"
    export CUBE_SANDBOX_NETWORK_CIDR=10.100.0.0/18
    # 若使用 .env 文件，同步更新其中的 CUBE_SANDBOX_NETWORK_CIDR
    MIRROR=cn ./install.sh
    ```

    不要通过`CUBE_SANDBOX_NETWORK_CIDR_SKIP_CONFLICT_CHECK=1`绕过已知网段冲突。

#### 镜像拉取失败

**典型现象：** 执行`./install.sh`或启动MySQL、Redis、CoreDNS、CubeProxy、WebUI等依赖容器时，Docker报错`context deadline exceeded`、`Client.Timeout exceeded`、`no such host`、`x509: certificate ...`或`no space left on device`。

**排查与处理：**

1. 依次检查Docker守护进程状态、磁盘空间、DNS解析及镜像仓库连通性：

    ```bash
    systemctl is-active docker
    df -h /var/lib/docker /data
    docker info | grep -iE 'Registry|Proxy|Root Dir'
    curl -Iv --max-time 10 https://cube-sandbox-cn.tencentcloudcr.com/v2/ 2>&1 | head -n 20
    ```

2. 按定位结果分别处理：
    - 若国内网络直接访问海外仓库超时，确认安装时传入`MIRROR=cn`（或在`.env`中取消注释`MIRROR=cn`）。
    - 若企业内网需要HTTP/HTTPS代理，在`/etc/systemd/system/docker.service.d/http-proxy.conf`配置`HTTP_PROXY`、`HTTPS_PROXY`与`NO_PROXY`（需包含`127.0.0.1,localhost`及本机IP与沙箱网段），随后重载并重启Docker：

      ```bash
      systemctl daemon-reload
      systemctl restart docker
      ```

    - 若磁盘空间不足，清理无用镜像与容器后重试：

      ```bash
      docker system df
      docker image prune -f
      ```

3. 网络与存储恢复后重新执行`MIRROR=cn ./install.sh`，并使用`docker ps -a`确认所有依赖容器均为`Up`或`healthy`。

#### 端口占用

**典型现象：** 安装脚本预检报错端口已被占用，或`cube-sandbox-cube-api.service`、`cube-sandbox-cube-proxy.service`、`cube-sandbox-mysql.service`、`cube-sandbox-webui.service`启动时报`address already in use`、`bind: address already in use`。

**排查与处理：**

1. 定位占用CubeSandbox默认端口的进程与服务：

    ```bash
    ss -lntp | grep -E ':(80|443|3000|3010|3306|6379|8089|9000|9001|12088)\b'
    # 根据上一步输出的 pid=<PID> 查询具体进程和所属 systemd 单元
    ps -fp <PID>
    systemctl status <PID> --no-pager || true
    ```

2. 按业务需要二选一处理：
    - **释放冲突端口（测试节点推荐）：** 停止并禁用冲突的宿主机服务（例如占用80/443端口的`nginx`或`httpd`）：

      ```bash
      systemctl stop <冲突服务名>
      systemctl disable <冲突服务名>
      ```

    - **调整CubeSandbox监听端口：** 在安装包目录的`.env`（已安装节点为`/usr/local/services/cubetoolbox/.one-click.env`）中修改对应端口变量（如`CUBE_PROXY_HTTP_PORT`、`CUBE_PROXY_HTTPS_PORT`、`CUBE_API_BIND`、`WEB_UI_HOST_PORT`等），保存后重新执行`MIRROR=cn ./install.sh`使配置和systemd检查同步生效。

#### CoreDNS或宿主机DNS路由启动失败

**典型现象：** 在未启用`systemd-resolved`、使用`NetworkManager`的宿主机（如部分openEuler 24.03节点）上部署CubeSandbox时，CoreDNS或`cube-sandbox-dns.service`启动失败，`journalctl`日志报错`dnsmasq did not bind 169.254.254.53:53 after NetworkManager restart`，或宿主机及容器无法解析`*.cube.app`域名。

**排查与处理：**

1. 查看DNS相关服务状态与失败日志，确认当前节点是否走NetworkManager分支：

    ```bash
    systemctl status cube-sandbox-coredns.service cube-sandbox-dns.service --no-pager
    journalctl -u cube-sandbox-coredns.service -u cube-sandbox-dns.service -n 100 --no-pager
    ss -lnu | grep -E '169\.254\.254\.53:53|127\.0\.0\.54:53' || true
    ```

2. **方案一（NetworkManager模式重载配置）：** 先备份`/usr/local/services/cubetoolbox/scripts/systemd/dns-host-route-up.sh`，编辑该文件，在`configure_with_networkmanager()`函数中的`systemctl restart NetworkManager >/dev/null`上一行添加`nmcli general reload`：

    ```bash
    cp -a /usr/local/services/cubetoolbox/scripts/systemd/dns-host-route-up.sh \
      /usr/local/services/cubetoolbox/scripts/systemd/dns-host-route-up.sh.bak
    ```

    修改后的函数片段示例：

    ```bash
      nmcli general reload
      systemctl restart NetworkManager >/dev/null
    ```

    保存后重启`cube-sandbox-dns.service`并验证监听端口与服务状态：

    ```bash
    systemctl restart cube-sandbox-dns.service
    systemctl is-active cube-sandbox-coredns.service cube-sandbox-dns.service
    ss -lnu | grep -E '169\.254\.254\.53:53|127\.0\.0\.54:53'
    ```

    期望两个服务均输出`active`，且`169.254.254.53:53`与`127.0.0.54:53`均处于UDP监听状态。

3. **方案二（备选，切换独立`dnsmasq`模式）：** 若网卡由`ifcfg`等外部方式纳管，NetworkManager重载并重启后仍未启动`dnsmasq`子进程，可将托管模式切换为`standalone`：

    ```bash
    sed -i 's/^CUBE_PROXY_DNSMASQ_MODE=.*/CUBE_PROXY_DNSMASQ_MODE=standalone/' \
      /usr/local/services/cubetoolbox/.one-click.env
    grep -q '^CUBE_PROXY_DNSMASQ_MODE=' /usr/local/services/cubetoolbox/.one-click.env || \
      echo CUBE_PROXY_DNSMASQ_MODE=standalone >> /usr/local/services/cubetoolbox/.one-click.env
    systemctl restart cube-sandbox-dns.service
    systemctl is-active cube-sandbox-dns.service
    ```

#### 核心服务未启动

**典型现象：** 安装后执行`systemctl list-units 'cube-*'`出现`failed`、`inactive`或`activating (auto-restart)`，或`/usr/local/services/cubetoolbox/scripts/one-click/quickcheck.sh`检查不通过。

**排查与处理：**

1. 定位异常的systemd单元与依赖容器：

    ```bash
    systemctl list-units 'cube-*' --all --no-pager
    docker ps -a --format 'table {{.Names}}\t{{.Status}}\t{{.Image}}'
    ```

2. 查看异常服务、容器日志及业务日志（安装日志位于安装包解压目录）：

    ```bash
    # 查看失败单元日志（将 <失败单元名> 替换为实际名称，如 cube-sandbox-cubelet.service）
    journalctl -u <失败单元名> -n 100 --no-pager

    # 查看异常退出容器日志（如有）
    docker logs --tail 100 <异常容器名>

    # 查看 Cubelet、CubeVmm 及安装日志
    tail -n 100 /data/log/Cubelet/* /data/log/CubeVmm/* 2>/dev/null || true
    tail -n 100 "cube-sandbox-one-click-${CUBE_VERSION}-arm64/cubesandbox-install.log" 2>/dev/null || true
    ```

3. 修复日志中指向的具体原因（如端口占用、配置文件语法错误、MySQL/Redis未就绪或磁盘满）后，重启异常单元并复跑一键健康检查：

    ```bash
    systemctl restart <失败单元名>
    /usr/local/services/cubetoolbox/scripts/one-click/quickcheck.sh
    ```

### 模板与快照常见问题

**表 8** CubeSandbox模板与快照常见问题

| 问题 | 典型现象 | 处理要点 |
| --- | --- | --- |
| [ARM64模板镜像不可用或架构不匹配](#arm64模板镜像不可用或架构不匹配) | 模板创建卡在`PULLING`，或启动后报架构不兼容、入口进程退出 | 校验镜像`linux/arm64`架构与仓库连通性，查看模板任务详情 |
| [模板就绪探针失败](#模板就绪探针失败) | 模板长时间不是`READY`，探针检查超时或连接被拒绝 | 核对镜像入口、服务监听端口及`--expose-port`/`--probe`参数 |
| [私有化环境envd初始化超时](#私有化环境envd初始化超时) | 带`env_vars`创建Sandbox耗时约10 s或`/init`超时失败 | 检查Guest内`envd`启动参数，启用`-isnotfc`后重建镜像与模板 |
| [快照恢复vGIC状态异常（vNMI兼容）](#快照恢复vgic状态异常vnmi兼容) | 创建或恢复快照时在ARM64 vGIC寄存器保存或恢复阶段失败 | 确认Guest未启用vNMI，并核对宿主机内核是否合入vNMI兼容补丁 |
| [Cubelet或VMM运行异常](#cubelet或vmm运行异常) | 从模板或快照创建Sandbox失败，服务无响应或异常退出 | 排查Cubelet状态、`/dev/kvm`、XFS、配额及Cubelet/CubeVmm日志 |

#### ARM64模板镜像不可用或架构不匹配

**典型现象：** 执行`cubemastercli tpl create-from-image`后，`cubemastercli tpl watch`长时间停留在`PULLING`，或任务失败并提示`no matching manifest for linux/arm64`、`unauthorized`、`exec format error`、`container exited`。

**排查与处理：**

1. 查看模板构建任务日志与模板副本状态：

    ```bash
    cubemastercli tpl watch --job-id '<job-id>'
    cubemastercli tpl info --template-id '<template-id>'
    ```

2. 在构建或计算节点验证目标OCI镜像是否包含`linux/arm64`架构清单且网络可达：

    ```bash
    docker manifest inspect "$CUBE_TEMPLATE_IMAGE" | grep -E 'architecture|os'
    # 或尝试显式拉取 arm64 镜像验证凭据与连通性
    docker pull --platform linux/arm64 "$CUBE_TEMPLATE_IMAGE"
    ```

3. 若镜像仅提供`amd64`版本，需重新构建或替换为支持`linux/arm64`的镜像；若访问私有镜像仓库报鉴权失败，在`cubemastercli tpl create-from-image`中补充`--registry-username`与`--registry-password`参数后重新创建模板。

#### 模板就绪探针失败

**典型现象：** 镜像拉取成功但模板长时间未进入`READY`状态，最终超时失败；`tpl watch`或Cubelet日志提示`probe failed`、`connect: connection refused`（如访问`:49983`或`:49999`无响应）。

**排查与处理：**

1. 检查镜像的`Entrypoint`和`Cmd`，确认未意外覆盖启动`envd`或应用服务的入口脚本：

    ```bash
    docker inspect --format 'Entrypoint={{json .Config.Entrypoint}} Cmd={{json .Config.Cmd}}' "$CUBE_TEMPLATE_IMAGE"
    ```

2. 在宿主机使用Docker本地启动镜像，验证容器默认启动后是否保持存活并监听对应端口（以下以`49983`和`49999`为例）：

    ```bash
    docker run --rm -d --name tpl-probe-check -p 14983:49983 -p 14999:49999 "$CUBE_TEMPLATE_IMAGE"
    sleep 3
    docker ps -a --filter name=tpl-probe-check
    curl -sv --max-time 3 http://127.0.0.1:14983/health || true
    curl -sv --max-time 3 http://127.0.0.1:14999/ || true
    docker logs --tail 50 tpl-probe-check
    docker rm -f tpl-probe-check
    ```

3. 根据本地验证结果修正：
    - 若容器启动后立即退出（例如`CMD`为无TTY的`bash`），需在镜像中配置保活前台进程或使用`cube-entrypoint.sh`。
    - 若服务监听端口与创建模板时指定的端口不一致，调整`--expose-port`和`--probe`参数使其与镜像内实际监听端口匹配后重新执行`cubemastercli tpl create-from-image`。

#### 私有化环境envd初始化超时

**典型现象：** 在openEuler等私有化或非公有云裸金属节点上，无环境变量创建Sandbox正常，但调用`Sandbox.create(..., env_vars=...)`时耗时约10 s，或直接报`create_time_env_vars init failed`、`/init`请求超时。

**排查与处理：**

1. 在运行中Sandbox所在的计算节点进入沙箱容器，检查`envd`进程命令行是否包含`-isnotfc`，并测试访问`169.254.169.254`是否发生超时：

    ```bash
    cubecli cubebox ls
    cubecli exec <sandbox-id> -- sh -c "ps -ef | grep '[e]nvd'; tail -n 20 /var/log/envd.log 2>/dev/null || true"
    cubecli exec <sandbox-id> -- sh -c "curl -v -m 3 http://169.254.169.254/ || true"
    ```

2. 若`envd`启动命令行缺少`-isnotfc`且访问`169.254.169.254`超时，按[跳过Firecracker MMDS探测（envd的-isnotfc选项）](#跳过firecracker-mmds探测envd的-isnotfc选项)在基础镜像`ENVD_EXTRA_ARGS`或自定义入口脚本中启用`-isnotfc`，随后重新构建镜像并重建模板。

#### 快照恢复vGIC状态异常（vNMI兼容）

**典型现象：** 执行[验证快照启动](#验证快照启动)或业务快照恢复时失败，`/data/log/CubeVmm/`日志中出现ARM64 vGIC寄存器保存/恢复错误（涉及`ICC_AP1Rn_EL1`、`ICH_AP1Rn_EL2`或`KVM_SET_DEVICE_ATTR`/`KVM_GET_DEVICE_ATTR`返回错误码）。

**排查与处理：**

1. 检查宿主机内核版本及CubeVmm/Cubelet日志中的vGIC报错细节：

    ```bash
    uname -r
    grep -rn -iE 'vgic|icc_ap1r|ich_ap1r|vnmi|device_attr' /data/log/CubeVmm/ /data/log/Cubelet/ | tail -n 30
    ```

2. 确认CubeSandbox Guest配置未启用vNMI；若宿主机内核已合入ARM64 KVM vNMI补丁系列，按[vNMI兼容问题](#vnmi兼容问题)核对并合入对应的vNMI兼容补丁后重新构建安装宿主机内核，再复跑[验证快照启动](#验证快照启动)确认通过。

#### Cubelet或VMM运行异常

**典型现象：** 模板状态为`READY`，但从模板或快照创建Sandbox时返回5xx错误、超时、配额不足，或`containerd-shim-cube-rs`/VMM进程异常退出。

**排查与处理：**

1. 依次检查Cubelet服务状态、底层KVM与存储前提、磁盘空间及动态配额配置：

    ```bash
    systemctl is-active cube-sandbox-cubelet.service
    ls -l /dev/kvm
    xfs_info /data/cubelet | grep 'reflink=1'
    df -h /data/cubelet /data/log
    cat /usr/local/services/cubetoolbox/Cubelet/dynamicconf/conf.yaml
    ```

2. 排查Cubelet、CubeVmm业务日志及本机残留Sandbox状态：

    ```bash
    journalctl -u cube-sandbox-cubelet.service -n 100 --no-pager
    tail -n 100 /data/log/Cubelet/* /data/log/CubeVmm/* 2>/dev/null || true
    cubecli cubebox ls
    ```

3. 针对常见诱因处理：
    - 若日志提示配额或并发上限不足，按[测试准备](#测试准备)第4步调大`host.quota`并重启`cube-sandbox-cubelet.service`。
    - 若`/data/cubelet`可用空间耗尽，清理残留Sandbox与无用旧模板后重试；若为替换补丁二进制后出现的异常，按[补丁交付与生效核验](#补丁交付与生效核验)核对二进制SHA256及版本化副本，必要时从备份目录恢复原组件并重启服务。

## 参考资料

- [CubeSandbox源码仓库](https://github.com/TencentCloud/CubeSandbox)
- [CubeSandbox快速开始](https://cubesandbox.com/zh/guide/quickstart.html)
- [CubeSandbox ARM64裸金属部署](https://cubesandbox.com/zh/guide/bare-metal-deploy.html)
- [CubeSandbox v0.5.0 Release](https://github.com/TencentCloud/CubeSandbox/releases/tag/v0.5.0)
- [CubeSandbox v0.5.1 Release](https://github.com/TencentCloud/CubeSandbox/releases/tag/v0.5.1)
- [CubeSandbox v0.5.1 Python SDK版本信息](https://github.com/TencentCloud/CubeSandbox/blob/v0.5.1/sdk/python/pyproject.toml)
- [CubeSandbox官方CNB镜像](https://cnb.cool/CubeSandbox/CubeSandbox)
- [CubeSandbox模板概览](https://cubesandbox.com/zh/guide/templates.html)
- [CubeSandbox快照、回滚与克隆](https://cubesandbox.com/zh/guide/snapshot-rollback-clone.html)
- [CubeSandbox服务管理与日志](https://cubesandbox.com/zh/guide/service-management.html)
- [CubeSandbox部署排障](https://github.com/TencentCloud/CubeSandbox/blob/v0.5.1/docs/zh/guide/troubleshooting/deployment.md)
- [CubeSandbox沙箱网段冲突排障](https://github.com/TencentCloud/CubeSandbox/blob/v0.5.1/docs/zh/guide/troubleshooting/local-network-cidr-conflict.md)
- [cube-bench使用说明](https://github.com/TencentCloud/CubeSandbox/tree/v0.7.1/examples/cube-bench)
- [CubeSandbox快照、回滚与克隆示例及基准测试脚本](https://github.com/TencentCloud/CubeSandbox/tree/v0.7.1/examples/snapshot-rollback-clone)
- [CubeSandbox性能基准测试](https://cubesandbox.com/zh/blog/posts/2026-06-01-cubesandbox-perf-benchmark.html)
- [CubeSandbox v0.5.1 ARM64 vGIC状态实现](https://github.com/TencentCloud/CubeSandbox/blob/v0.5.1/hypervisor/hypervisor/src/kvm/aarch64/gic/icc_regs.rs)
- [CubeSandbox本地构建部署](https://github.com/TencentCloud/CubeSandbox/blob/v0.7.1/docs/zh/guide/self-build-deploy.md)
- [CubeSandbox自定义模板镜像](https://github.com/TencentCloud/CubeSandbox/blob/v0.7.1/docs/zh/guide/tutorials/bring-your-own-image.md)
- [社区Issue #1231：私有化环境envd访问MMDS超时](https://github.com/TencentCloud/CubeSandbox/issues/1231)
- [社区PR #1232：envd默认追加-isnotfc跳过MMDS探测](https://github.com/TencentCloud/CubeSandbox/pull/1232)
- [社区PR #1992：ARM64使用virtio-console](https://github.com/TencentCloud/CubeSandbox/pull/1992)
- [BoostKit/CubeSandbox](https://gitcode.com/boostkit/CubeSandbox)
- [Linux v6.17 irqbypass XArray提交](https://git.kernel.org/pub/scm/linux/kernel/git/torvalds/linux.git/commit/?id=8394b32faecd9c63b3c436e78e62519e9548e530)
- [BoostKit Linux 6.6 irqbypass XArray补丁](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/irqbypass/%5Birqbypass%5Dkvm-irqbypass-xarray-v2.patch)
- [openEuler irqbypass XArray合入参考PR](https://gitcode.com/openeuler/kernel/pull/26321)
- [openEuler OLK-6.6 irqbypass XArray适配参考提交](https://gitcode.com/openeuler/kernel/commit/c51917e52d7f267f75adeeeb747ce967adf6989b)
- [BoostKit cloud-virtual !62：TLBI定向失效补丁](https://gitcode.com/boostkit/cloud-virtual/merge_requests/62)
- [BoostKit cloud-virtual !63：fork/exec的FD遍历预取补丁](https://gitcode.com/boostkit/cloud-virtual/merge_requests/63)
- [ARM64 KVM vNMI patchset](https://mailweb.openeuler.org/archives/list/kernel@openeuler.org/thread/ZRW2NMY5DXWIF25JSZRHM7W7XFC3RTQH/)
- [BoostKit ARM64 vNMI兼容补丁](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/%5Bkvm%5Darm64-vgic-v3-Restrict-ICH_AP1Rn_EL2-accesses-to-64-bit-only-with-vNMI.patch)
- [openEuler OLK-6.6 vNMI兼容补丁PR](https://gitcode.com/openeuler/kernel/pull/27059)

## 修订记录

| 文档版本 | 发布日期   | 修改说明         |
| -------- | ---------- | ---------------- |
| 01       | 2026-12-30 | 第一次正式发布。 |
