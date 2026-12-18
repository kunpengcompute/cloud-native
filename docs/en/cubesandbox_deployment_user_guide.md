# User Guide for CubeSandbox Adaptation and Optimization on Kunpeng

<!-- md-trans-meta sourceCommit=d90be253ea2337d1965b5ef8977ecd186c375fa5 translatedAt=2026-12-10T06:49:29.888Z pushedAt=2026-12-15T06:15:50.760Z nl=2 -->

This document describes the CubeSandbox adaptation and optimization on Kunpeng 950 processors, including environment requirement checks, CubeSandbox installation and core service checks, AArch64 template creation and snapshot verification, performance benchmark tests, host kernel and user-space performance optimization, and vNMI compatibility restrictions. It is intended for users who need to deploy and use CubeSandbox on Kunpeng 950 processors.

## Overview

CubeSandbox is a sandbox system based on RustVMM and KVM. When deployed on a Kunpeng processor, CubeSandbox uses the AArch64 virtualization capabilities provided by the processor to run MicroVMs.

CubeSandbox has provided full-stack AArch64 support since v0.5.0. This document uses CubeSandbox v0.5.1, which has been verified in an AArch64 environment, as an example. Its corresponding Python SDK package version is 0.5.0.

Unless otherwise specified, the subsequent installation and test commands in this document use this version combination. The host kernel patches and CubeSandbox user-space patches involved in the [Performance Optimization](#performance-optimization) section are optional optimizations and are not the same as the features included by default in the official release of the same name.

This guide targets Kunpeng 950 processors. It describes the deployment, template creation, basic verification, and performance optimization of CubeSandbox, and mainly includes the following steps:

1. Confirming that the AArch64, KVM, XFS, and basic software versions meet the requirements.
2. Installing CubeSandbox and checking the core services.
3. Creating an AArch64 template and verifying the sandbox and snapshot functions.
4. Testing startup latency and concurrency scaling, snapshot-based sandbox startup, and pause/resume performance, and recording the performance baseline.
5. Selecting the host kernel or CubeSandbox user-space optimization based on the bottleneck, and verifying the actual effective path and benefits.
6. Checking whether the target kernel involves the vNMI compatibility issue.

## Environment Requirements

**Table 1** Environment requirements

| Item | Requirement |
| --- | --- |
| Processor | Kunpeng 950 processor |
| CPU architecture | AArch64 |
| Virtualization | AArch64 KVM enabled on the host, with `/dev/kvm` available |
| OS | openEuler 24.03 LTS SP3 or a compatible AArch64 OS that meets the requirements of this document |
| Kernel | Linux 6.6 series kernel matching the openEuler 24.03 LTS SP3 host and kernel source code |
| File system | XFS file system supporting reflink for `/data/cubelet` |
| Memory | No less than 8 GiB |
| Drive space | At least 50 GB for `/data/cubelet`; 200 GB recommended if multiple templates are created |
| AArch64 support baseline | CubeSandbox v0.5.0 |
| Verified CubeSandbox version | v0.5.1 AArch64 release installation package |
| Verified Python SDK version | `cubesandbox==0.5.0` |
| Verified Docker version | 25.0.3 |
| Verified Docker Compose version | v2.30.3 |
| Functional verification tool | Python 3 |
| Optional performance evaluation tools | cube-bench and snapshot benchmark test scripts in the CubeSandbox v0.7.1 source code; Go 1.25.0 or later required for building cube-bench |

Execute the following steps to check the processor architecture, KVM, glibc, and file system.

1. Check the processor architecture and model.

   ```bash
   lscpu | grep -E 'Architecture|Vendor ID|Model name'
   ```

   The expected `Architecture` is `aarch64`. The processor model should be consistent with the server asset information, and confirm that a Kunpeng 950 processor is used.

2. Check the KVM device.

   ```bash
   test -c /dev/kvm && echo '/dev/kvm is ready'
   ```

   The expected output is `/dev/kvm is ready`. No output indicates that `/dev/kvm` does not exist or the device is not a character device. In this case, CubeSandbox installation cannot continue.

3. Check the KVM module.

   ```bash
   lsmod | grep kvm
   ```

   When KVM is provided as a module, the output should include the KVM-related modules. When KVM is compiled into the kernel, there may be no output. In this case, the existence and accessibility of `/dev/kvm` serve as the final check criteria.

4. Check the glibc version.

   ```bash
   getconf GNU_LIBC_VERSION
   ```

   The expected output is similar to `glibc 2.38`, and the version must not be earlier than 2.31.

5. Check the `/data/cubelet` file system type.

   ```bash
   findmnt -no FSTYPE /data/cubelet
   ```

   The expected output is `xfs`. If `/data/cubelet` is not an independent mount point (no output), check the file system type of the root partition where it resides.

   ```bash
   findmnt -T /data/cubelet -no FSTYPE || findmnt -no FSTYPE /
   ```

   An output other than `xfs` indicates that the CubeSandbox storage requirement is not met.

6. Check the XFS reflink capability.

   ```bash
   xfs_info /data/cubelet | grep 'reflink=1'
   ```

   If `/data/cubelet` is not an independent mount point, first locate its underlying block device and then execute the check.

   ```bash
   xfs_info "$(findmnt -T /data/cubelet -no SOURCE)" | grep 'reflink=1'
   ```

   The expected output includes `reflink=1`. No output indicates that reflink is not enabled for XFS, and the template and snapshot functions cannot be used normally.

## Precautions

- The [openEuler OLK-6.6 vNMI compatibility patch PR](https://gitcode.com/openeuler/kernel/pull/27059) is used to restrict `ICH_AP1Rn_EL2` to 64-bit accesses only in vNMI scenarios.
- Only when the target kernel has already incorporated the AArch64 vNMI series is it necessary to check whether this fix is included; kernels that have not incorporated the vNMI series are not affected by this issue.
- The current CubeSandbox does not support 64-bit saving and restoration of the AArch64 vNMI state. vNMI must not be proactively enabled for guests.
- Before enabling CubeSandbox in a production environment, complete installation, template, sandbox, and snapshot verification on test nodes.

## Installing CubeSandbox

The Kunpeng 950 processor uses native AArch64 KVM and does not install the PVM host kernel that targets only x86_64. This document uses the verified CubeSandbox v0.5.1 AArch64 release installation package, and the installation is performed as the `root` user.

### Conducting a Pre-installation Check

First complete the architecture, KVM, glibc, and XFS checks in [Environment Requirements](#environment-requirements), and then execute the following supplementary checks.

1. Check the physical memory.

    ```bash
    awk '/MemTotal/ {printf "memory: %.1f GiB\n", $2/1024/1024}' /proc/meminfo
    ```

    The expected memory is no less than 8 GiB. Below this capacity, the installer terminates, and high-concurrency tests cannot produce valid results.

2. Check the data drive space.

    ```bash
    df -h /data/cubelet
    ```

    The expected available space is no less than 50 GB; no less than 200 GB is recommended when multiple templates are created or high-concurrency tests are executed.

3. Check whether the kernel supports bpffs.

    ```bash
    grep -w bpf /proc/filesystems
    ```

    The expected output includes `bpf`. No output indicates that the kernel has not enabled the bpf file system, and CubeVS cannot run.

4. Check the bpffs mount status.

    ```bash
    findmnt -no FSTYPE /sys/fs/bpf
    ```

    The expected output is `bpf`. When there is no output or the output is another type, run `mount -t bpf bpf /sys/fs/bpf` to complete the mount.

5. Check the cgroup type and CPU controllers.

    ```bash
    stat -fc %T /sys/fs/cgroup
    ```

    When cgroup v2 is used, the expected output is `cgroup2fs`. When cgroup v1 is used, another file system type is output, and the installer continues the check through the v1 interface.

    When cgroup v2 is used, continue to check the controllers.

    ```bash
    cat /sys/fs/cgroup/cgroup.controllers
    ```

    The expected output includes `cpu`. When cgroup v1 is used, this command is not executed.

6. Check Docker.

    ```bash
    docker version --format '{{.Server.Version}}'
    docker info
    ```

    The version command is expected to output `25.0.3`. `docker info` should output server information normally without connection errors. A Docker exception causes the control-plane dependencies and the CubeEgress image to fail to start.

7. Check Docker Compose (use `docker compose` in plugin mode and `docker-compose` in standalone installation mode).

    ```bash
    docker compose version --short 2>/dev/null || docker-compose version --short
    ```

    The expected output is `2.30.3` (or `v2.30.3`).

### Planning the Sandbox Network Segment

CubeSandbox uses `192.168.0.0/18` by default to allocate sandbox IP addresses. This network segment must not overlap with host machine interfaces, routes, container networks, or service networks. Check and plan the network segment according to the following steps.

1. Check the host machine interface addresses.

    ```bash
    ip -4 address show
    ```

    Confirm that the host machine interface addresses are not within the planned sandbox network segment.

2. Check the host machine routes.

    ```bash
    ip -4 route show
    ```

    Confirm that existing routes do not cover the planned sandbox network segment.

3. Check the Docker network.

    ```bash
    docker network ls
    ```

    Confirm that the Docker network does not use the same or an overlapping network segment.

4. Check the CubeSandbox default ports (`80`/`443` for CubeProxy, `3000` for CubeAPI, `3010` for CubeOps, `3306` for MySQL, `6379` for Redis, `9000`/`9001` for MinIO, and `12088` for WebUI; in addition, CubeMaster listens on `8089` by default).

    ```bash
    ss -lntp | grep -E ':(80|443|3000|3010|3306|6379|8089|9000|9001|12088)\b' || true
    ```

    No output indicates that these default ports are not occupied; if there is output, check whether the service using the port conflicts with CubeSandbox.

5. If the default network segment conflicts, select an unused private network segment and set `CUBE_SANDBOX_NETWORK_CIDR` during installation. The mask scope should be `/16` to `/24`. The following addresses are examples only; check for conflicts before use.

    ```bash
    export CUBE_SANDBOX_NETWORK_CIDR=10.100.0.0/18
    ```

    Do not bypass a known conflict with `CUBE_SANDBOX_NETWORK_CIDR_SKIP_CONFLICT_CHECK=1`. A network segment conflict usually manifests as a template probe timeout, an unreachable sandbox network, or an installation precheck failure.

### Obtaining and Installing the AArch64 Version

Obtain and install the CubeSandbox AArch64 version according to the following steps. Before executing the script, review the installation package source and the `install.sh` content.

1. Set the version and download the installation package from the official CubeSandbox release.

    ```bash
    export CUBE_VERSION=v0.5.1
    curl -fLO \
      "https://github.com/TencentCloud/CubeSandbox/releases/download/${CUBE_VERSION}/cube-sandbox-one-click-${CUBE_VERSION}-arm64.tar.gz"
    ```

2. Verify the SHA256 checksum of the installation package.

    Find `cube-sandbox-one-click-v0.5.1-arm64.tar.gz` in the `assets` list of the [official CubeSandbox v0.5.1 release](https://api.github.com/repos/TencentCloud/CubeSandbox/releases/tags/v0.5.1). The command below uses the value of the file's `digest` field without the `sha256:` prefix. If you change `CUBE_VERSION`, update the checksum to match the ARM64 package for that release.

    ```bash
    echo "78a49aea514532d43975b028fbd489044fadf321842076e4f6184023d1953d70  cube-sandbox-one-click-${CUBE_VERSION}-arm64.tar.gz" | sha256sum -c -
    ```

    Continue only if verification succeeds. If the checksum differs or the command fails, stop the installation. Do not extract the package or run `install.sh`.

3. Check the archive structure before extraction.

    ```bash
    tar -tzf "cube-sandbox-one-click-${CUBE_VERSION}-arm64.tar.gz" >/dev/null && echo 'archive structure checked'
    ```

    Extract the package only if the command prints `archive structure checked`. If the check fails, download the package again and repeat both checks, starting with SHA256 verification.

4. Extract the installation package.

    ```bash
    tar -xzf "cube-sandbox-one-click-${CUBE_VERSION}-arm64.tar.gz"
    ```

5. Enter the installation directory and review the installation script. Confirm that the default installation path is `/usr/local/services/cubetoolbox`, the image repository address is controlled by `MIRROR=cn`, the default sandbox network segment (`CUBE_SANDBOX_NETWORK_CIDR`) does not conflict with the current environment, and there are no unexpected external downloads or high-risk system modifications.

    ```bash
    cd "cube-sandbox-one-click-${CUBE_VERSION}-arm64"
    less install.sh
    ```

6. Perform installation and save the log.

    ```bash
    set -o pipefail
    MIRROR=cn ./install.sh 2>&1 | tee cubesandbox-install.log
    ```

    In a Chinese network, use `MIRROR=cn` to select the CubeSandbox component image. If the pull still fails, verify the Docker DNS, proxy, image repository connectivity, and remaining drive space first, and then run the installation again.

### Checking the Installation Result

After installation is complete, check the core services, listening ports, containers, and one-click deployment health status with the following steps:

1. Check the core services.

    ```bash
    systemctl list-units 'cube-*' --all --no-pager
    ```

    The CubeSandbox core units are expected to show `LOAD=loaded`, `ACTIVE=active`, and `SUB=running`. If a unit shows `failed` or `inactive`, or a core service is missing, check the corresponding unit logs.

2. Check the CubeAPI listening port.

    ```bash
    ss -lntp | grep ':3000 '
    ```

    CubeAPI is expected to listen on port 3000.

3. Check the dependency containers.

    ```bash
    docker ps -a --format 'table {{.Names}}\t{{.Status}}\t{{.Image}}'
    ```

    Confirm that the dependency containers required for single-node deployment, such as MySQL, Redis, CoreDNS, CubeProxy, and WebUI, are all in the `Up` (running) or `healthy` state. If an `Exited` container appears, use `docker logs <container_name>` for troubleshooting.

4. Execute the one-click deployment health check.

    ```bash
    /usr/local/services/cubetoolbox/scripts/one-click/quickcheck.sh
    ```

    The core services should be `active`, CubeAPI should listen on port 3000, and the health check should pass.

5. If the check fails, view the installation log and the corresponding service logs in the installation package extraction directory (`cube-sandbox-one-click-${CUBE_VERSION}-arm64`).

    ```bash
    tail -n 200 cubesandbox-install.log
    journalctl \
      -u cube-sandbox-cube-api.service \
      -u cube-sandbox-cubemaster.service \
      -u cube-sandbox-cubelet.service \
      -n 100 --no-pager
    find /data/log/Cubelet /data/log/CubeVmm -maxdepth 2 -type f -print
    ```

### Configuring the SDK Environment

Follow the steps below to install Python SDK 0.5.0, which is compatible with CubeSandbox v0.5.1, and set the API address and key used for subsequent verification.

1. Install the Python SDK.

    ```bash
    python3 -m pip install 'cubesandbox==0.5.0'
    ```

2. Check the SDK version.

    ```bash
    python3 -c 'from importlib.metadata import version; print(version("cubesandbox"))'
    ```

    The expected output is `0.5.0`.

3. Set the API address and key in the current shell. `CUBE_API_URL` is read by the `cubesandbox` Python SDK, and `E2B_API_URL` and `E2B_API_KEY` are used by `cube-bench` and the E2B-compatible APIs. If CubeAPI is not on the local machine, replace the loopback address with the actual address. In a production environment, replace the sample key with the actual key, and do not submit the key to the code repository.

    ```bash
    export CUBE_API_URL=http://127.0.0.1:3000
    export E2B_API_URL=http://127.0.0.1:3000
    export E2B_API_KEY=e2b_000000
    ```

    The environment variables are valid only in the current shell. After opening a new shell or restarting the host, set them again.

## Creating and Verifying the Template

### Creating an AArch64 Template

Create an AArch64 template according to the following steps. `cubemastercli` is installed by default in `/usr/local/services/cubetoolbox/CubeMaster/bin/cubemastercli`. In the control-node or single-node deployment mode, it is already symlinked to `/usr/local/bin/cubemastercli`, and connects by default to the CubeMaster service on the local machine at `0.0.0.0:8089` (for remote use, specify the address and port with `-a`/`-p`). When a custom image is used, the image must support AArch64, and you need to adjust `--expose-port` and `--probe` according to the actual service port of the image.

1. Set the AArch64 OCI image address. For example, for the test of the code interpreter template, `CUBE_TEMPLATE_IMAGE` can be set to `cube-sandbox-cn.tencentcloudcr.com/cube-sandbox/sandbox-code:latest` (this address is for demonstration only and is not an image that customer environments must use).

    ```bash
    export CUBE_TEMPLATE_IMAGE='<your-arm64-oci-image>'
    ```

2. Create the template. `--writable-layer-size` is a required parameter that specifies the ext4 capacity of the template writable layer (such as `1G` or `20Gi`; increase it accordingly for large images or large files). `49999` is the code execution/Jupyter service port of the example image (also used as the `--probe` HTTP readiness probe port), and `49983` is the `envd` proxy port inside the sandbox (used by the SDK to execute commands and file operations).

    ```bash
    cubemastercli tpl create-from-image \
      --image "$CUBE_TEMPLATE_IMAGE" \
      --writable-layer-size 1G \
      --expose-port 49999 \
      --expose-port 49983 \
      --probe 49999
    ```

    The command automatically generates and outputs `job_id` and `template_id`. Record these two values for use in subsequent steps.

3. Wait for the cold startup, snapshot creation, and template publishing to complete.

    ```bash
    cubemastercli tpl watch --job-id '<job-id>'
    ```

    The completion information of the `watch` command also displays `template_id`.

4. After the task is complete, use the template ID output by `create-from-image` or `watch` to check the template state.

    ```bash
    cubemastercli tpl info --template-id '<template-id output by create-from-image>'
    ```

    The template state should be `READY`, and there should be at least one replica with the state `READY`.

5. Set the template ID used for subsequent verification.

    ```bash
    export CUBE_TEMPLATE_ID='<template-id output by create-from-image>'
    ```

### Verifying Template-based Startup

The following script starts a sandbox from a template and executes Python code.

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

If the script exits without errors and outputs `kunpeng-template-start-ok`, it indicates that template startup, guest execution, and result return are all normal.

### Verifying Snapshot-based Startup

Snapshot verification covers AArch64 vGIC state saving and restoration, and is a necessary step for checking vNMI compatibility.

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

If the script exits without errors and outputs `snapshot-ok`, it indicates that snapshot creation, restoration, and state inheritance are all normal. If this step fails during the vGIC register saving or restoration, check [vNMI Compatibility Issue](#vnmi-compatibility-issue).

## Performance Benchmark Test

After the template and snapshot verification pass, refer to the official [CubeSandbox performance benchmark test](https://cubesandbox.com/blog/posts/2026-06-01-cubesandbox-perf-benchmark) method to perform additional verification in the following three scenarios:

- **Startup latency and concurrency scaling:** the latency and throughput of creating sandboxes from a template under different concurrency levels
- **Sandbox startup from a snapshot:** the total batch time of concurrently creating sandboxes from the same snapshot
- **Pause/Resume:** the time consumption of concurrently pausing and concurrently resuming sandboxes

The results in this section also serve as the baseline for the comparison before and after [performance optimization](#performance-optimization).

### Test Constraints and Metric Definitions

- The data in the official blog was measured on an x86_64 server (Intel Xeon Platinum 8255C) and cannot be used as the expected value for Kunpeng 950. This section only reuses its test scenarios and concurrency levels, and the results are based on the actual local measurements.
- The test creates, pauses, and deletes a large number of sandboxes, and the cleanup step between tests also deletes all sandboxes in the current CubeSandbox. It should only be executed on dedicated test nodes.
- Each level is executed serially in order. Do not run multiple tests simultaneously. When comparing different versions or configurations, use the same template, concurrency level, and request count or rounds, and keep the server load consistent; otherwise the results cannot be directly compared.
- The latency unit is ms, and the meaning of each metric is as follows:
    - `avg`, `min`, `max`, `p95`, `p99`: the average, minimum, maximum, 95th percentile, and 99th percentile values of multiple requests or multiple rounds of tests, respectively.
    - `wall`: the end-to-end time from sending the first request to completing the last request in a batch of concurrent operations.
    - Amortized time: `wall` divided by the number of operations in the batch, that is, `per_avg`, `per_pause`, and `per_resume` in the script output.
    - Throughput: the number of sandboxes successfully created per second as counted by cube-bench.

### Test Preparation

1. Obtain the CubeSandbox v0.7.1 source code. The test tool and test scripts are all obtained from this source code. Download from GitHub is preferred.

    ```bash
    git clone --depth 1 --branch v0.7.1 \
      https://github.com/TencentCloud/CubeSandbox.git CubeSandbox
    ```

    If GitHub cannot be accessed, use the CubeSandbox official CNB mirror repository. The `v0.7.1` tags of the two repositories point to the same source code commit.

    ```bash
    git clone --depth 1 --branch v0.7.1 \
      https://cnb.cool/CubeSandbox/CubeSandbox.git CubeSandbox
    ```

    The test environment still uses CubeSandbox v0.5.1. Only the test tool in the v0.7.1 source code is used here, for the following reasons:

    - The cube-bench in v0.5.1 performs warm-up only after the timing starts, so the warm-up time is counted into the total test time, resulting in lower throughput. v0.7.1 has moved the warm-up to before the timing starts.
    - The cube-bench in v0.7.1 sends the same creation requests as v0.5.1 under the default network policy (`--network-policy none`), so it can be used to test the v0.5.1 environment. Do not use the `rules` policy, which attaches network rules to the creation requests and does not belong to the test scenarios in this section.
    - The `bench_create_concurrency.py` and `bench_pause_resume_concurrency.py` used subsequently have the same content in v0.5.1 and v0.7.1.

2. Confirm that the Go version is 1.25.0 or later, and then build cube-bench. All subsequent commands in this section are executed in the root directory of the `CubeSandbox` source code.

    ```bash
    go version
    cd CubeSandbox
    make -C examples/cube-bench
    ```

    The expected output is `Built: bin/cube-bench`. Do not use cube-bench built from the v0.5.1 source code; otherwise the throughput will be lower because the warm-up time is counted.

3. Check the environment variables required by the test.

    ```bash
    env | grep -E '^(CUBE_API_URL|E2B_API_URL|E2B_API_KEY|CUBE_TEMPLATE_ID)='
    ```

    All four variables are expected to be printed. If any is missing, set the API address and key according to [Configuring the SDK Environment](#configuring-the-sdk-environment), and set `CUBE_TEMPLATE_ID` to the template ID obtained in [Creating an AArch64 Template](#creating-an-aarch64-template). The settings need to be performed again if a new shell is opened or the host machine is restarted.

4. Confirm that the Cubelet quota meets the highest concurrency level. The dynamic configuration actually loaded by Cubelet defaults to `/usr/local/services/cubetoolbox/Cubelet/dynamicconf/conf.yaml`, where the fields of `host.quota` are defined as follows:

    - `mcpu_limit`: an integer, in millicores (mCPU; for example `1000` indicates 1 core); `0` indicates that the node quota is automatically calculated based on the host machine CPUs.
    - `mem_limit`: a Kubernetes Quantity format string (for example, `"64Gi"` and `"65536Mi"`); an empty string `""` indicates that the node quota is automatically calculated based on the host machine memory.
    - `mvm_limit`: an integer indicating the maximum number of MicroVMs; `0` indicates that the default value is used.
    - `creation_concurrent_num`: a non-negative integer indicating the maximum creation concurrency; `0` indicates that the default value is used.

    When creation fails at a high concurrency level due to insufficient quota, adjust the above configuration items together. Do not overwrite the entire configuration file.

    ```yaml
    host:
      quota:
        mcpu_limit: 0
        mem_limit: ""
        mvm_limit: 0
        creation_concurrent_num: 0
    ```

    After modification, restart Cubelet and confirm that the service is in the `active` state.

    ```bash
    systemctl restart cube-sandbox-cubelet.service
    systemctl is-active cube-sandbox-cubelet.service
    ```

5. After the test at each concurrency level is complete, delete all sandboxes in the current CubeSandbox (including instances not created by this test; this should only be executed on dedicated test nodes).

    ```bash
    python3 - <<'PY'
    from cubesandbox import Sandbox

    for item in Sandbox.list():
        Sandbox.connect(item["sandboxID"]).kill()
    print("remaining:", len(Sandbox.list()))
    PY
    ```

    The expected output is `remaining: 0`.

### Startup Latency and Concurrency Scaling

This scenario uses the `create-only` mode of cube-bench to measure the latency from calling `POST /sandboxes` to create sandboxes with a specified template to the sandboxes entering the running state. Perform tests in order according to the following levels, with three warm-up rounds for each level. The warm-up results are not counted in the statistics.

**Table 2** Startup latency test levels

| Concurrency Count | Total Request Count |
| --- | --- |
| 1 | 20 |
| 10 | 200 |
| 20 | 300 |
| 50 | 500 |

The following commands use the concurrency count 50 as an example. For other levels, modify only `--concurrency`, `--total`, and `--output`.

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

The `create-only` mode does not delete the sandboxes created by the test. After a level is tested, execute step 5 in [Test Preparation](#test-preparation) to clean up the sandboxes before testing the next level.

Record the success rate, `avg`, `min`, `p95`, `p99`, `max`, and throughput of each level. The success rate should be 100%. When there are failed requests, first troubleshoot the failure based on the JSON report and Cubelet logs. The latency data of that level cannot be used directly.

### Sandbox Startup from a Snapshot

This scenario uses the `bench_create_concurrency.py` script: first create a sandbox from a template and create a snapshot, perform one warm-up restoration, then concurrently create a specified number of sandboxes from the snapshot in each round, and count the total wall time and amortized time of the batch. After each round, delete the sandboxes created in that round. After all rounds are completed, delete the snapshot.

Perform tests in order with concurrency counts 1, 10, 20, and 50, measuring 3 rounds for each concurrency level.

```bash
python3 examples/snapshot-rollback-clone/bench_create_concurrency.py -c 1 -n 3
python3 examples/snapshot-rollback-clone/bench_create_concurrency.py -c 10 -n 3 --no-header
python3 examples/snapshot-rollback-clone/bench_create_concurrency.py -c 20 -n 3 --no-header
python3 examples/snapshot-rollback-clone/bench_create_concurrency.py -c 50 -n 3 --no-header
```

`-c` is the concurrency count and `-n` is the number of measurement rounds. The output columns are, in order, the concurrency count, the number of sandboxes per round, the number of rounds, `avg`, `min`, `p95`, and `max` of wall, and the amortized time `per_avg`. When the script exits abnormally, execute step 5 in [Test Preparation](#test-preparation) to clean up the residual sandboxes, and check whether the snapshot remains.

### Pause/Resume Concurrency Time Consumption

This scenario uses the `bench_pause_resume_concurrency.py` script: each round first creates a specified number of sandboxes, executes pause concurrently, executes resume concurrently, separately collects the wall time and amortized time of the two types of operations, and finally deletes these sandboxes. The script first executes one warm-up round, but the warm-up result is not counted in the statistics.

Perform tests in order with concurrency counts 1, 5, and 10, measuring 5 rounds for each concurrency level.

```bash
python3 examples/snapshot-rollback-clone/bench_pause_resume_concurrency.py -c 1 -n 5
python3 examples/snapshot-rollback-clone/bench_pause_resume_concurrency.py -c 5 -n 5 --no-header
python3 examples/snapshot-rollback-clone/bench_pause_resume_concurrency.py -c 10 -n 5 --no-header
```

The output columns are, in order, the concurrency count, the number of rounds, the `avg`, `min`, `p95`, `max`, and amortized time `per_pause` of pause, and the `avg`, `min`, `p95`, `max`, and amortized time `per_resume` of resume.

The pause operation in CubeSandbox v0.5.1 uses full memory copy to write all anonymous memory of the sandbox to persistent storage, so the time consumption is related to the sandbox memory size. When comparing different templates, you should also record the memory specifications of the templates.

## Performance Optimization

This section introduces the optional CubeSandbox performance optimizations on the Kunpeng processor. None of the optimization items is a prerequisite for deploying CubeSandbox, and the actual benefit depends on the target version, concurrency scale, and actual bottleneck.

Optimizations are divided into the following two categories, with different delivery and rollback methods, and should be evaluated in groups:

- **Host kernel optimization:** Delivered with the host kernel build and installation, and cannot be obtained by only upgrading the CubeSandbox component.
- **CubeSandbox user-space optimization:** Delivered with the CubeSandbox component build and installation. Some optimizations take effect only after the template is rebuilt.

Evaluation in the following order is recommended:

1. Collect baseline data before optimization according to [Performance Benchmark Test](#performance-benchmark-test).
2. Select optimization items from [Host Kernel Optimization](#host-kernel-optimization) or [CubeSandbox User-Space Optimization](#cubesandbox-user-space-optimization) based on the bottleneck, with only one group of changes introduced at a time.
3. If the CubeSandbox user-space patches are selected, apply the patches and build the offline installation package or a single-component binary according to [CubeSandbox Patch Application and Build](#cubesandbox-patch-application-and-build); then complete the deployment according to [Patch Delivery and Effect Verification](#patch-delivery-and-effect-verification) and confirm that the actual running path has taken effect.
4. Use the same parameters to retest and verify the benefit according to [Performance Benchmark Test](#performance-benchmark-test); if an exception or performance rollback occurs, roll back the corresponding changes according to [CubeSandbox Uninstallation and Rollback](#cubesandbox-uninstallation-and-rollback).

For each optimization item, the mechanism, configuration and verification, and usage boundaries are described in order. The patch acquisition and merge status of each optimization item are shown in the index table. Marking a version as adapted does not mean that the version includes the function by default, nor that operational acceptance has been completed.

### Host Kernel Optimization

The following patches all act on the host kernel and do not change the CubeSandbox APIs, template format, or daily operation method. Before the patches are applied, the OS or kernel maintainer should verify the target kernel baseline, hardware capability, and existing equivalent implementation.

**Table 3** Host kernel optimization patch index

| Patch | Linux Mainline Merge Status | Patch Acquisition | Targeted Bottleneck |
| --- | --- | --- | --- |
| [KVM irqbypass XArray Optimization](#kvm-irqbypass-xarray-optimization) | Merged, since Linux v6.17 | [BoostKit Linux 6.6 irqbypass XArray patch](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/irqbypass/%5Birqbypass%5Dkvm-irqbypass-xarray-v2.patch) | Linked-list traversal and lock holding during irqbypass registration and deregistration when a large number of sandboxes are created or restored concurrently |
| [TLBI Targeted Invalidation](#tlbi-targeted-invalidation) | Not merged | [BoostKit cloud-virtual !62: TLBI targeted invalidation patch](https://gitcode.com/boostkit/cloud-virtual/merge_requests/62) | TLB invalidation broadcast scope for host Stage-1 and KVM Stage-2 mappings |
| [fork/exec FD Traversal Prefetch](#forkexec-fd-traversal-prefetch) | Not merged | [BoostKit cloud-virtual !63: fork/exec FD traversal prefetch patch](https://gitcode.com/boostkit/cloud-virtual/merge_requests/63) | Cache access when fork/exec traverses a large number of FDs |

The two patches that are not merged into the Linux mainline are both located in the `br-26.3.0-dev` branch of the BoostKit cloud-virtual repository. They can be obtained from the corresponding links in **Table 3** and applied to the `OLK-6.6` kernel source code (this does not mean that the distribution includes the corresponding optimization by default).

> **Host kernel patch application and build overview:** When applying the above kernel patches on an openEuler 24.03 LTS SP3 (OLK-6.6) host machine, use the following general steps to perform the build and retain the original kernel rollback boot entry:
>
> 1. Obtain the `OLK-6.6` kernel source code that matches the current host machine version (for example, check out the corresponding branch or baseline commit from the openEuler kernel repository), and copy the current kernel configuration to the source code root directory: `cp "/boot/config-$(uname -r)" .config`.
> 2. Obtain the target patch files from the corresponding repository in **Table 3**, and apply them to the kernel source code in numbered order using `git am <patch>` or `patch -p1 < <patch>`.
> 3. When applying the TLBI targeted invalidation patch, use `./scripts/config --enable CONFIG_KVM_ARM_DIRECT_TLBI --enable CONFIG_ARM64_TLBI_IPI` to enable the compilation options, and then execute `make olddefconfig`.
> 4. Execute `make -j"$(nproc)" Image modules && make modules_install && make install` to install the new kernel. Confirm that `/boot/grub2/grub.cfg` (or the UEFI path `/boot/efi/EFI/openEuler/grub.cfg`) still retains the original kernel boot entry, restart the OS and enter the new kernel, and then execute `uname -r` to confirm the kernel version.

#### KVM irqbypass XArray Optimization

The original KVM irqbypass implementation uses a global linked list to store producers and consumers. When an object is registered or deregistered, it is necessary to traverse the linked list under the protection of the same mutex and match objects based on the shared token; as the number of objects increases, the traversal and lock-holding overhead increases accordingly, which manifests as host lock waiting when a large number of sandboxes are created or restored concurrently. This patch uses XArray to store producers and consumers separately, and uses the shared token as the index, directly looking up the matching object during registration and directly deleting the corresponding item during deregistration. This reduces linear traversal and lock-holding time. The patch does not change the existing callback relationships or external interfaces. This optimization has been merged into Linux v6.17 ([Linux v6.17 irqbypass XArray commit](https://git.kernel.org/pub/scm/linux/kernel/git/torvalds/linux.git/commit/?id=8394b32faecd9c63b3c436e78e62519e9548e530)); for Linux 6.6 kernels that do not yet include this optimization, the [BoostKit Linux 6.6 irqbypass XArray patch](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/irqbypass/%5Birqbypass%5Dkvm-irqbypass-xarray-v2.patch) can be applied directly. For the patch application method, refer to the [openEuler irqbypass XArray application reference PR](https://gitcode.com/openeuler/kernel/pull/26321).

> **Kunpeng processor test result:** In a test on a single Kunpeng processor node with a concurrency count of 50 and a cumulative total of 500 sandboxes started, after this optimization is used, the recorded sandbox startup latency decreased from about 1.1s to about 200 ms, a reduction of about 82%. This result is only a reference for tests with the same parameters and does not mean that all environments can obtain a fixed benefit.

- **Configuration and verification:** No new configuration item is added, and the patch takes effect with the kernel after being applied. During verification, confirm that the running kernel contains this optimization (Linux v6.17 and later include it by default; for openEuler/OLK-6.6, check the kernel version, source code commit, or kernel package change log), and use the level with a concurrency count of 50 and a total request count of 500 in [Startup Latency and Concurrency Scaling](#startup-latency-and-concurrency-scaling) to compare the data before and after optimization.

    ```bash
    # 1. Confirm the currently running kernel version, and check in the build source directory or kernel package log that the irqbypass patch has been applied.
    uname -r
    rpm -q --changelog "kernel-$(uname -r)" 2>/dev/null | grep -i irqbypass | head -n 5 || true
    # For a self-compiled kernel from source, execute the following command in the kernel source directory:
    # git log --grep='irqbypass' --oneline -n 5

    # 2. Use the same level as the above test result (concurrency count of 50 and request count of 500) to compare the startup latency before and after optimization.
    ./examples/cube-bench/bin/cube-bench \
      --api-url "$E2B_API_URL" \
      --api-key "$E2B_API_KEY" \
      --template "$CUBE_TEMPLATE_ID" \
      --concurrency 50 --total 500 --warmup 3 --mode create-only --no-tui
    ```

- **Usage boundaries:** The actual benefit depends on the concurrency scale and bottlenecks such as CPU, storage, network, and scheduling. In low-concurrency scenarios or when irqbypass is not the main hotspot, performance may not change significantly.

#### TLBI Targeted Invalidation

When a large number of small sandboxes run on a multi-core host machine, both the user ASID invalidation of host machine processes and KVM Stage-2 invalidation are broadcast to all CPUs through TLBI, and the CPUs that are running guests also bear this overhead. This optimization is not merged into the Linux mainline and consists of two parts with a total of 6 patches (located in the `kernel/kernel-6.6.0/sandbox_opt/` directory of [BoostKit cloud-virtual !62: TLBI targeted invalidation patch](https://gitcode.com/boostkit/cloud-virtual/merge_requests/62), and must be applied in numbered order), which respectively narrow the scope of these two types of invalidation.

- **KVM Stage-2 targeted invalidation (patches 0001 to 0005):** Instead of remote TLB flushing, Stage-2 page-table break-before-make, unmapping, and deferred range flushing, a `KVM_REQ_TLB_FLUSH` request is sent to the vCPUs of the VM, and each vCPU performs local invalidation before re-entering the guest. In addition, vCPU migration is tracked per physical CPU to prevent stale table entries after migration.
- **Host Stage-1 targeted invalidation (patch 0006):** `mm_cpumask()` is always tracked. Once enabled, the user ASID range, page, and mm invalidation are changed to send IPIs to the CPUs that have used the mm, and local TLBI is performed on the target CPUs.

**Configuration and verification**

Both parts require enabling the compilation option and the runtime switch simultaneously, which are disabled by default; being compiled into the kernel does not mean they are enabled. Both are applicable only to VHE host kernels and cannot be used for guest kernels.

> **NOTE:**
>
> - Enabling `CONFIG_KVM_ARM_DIRECT_TLBI` changes the internal KVM structure and does not belong to a stable kABI build. Before patch application, the kernel maintainer should confirm compatibility with the distribution and third-party modules.
> - `0x80` in `arm64_tlbi_ipi.flags` is a negative test bit that intentionally breaks the normal invalidation behavior and **must not be used for deployment configuration**; it is also not recommended that unknown mode bits or no target count upper limit (`max_targets=0`) be used as general tuning settings.

```text
CONFIG_KVM_ARM_DIRECT_TLBI=y
CONFIG_ARM64_TLBI_IPI=y
```

Confirm that the running host kernel has enabled the above compilation options:

```bash
grep -E 'CONFIG_(KVM_ARM_DIRECT_TLBI|ARM64_TLBI_IPI)=' "/boot/config-$(uname -r)" 2>/dev/null || zgrep -E 'CONFIG_(KVM_ARM_DIRECT_TLBI|ARM64_TLBI_IPI)=' /proc/config.gz
```

The runtime parameters and recommended settings are as follows. They can be adjusted dynamically through sysfs, or set persistently through kernel boot parameters (recommended configuration: `kvm.direct_tlbi=1 arm64_tlbi_ipi.flags=31`).

**Table 4** TLBI targeted invalidation runtime parameters

| Parameter | Default Value | Recommended Value | Meaning |
| --- | --- | --- | --- |
| kvm.direct_tlbi | `N` | `1` | KVM Stage-2 targeted invalidation switch. Write `1` (equivalent to `Y`) to enable it. It can be switched at runtime through `/sys/module/kvm/parameters/direct_tlbi`, and after switching, it applies to subsequent invalidations of existing VMs; enabling it on a non-VHE host will fail. |
| arm64_tlbi_ipi.flags | `0` | `31` | Host IPI targeted invalidation mode bitmask (default `0` indicates disabled). The normal mode bits are `0x1` range, `0x2` page, `0x4` switch, `0x8` mm, and `0x10` lazy; the recommended value `31` (that is, hexadecimal `0x1f`) indicates enabling the above five normal mode bits simultaneously. The equivalent startup parameter `disable_tlbflush_is=range,page,switch,mm,lazy` can also be used. |
| arm64_tlbi_ipi.max_targets | `16` | `16` | Falls back to broadcast when the number of host target CPUs exceeds the upper limit; you are advised to keep the default value `16`, and `0` indicates no upper limit. |
| arm64_tlbi_ipi.stats | `N` | Enable it on demand. | Host path statistics switch; during the verification phase, write `1` (equivalent to `Y`) to enable it. After it is enabled, the request count, target CPU count, and various fallback counts can be read from `arm64_tlbi_ipi.report`. |

Enable the runtime switches through sysfs according to the recommended parameters and verify the actual effective status and host IPI count (writing `direct_tlbi` on a non-VHE host will fail with an output of `direct_tlbi requires VHE` in `dmesg`):

```bash
# Enable the function with recommended parameters: direct_tlbi=1, flags=31 (i.e. 0x1f).
echo 1 > /sys/module/kvm/parameters/direct_tlbi
echo 31 > /sys/module/arm64_tlbi_ipi/parameters/flags
# Enable the statistics switch on demand during the verification phase.
echo 1 > /sys/module/arm64_tlbi_ipi/parameters/stats

cat /sys/module/kvm/parameters/direct_tlbi
cat /sys/module/arm64_tlbi_ipi/parameters/flags
cat /sys/module/arm64_tlbi_ipi/parameters/report
```

It is expected that `direct_tlbi` reads back as `Y` and `flags` reads back as `31` (corresponding to hexadecimal `0x1f`). If the settings need to remain effective after a restart, use `grubby` to persistently write the startup parameters into the host kernel boot entry.

```bash
grubby --update-kernel=DEFAULT --args="kvm.direct_tlbi=1 arm64_tlbi_ipi.flags=31"
grubby --info=DEFAULT | grep '^args='
```

After restarting the host, check that the kernel boot parameters are consistent with the corresponding sysfs node contents to confirm that the TLBI parameters have been enabled successfully.

```bash
cat /proc/cmdline
cat /sys/module/arm64_tlbi_ipi/parameters/flags
cat /sys/module/kvm/parameters/direct_tlbi
```

It is expected that `/proc/cmdline` includes `kvm.direct_tlbi=1` and `arm64_tlbi_ipi.flags=31`, and that `flags` reads back as `31` and `direct_tlbi` reads back as `Y` (consistent with the settings in `cmdline`).

After the host path is enabled, `arm64_tlbi_ipi.stats` can be enabled simultaneously. Under a test workload, check whether counters such as `targets` and `fallback` in `/sys/module/arm64_tlbi_ipi/parameters/report` increase, to confirm that the IPI path is actually being used. The KVM path has no statistics counters. You can only confirm the parameter values and evaluate the effect through [Performance Benchmark Test](#performance-benchmark-test).

**Usage boundaries**

- The KVM path keeps broadcast in nVHE, Realm, and pKVM VMs, as well as in scenarios where the caller cannot wait. Once a VM has a passthrough (VFIO) device attached, broadcast is used for the rest of its lifecycle, to prevent device DMA from accessing freed pages when Stage-2 is shared with the SMMU. Callers holding spinlocks (TLBID, HiSilicon DVMBM) also keep broadcast.
- The host path falls back to broadcast when the number of target CPUs exceeds the upper limit, when interrupts are disabled, or for invalidation of kernel address space. Once enabled, it does not guarantee that all invalidations take the IPI path. Systems supporting FEAT_TLBID directly use the original TLBIP path, and the host path does not take effect.
- Disabling the runtime switch only stops targeted invalidation; kernel compile-time changes such as `mm_cpumask()` tracking are still retained.

#### fork/exec FD Traversal Prefetch

This patch, when `dup_fd()` and `do_close_on_exec()` traverse FDs, prefetches the cache line containing the `struct file` reference count four descriptors ahead, so that fetching overlaps with the current processing while retaining the original RCU pointer access method. It targets the fork/exec path of processes holding a large number of FDs. To obtain the patch, see [BoostKit cloud-virtual !63: fork/exec FD traversal prefetch patch](https://gitcode.com/boostkit/cloud-virtual/merge_requests/63).

> **Test result:** In CubeSandbox high-density sandbox startup tests (for example, concurrency 50 with 500 requests, and concurrency 100 with 800 requests), this patch provides an optimization effect of more than 10%. This result only serves as a reference for similar tests and does not mean that all environments can obtain a fixed benefit.

- **Configuration and verification:** No new Cubelet configuration is added, and there is no independent runtime switch. After the patch is applied, it executes along the corresponding kernel path. During verification, confirm that the currently running kernel is the build version with this patch applied, and compare the startup latency before and after optimization in high-concurrency startup scenarios.

    ```bash
    # 1. Confirm that the running kernel version is the new kernel with the patch applied (for a self-compiled kernel, check the fs/file.c commit in the source directory).
    uname -r
    # Execute the following command in the kernel source directory: git log -n 5 --oneline fs/file.c

    # 2. Compare the startup latency before and after optimization at a high concurrency level.
    ./examples/cube-bench/bin/cube-bench \
      --api-url "$E2B_API_URL" \
      --api-key "$E2B_API_KEY" \
      --template "$CUBE_TEMPLATE_ID" \
      --concurrency 50 --total 500 --warmup 3 --mode create-only --no-tui
    ```

- **Usage boundaries:** This optimization targets CPU cache access of kernel FD objects. It is **not pre-reading or pre-writing of template memory files**, nor does it pre-expand the Cubelet FD table. When no large-scale FD traversal occurs, a fixed benefit should not be expected.

### CubeSandbox User-Space Optimization

The following optimizations are delivered with the CubeSandbox component and are carried by the `v0.7.1` branch of [BoostKit/CubeSandbox](https://gitcode.com/boostkit/CubeSandbox). This branch is based on the community v0.7.1 release (`31d911e`), on which optimization patches for Kunpeng are merged; the functions in the branch are not equivalent to the default behavior of the official community v0.7.1 release. `Merged` in the table only means that the item has entered the corresponding branch, and does not mean that operational acceptance has been completed; the actual merge status is subject to the latest record in the repository.

**Table 5** User-space optimization item index

| Optimization Item | Targeted Bottleneck | BoostKit v0.7.1 Branch | Community Upstream |
| --- | --- | --- | --- |
| [Console Output Path (hvc0)](#console-output-path-hvc0) | Normal console output continuously triggers UART emulation overhead | Merged, [!21](https://gitcode.com/boostkit/CubeSandbox/merge_requests/21) | Merged into `master`, [community PR #1992: AArch64 uses virtio-console](https://github.com/TencentCloud/CubeSandbox/pull/1992) |
| [Queue Notification Loss Compensation (vsock Timeout)](#queue-notification-loss-compensation-vsock-timeout) | After a queue notification is lost, the only option is to wait for the next kick | Pending merge, [!14](https://gitcode.com/boostkit/CubeSandbox/merge_requests/14) | Not merged |
| [Firecracker MMDS Probing Skipping (`-isnotfc` Option of `envd`)](#firecracker-mmds-probing-skipping-isnotfc-option-of-envd) | In a privatized environment, `envd` accessing a nonexistent MMDS causes `/init` timeout latency | Included with the v0.7.1 baseline | Merged, [community PR #1232: envd appends -isnotfc by default to skip MMDS probing](https://github.com/TencentCloud/CubeSandbox/pull/1232) (included by default since v0.7.0) |

The tested environment of this guide is v0.5.1. When using the above user-space optimizations, pay attention to the version adaptation boundaries:

- `envd -isnotfc` is a native parameter of `envd`. It can be enabled in the v0.5.1 template image by directly appending it in the entry script (base images based on `cube-entrypoint.sh` can also pass it through via `ENVD_EXTRA_ARGS`).
- The `hvc0` and `vsock` timeout compensation correspond to the same file paths in the v0.5.1 source code (`CubeShim/shim/src/hypervisor/config.rs` and `hypervisor/virtio-devices/src/vsock/device.rs`). When porting them to v0.5.1, manually check the context differences and recompile `CubeShim` before verification.
- If you directly switch to the BoostKit v0.7.1 branch for whole-package build and deployment, you need to adapt to the v0.7.1 changes accordingly (for example, the network runtime has been merged into `Cubelet`, there is no independent `network-agent` service, you need to upgrade the matching Python SDK and rebuild the template according to [Creating an AArch64 Template](#creating-an-aarch64-template), and mixing with v0.5.1 historical templates is not recommended). Other features in the BoostKit v0.7.1 branch that are not yet merged or are still under development are outside the scope of this guide.

#### Console Output Path (hvc0)

CubeSandbox uses UART emulation to carry the guest console by default. Common console output continuously triggers UART emulation overhead, affecting the cold startup and template creation paths. The hvc0 patch (merged into the BoostKit v0.7.1 branch [!21](https://gitcode.com/boostkit/CubeSandbox/merge_requests/21) and the community mainline [community PR #1992: ARM64 uses virtio-console](https://github.com/TencentCloud/CubeSandbox/pull/1992)) switches the console to virtio-console, and the kernel parameter uses `console=hvc0` by default to reduce this overhead.

- **Configuration and verification:** The guest image must support virtio-console. After updating Shim and rebuilding the template according to [Creating an AArch64 Template](#creating-an-aarch64-template) to start a new sandbox, read back the guest kernel command line on the compute node through `cubecli exec` (or `cube-runtime login <sandbox-id>`) to confirm that the console has been switched to `hvc0`, and then compare the startup latency under the same template and the same concurrency:

    ```bash
    cubecli cubebox ls
    cubecli exec <sandbox-id> -- cat /proc/cmdline
    ```

    The output is expected to include `console=hvc0` (`console=ttyAMA0,115200` before the patch is applied).

- **Usage boundaries:** It only affects new cold starts and rebuilt templates. Restoring existing templates will not automatically switch the console.

#### Queue Notification Loss Compensation (vsock Timeout)

The VMM TX/RX queues rely on the peer kick to make progress. Once a notification is lost, the only option is to wait for the next kick in the original implementation, which manifests as occasional long-tail latency. The timeout compensation (corresponding to the BoostKit v0.7.1 branch [!14](https://gitcode.com/boostkit/CubeSandbox/merge_requests/14)) actively reprocesses the TX/RX queues after a fixed timeout, turning an indefinite wait into a bounded delay. When porting, include the subsequent correctness fixes of this patch; do not take only the early commits.

- **Configuration method:** A fixed 20 ms epoll timeout is used, with no runtime switch. It takes effect after the patch is applied and recompiled to replace `CubeShim`.
- **Usage boundaries:** 20 ms is not a startup-latency commitment. Enabling it adds periodic wakeups, and this overhead must also be counted in idle scenarios. When concurrency is low and queue notifications are stable, the benefit is usually not notable.

#### Firecracker MMDS Probing Skipping (`-isnotfc` Option of `envd`)<a id="firecracker-mmds-probing-skipping-isnotfc-option-of-envd"></a>

CubeSandbox implements `cube-hypervisor` based on RustVMM and KVM and does not use Firecracker. However, `envd` (derived from `e2b-dev/infra`) in the template image runs in Firecracker mode by default, and during the initialization (`/init`) phase it attempts to query metadata from the Firecracker MMDS address `169.254.169.254` and enable the corresponding HTTP log reporting logic. On privatized deployments or non-public-cloud bare metal nodes such as openEuler, guest access to `169.254.169.254` often does not immediately return a connection rejection; instead, it enters a timeout wait of several seconds to about 10s, which significantly increases the `/init` time consumption of `envd` and may even exceed Cubelet's initialization timeout budget. This causes sandbox creation with environment variables to fail.

Passing the `-isnotfc` option when starting `envd` explicitly declares that the runtime environment is not Firecracker, skips the MMDS probing of `169.254.169.254` and the related initialization wait, and eliminates this invalid network timeout overhead.

- **Configuration and verification:** Select one of the following configuration methods based on how the template image is built. After configuration, you must rebuild the image and rebuild the template:
    - **Use the CubeSandbox base image (`docker/cube-entrypoint.sh`):** `docker/cube-entrypoint.sh` of the CubeSandbox base image supports reading `ENVD_EXTRA_ARGS` and passing it through to `envd`. v0.7.0 and later versions already include [community PR #1232: envd appends -isnotfc by default to skip MMDS probing](https://github.com/TencentCloud/CubeSandbox/pull/1232), and `-isnotfc` is automatically appended when it is not included. The v0.5.1 base image does not append it automatically; you can rebuild the base image after merging this PR, or explicitly set the environment variable in a Dockerfile that retains `cube-entrypoint.sh` as the container entrypoint.

      ```dockerfile
      ENV ENVD_EXTRA_ARGS="-isnotfc"
      ```

      If the image customizes or overrides `ENTRYPOINT` and no longer goes through `cube-entrypoint.sh`, the above environment variable will not take effect, and you must use the custom startup script method below.

    - **Use the custom startup script or start `envd` directly:** Explicitly append the `-isnotfc` parameter in the startup command or `ENTRYPOINT`.

      ```bash
      /usr/bin/envd -port 49983 -isnotfc >/var/log/envd.log 2>&1 &
      ```

      When using `envd` directly as the container entrypoint, use the following in the Dockerfile:

      ```dockerfile
      ENTRYPOINT ["/usr/bin/envd", "-isnotfc"]
      ```

    - **Effect verification:** After rebuilding the image, generating a new template according to [Creating an AArch64 Template](#creating-an-aarch64-template), and starting the target sandbox, on the compute node where the sandbox resides, use `cubecli exec` to enter the sandbox container and execute commands to verify that `-isnotfc` has taken effect:

      ```bash
      # 1. View the running sandbox ID on the local machine (for multi-node deployment, first execute cubemastercli info --sandboxid <sandbox-id> on the control node to locate the node)
      cubecli cubebox ls

      # 2. Execute the command once in non-interactive mode (use -- to separate the command parameters in the container)
      cubecli exec <sandbox-id> -- sh -c "ps -ef | grep '[e]nvd'; tail -n 20 /var/log/envd.log 2>/dev/null || true"

      # 3. Or interactively enter the sandbox container shell
      cubecli exec -it <sandbox-id> bash
      ```

      After interactively entering the sandbox container, you can execute the following commands to confirm each item:

      ```bash
      # Confirm that the envd startup command line includes -isnotfc
      ps -ef | grep '[e]nvd'

      # View the envd runtime log (default path /var/log/envd.log), and confirm there is no timeout error for accessing 169.254.169.254
      tail -n 30 /var/log/envd.log

      # Optional comparison: confirm that on the privatized node, guest access to 169.254.169.254 still times out, proving that the result is caused by -isnotfc skipping the probe rather than by external network changes
      curl -v -m 3 http://169.254.169.254/ || true
      ```

      The expected `ps -ef` output shows that the `envd` command line includes `-isnotfc`. On privatized/openEuler nodes, creating a sandbox with `env_vars` no longer incurs the approximately 10s MMDS probing wait or `/init` timeout failure.

      > **NOTE:** `cubecli exec` enters the sandbox container/rootfs view, which is suitable for troubleshooting the `envd` process, logs, and environment variables in the container. If you need to check guest kernel parameters from the underlying MicroVM view (such as verifying `/proc/cmdline` at `hvc0`) or guest network interfaces, execute `cube-runtime login <sandbox-id>` on the compute node to log in to the guest debug console.
- **Usage boundaries:** This optimization applies to the `envd` startup parameters in the template image (`-isnotfc` is an option natively supported by `envd`; the community has enabled it by default in the entry script since v0.7.0, and the v0.5.1 template image can be configured directly using the above method). It takes effect only on templates that have been updated and rebuilt; upgrading only the host machine CubeSandbox component will not modify existing templates. `-isnotfc` only skips Firecracker MMDS probing, does not change the host machine or guest network routes, and cannot resolve other `/init` timeouts caused by non-MMDS reasons.

### CubeSandbox Patch Application and Build

After applying the CubeSandbox user-space patches, complete the compilation uniformly through the `builder` container image (`cube-sandbox-builder:ubuntu2004`) provided with the repository, to ensure that the Go, Rust, protobuf, libseccomp, and eBPF toolchain versions are consistent with the community. The first two sections of this chapter are common prerequisite steps. After completion, choose either "Method 1" or "Method 2" according to the deployment requirement.

> **Prerequisites and backup notes:**
>
> - The CubeSandbox build toolchain performs **native compilation** according to the build machine architecture and does not perform cross-architecture compilation. Perform operations on an AArch64 (`aarch64`) build machine consistent with the target node (8 or more CPU cores and 16 GiB or more memory are recommended, with sufficient drive space reserved), and confirm in advance that Docker and `make` are available.
> - Before replacing or reinstalling components, back up the original binaries, configuration, and template dependencies on the target node, and record the source code commit, patch set, `builder` image digest, and artifact SHA256 for verification and rollback.

#### Obtaining the Source Code and Applying Patches

1. Obtain the CubeSandbox source code of the target version. If you need to build directly based on the BoostKit optimization branch, clone the `v0.7.1` branch of [BoostKit/CubeSandbox](https://gitcode.com/boostkit/CubeSandbox); if you need to apply individual patches on demand on a community-specified version (such as `v0.5.1` or `v0.7.1`), clone the corresponding tag of the community repository (when GitHub is unreachable, use the Git address corresponding to the [official CubeSandbox CNB mirror](https://cnb.cool/CubeSandbox/CubeSandbox)).

    ```bash
    # Method A: Obtain the community source code of a specified version (take v0.5.1 as an example; if v0.7.1 is needed, replace the tag with v0.7.1)
    git clone --branch v0.5.1 https://github.com/TencentCloud/CubeSandbox.git CubeSandbox
    cd CubeSandbox
    git checkout -b local-opt-v0.5.1

    # Method B: Directly obtain the BoostKit v0.7.1 optimization branch
    # git clone --branch v0.7.1 https://gitcode.com/boostkit/CubeSandbox.git CubeSandbox
    # cd CubeSandbox
    ```

2. Apply the required user-space patches. Select `git am`/`git apply` or `git cherry-pick` according to the patch delivery form.

    ```bash
    # Case 1: Apply the exported standard patch file (retain the commit records)
    git am /path/to/0001-perf-patch.patch

    # Or apply only the patch to the working area (applicable to diff files in non-mailbox format)
    # git apply --check /path/to/patch.diff && git apply /path/to/patch.diff

    # Case 2: Cherry-pick by commit from the added BoostKit or community remote end
    # git remote add boostkit https://gitcode.com/boostkit/CubeSandbox.git
    # git fetch boostkit v0.7.1
    # git cherry-pick <commit-sha>
    ```

    If conflicts occur during cross-version porting (for example, applying a patch from `v0.7.1` to `v0.5.1`), manually resolve the conflicts according to the code structure of the target version, then execute `git am --continue` or `git cherry-pick --continue`, and confirm that the working area and merged commits are accurate through `git status` and `git log -n 5 --oneline`.

    > **NOTE:** If only the `envd -isnotfc` configuration of the template image layer is adjusted (for example, modifying `docker/cube-entrypoint.sh`), this belongs to template image build content and does not require recompiling host machine components. Rebuild the base image and the template for the patch to take effect.

#### Preparing the Unified Builder Image

Prepare the `cube-sandbox-builder:ubuntu2004` image in the source code root directory. You are advised to directly pull the prebuilt AArch64 image from the community image repository to avoid compiling the toolchain and underlying dependencies from scratch on the build machine:

1. Obtain the `builder` image (choose one of the following methods):

    - **Method A (recommended, directly pulling the community prebuilt AArch64 image):** Pull the prebuilt AArch64 image from the community GHCR, record the image digest for audit and reproduction, and tag it as the image name `cube-sandbox-builder:ubuntu2004` used by default in the `Makefile` (you may also skip retagging and explicitly specify it through `BUILDER_IMAGE=...` in subsequent build commands).

      ```bash
      docker pull ghcr.io/tencentcloud/cubesandbox-builder:ubuntu2004-arm64
      # Record the immutable digest of the pulled image (in production or high-security audit environments, pulling directly by @sha256:<digest> is recommended)
      docker inspect --format '{{index .RepoDigests 0}}' ghcr.io/tencentcloud/cubesandbox-builder:ubuntu2004-arm64
      docker tag ghcr.io/tencentcloud/cubesandbox-builder:ubuntu2004-arm64 cube-sandbox-builder:ubuntu2004
      docker images cube-sandbox-builder:ubuntu2004
      ```

      > **NOTE:** `ubuntu2004-arm64` is a mutable tag. In production environments or environments with strict audit requirements for build chain integrity, you are advised to check the source and perform pulling by the immutable digest (`docker pull ghcr.io/tencentcloud/cubesandbox-builder@sha256:<digest>`), or use method B for local build based on audited source code. In addition, if the prebuilt image is inconsistent with the `CubeS3lvol` dependency tag of the current source code version, the `make` target of v0.7.1 and later versions may trigger an automatic rebuild. In this case, use method B to build an image locally that strictly matches the current source code.

    - **Method B (alternative, local build):** When the build machine cannot access GHCR or you need to perform the build independently according to the current source code's `docker/Dockerfile.builder`, run `make builder-image` in the source code root directory.

      ```bash
      # For CubeSandbox v0.7.1 and later versions, in the Chinese network, you are advised to append MIRROR=cn to switch to Chinese APT/LLVM/Rustup sources
      MIRROR=cn make builder-image

      # CubeSandbox v0.5.1 has Chinese sources configured in Dockerfile.builder by default. Run the following command directly:
      # make builder-image
      ```

      After the build is complete, run `docker images cube-sandbox-builder:ubuntu2004` to confirm that the image is ready. If the toolchain or the `CubeS3lvol` dependency is updated subsequently, set `BUILDER_FORCE_REBUILD=1 make builder-image` to force a rebuild.

2. (Optional) Configure dependency cache and private network proxy: By default, `Makefile` mounts the host machine's `$HOME/.cache/cube-sandbox-builder` to `/home/builder` in the container for persisting Go module and Cargo caches, so that subsequent builds do not need to download dependencies repeatedly. When in an intranet or when a custom Go/Rust image source is needed, first enter the builder container on the host machine.

    ```bash
    make builder-shell
    ```

    After entering the container, configure `GOPROXY` or `~/.cargo/config.toml` on demand and exit.

    ```bash
    go env -w GOPROXY=https://goproxy.cn,direct
    exit
    ```

#### Method 1: Building the One-Click Offline Installation Package

When you need a new deployment, a full upgrade, or the copying of the complete patched artifacts to an AArch64 node without a compilation environment for installation, use `deploy/one-click/build-release-bundle-builder.sh` to build the `one-click` offline installation package. In addition to Docker and `make`, the build machine must also have `tar`, `python3`, `truncate`, `ldd`, and `mkfs.ext4` with support for the `-d` parameter installed.

1. Prepare the AArch64 guest kernel file `vmlinux` and place it in `deploy/one-click/assets/kernel-artifacts/vmlinux` (if this file is not provided, packaging fails immediately; you can also override the path through the environment variable `ONE_CLICK_CUBE_KERNEL_VMLINUX=/abs/path/to/vmlinux`). You can choose any of the following sources:

    ```bash
    mkdir -p deploy/one-click/assets/kernel-artifacts

    # Source 1: Reuse directly from a node where CubeSandbox of the same architecture is already installed
    cp /usr/local/services/cubetoolbox/cube-kernel-scf/vmlinux \
      deploy/one-click/assets/kernel-artifacts/vmlinux

    # Source 2: Download the prebuilt AArch64 guest kernel from the community kernel-release-* (for the specific tag, see deploy/release-assets.yaml in the repository)
    # curl -fL -o deploy/one-click/assets/kernel-artifacts/vmlinux \
    #   "https://cnb.cool/CubeSandbox/CubeSandbox/-/releases/download/<kernel-release-tag>/vmlinux-arm64"

    # Source 3: Use the builder image to compile from the kernel source code (the artifacts are located at _output/kernel/aarch64/vmlinux)
    # make guest-kernel KERNEL_SRC=/path/to/linux
    # cp _output/kernel/aarch64/vmlinux deploy/one-click/assets/kernel-artifacts/vmlinux
    ```

2. Copy and edit the build environment file on demand (you can skip this step when you do not need to overwrite the default configuration).

    ```bash
    # CubeSandbox v0.7.1 and later versions use build.env
    cp deploy/one-click/build.env.example deploy/one-click/build.env

    # CubeSandbox v0.5.1 uses .env
    # cp deploy/one-click/env.example deploy/one-click/.env
    ```

    Common optional parameters are as follows:

    - `BUILDER_IMAGE`: custom builder image name.
    - `ONE_CLICK_CUBE_KERNEL_VMLINUX`: custom `vmlinux` file path.
    - `ONE_CLICK_DIST_VERSION`: custom release package version suffix.
    - `ONE_CLICK_GUEST_IMAGE_TAR` (supported in v0.7.1 and later versions): reuses a prebuilt guest image to skip local Docker and mkfs rebuild.
    - `ONE_CLICK_BUILD_JOBS` (supported in v0.7.1 and later versions): limits the number of concurrent compilation tasks to prevent OOM on low-memory build machines.

3. Execute the one-click build script in the source code root directory.

    ```bash
    ./deploy/one-click/build-release-bundle-builder.sh
    ```

    The script executes the following actions in order:

    - Checks whether `cube-sandbox-builder:ubuntu2004` exists locally. If it does not exist, automatically calls `make builder-image` to build it.
    - Compiles all core components in the builder container and writes the artifacts to `deploy/one-click/.work/prebuilt/`.
    - Returns to the host machine and calls `deploy/one-click/build-release-bundle.sh` to assemble the prebuilt binaries, guest image (`cube-guest-image-cpu.img`), guest kernel (`cube-kernel-scf.zip`), WebUI static resources, built-in `mkcert`, `systemd` unit files, and installation scripts into the final release package.

4. Verify and record the generated offline installation package.

    ```bash
    ls -lh deploy/one-click/dist/cube-sandbox-one-click-*.tar.gz
    tar -tzf deploy/one-click/dist/cube-sandbox-one-click-*.tar.gz >/dev/null
    sha256sum deploy/one-click/dist/cube-sandbox-one-click-*.tar.gz
    ```

5. Copy `deploy/one-click/dist/cube-sandbox-one-click-<version>.tar.gz` to the target AArch64 node and perform the installation.

    ```bash
    tar -xzf cube-sandbox-one-click-<version>.tar.gz
    cd cube-sandbox-one-click-<version>
    cp env.example .env
    # Edit .env on demand (for example, configure CUBE_SANDBOX_NETWORK_CIDR or CUBE_SANDBOX_NODE_IP)
    MIRROR=cn ./install.sh
    ```

    For deployment on a compute node, replace the last command with `MIRROR=cn ./install-compute.sh`.

    > **Supplementary description for offline deployment:** This installation package already includes all CubeSandbox self-developed binaries, the guest image, the kernel, and `mkcert`, so the target machine does not require a compilation environment. If the target machine cannot access external container image repositories at all, import the dependent container images such as MySQL, Redis, CoreDNS, CubeProxy, WebUI, and CubeEgress in advance through `docker save`/`docker load` or a private image repository, and overwrite the corresponding image addresses in `.env`.

#### Method 2: Directly Compiling System Components

When the target node has completed one-click deployment and only specific component patches are applied (for example, only `CubeShim`/`hypervisor` or `Cubelet` is modified), you can compile the corresponding component separately in the builder container through the root directory `Makefile` target. The artifacts are uniformly output to the `_output/bin/` directory.

**Table 6** CubeSandbox user-space component build targets and installation path comparison

| Make Target | Output Binary (in `_output/bin/`) | Default Installation Path (in `/usr/local/services/cubetoolbox/`) | Typical Applicable Patch and Description |
| --- | --- | --- | --- |
| `make shim` | `containerd-shim-cube-rs` and `cube-runtime` | `cube-shim/bin/` (a symlink is retained under `/usr/local/bin/`) | Compiles `CubeShim` and `hypervisor` simultaneously, applicable to patches such as `hvc0` console and vsock timeout compensation. |
| `make cubelet` | `cubelet` and `cubecli` | `Cubelet/bin/` | Automatically builds `cubecow-sdk` internally and generates proto/eBPF code, applicable to Cubelet-side patches. |
| `make cubemaster` | `cubemaster` and `cubemastercli` | `CubeMaster/bin/` | Applicable to CubeMaster scheduling and template orchestration changes. |
| `make cubeapi` | `cube-api` | `CubeAPI/bin/` | Applicable to CubeAPI and service layer changes. |
| `make network-agent` | `network-agent` | `network-agent/bin/` | Applicable only to independent deployment versions such as v0.5.1; starting from v0.7.1, the network runtime is built into `cubelet`, and this independent target no longer exists. |
| `make all`/`make manual-release` | All core components; `manual-release` additionally generates `_output/release/cube-manual-update-*.tar.gz` and `deploy-manual.sh` | The default installation path of each corresponding component (`manual-release` does not include `cube-shim/bin/`) | `manual-release` packages only the control-plane/data-plane Go core binaries, excluding `containerd-shim-cube-rs` and `cube-runtime`. |

Take compiling and replacing only `CubeShim`/`hypervisor` after applying the `hvc0` or `vsock` timeout patch as an example:

1. Compile the target component in the root directory of the CubeSandbox source code on the build machine.

    ```bash
    # Compile CubeShim and the hypervisor (outputs _output/bin/containerd-shim-cube-rs and cube-runtime)
    make shim

    # If Cubelet is modified, continue to run:
    # make cubelet
    ```

    If needed, to debug a single crate or Go subpackage in the builder container, you can also enter the container through `make builder-shell` and manually run `cargo build --release --locked` or `go build`.

2. If the build machine is separate from the target node, first copy the build artifacts under `_output/bin/` to the target node and set `BIN_SRC_DIR` below to the directory where the artifacts are located (for compilation on the target node and command execution in the root directory of the CubeSandbox source code, keep `BIN_SRC_DIR="_output/bin"`); then back up the original binaries on the target node and use `install` for atomic replacement (avoid directly using `cp` to overwrite a running executable file, which triggers `Text file busy`).

    ```bash
    # 1. Specify the directory where the new binary is located (default _output/bin for compilation on the same machine; change it to the actual storage directory for cross-machine copying)
    BIN_SRC_DIR="_output/bin"

    # 2. Back up the current binary
    BACKUP_DIR="/usr/local/services/cubetoolbox/.backup/custom-$(date +%Y%m%d-%H%M%S)"
    mkdir -p "$BACKUP_DIR"
    cp -a /usr/local/services/cubetoolbox/cube-shim/bin/containerd-shim-cube-rs \
      /usr/local/services/cubetoolbox/cube-shim/bin/cube-runtime \
      "$BACKUP_DIR/"

    # 3. Replace the compiled artifact
    install -m 0755 "${BIN_SRC_DIR}/containerd-shim-cube-rs" \
      /usr/local/services/cubetoolbox/cube-shim/bin/containerd-shim-cube-rs
    install -m 0755 "${BIN_SRC_DIR}/cube-runtime" \
      /usr/local/services/cubetoolbox/cube-shim/bin/cube-runtime
    ```

    If `cubelet`, `cubemaster`, `cube-api`, or `network-agent` needs to be replaced, also back up the binary to `$BACKUP_DIR` first, and then use `install -m 0755` to write it to the default installation path corresponding to **Table 6**.

    > **Versioned component replica description:** When an existing template is recovered, the versioned component replica may be loaded according to the version number bound to the template (for the specific directory, see "Patch Delivery and Effect Verification" below). Replacing only the main installation path will not automatically update historical versioned replicas. To make the new patch take effect on template startup, you are advised to retain the old template and rebuild a new template according to [Creating an AArch64 Template](#creating-an-aarch64-template), or synchronously update the corresponding versioned directory bound to the target template on the premise of confirming snapshot format compatibility and completing the backup.

### Patch Delivery and Effect Verification

Kernel patches are delivered with the host kernel build and installation; user-space patches are delivered through the offline installation package or single-component binaries according to [CubeSandbox Patch Application and Build](#cubesandbox-patch-application-and-build), without modifying the community installer behavior. The default installation root directory is `/usr/local/services/cubetoolbox`. In addition to the main installation paths listed in **Table 6**, the versioned component replicas used for template recovery are located at `/usr/local/services/cubetoolbox/<component name>/<version number>/` by default in v0.5.1 (determined by the `VersionedBaseDir` configuration), and at `/data/cubelet/root/component_versions/<component name>/<version number>/` in v0.7.1 and later versions.

- **Record:** Retain the pre-operation backup and record the source code commit, patch set, `builder` image digest, and artifact SHA256; record each item in a multi-patch combination individually, and do not treat the combined result as proof of a single item.
- **Verification:** After replacing the binaries, restart the corresponding systemd services according to the node role (in v0.5.1, the compute node requires restarting `cube-sandbox-network-agent.service` and `cube-sandbox-cubelet.service`; starting from v0.7.1, the network runtime is built into Cubelet, and there is no independent `network-agent` service), and verify the main installation path, versioned component replicas, running process paths, and kernel version.

```bash
# 1. Restart the core service to make the new binary take effect (cube-sandbox-network-agent.service is removed in v0.7.1 and later versions)
systemctl restart cube-sandbox-cubemaster.service cube-sandbox-cube-api.service cube-sandbox-network-agent.service cube-sandbox-cubelet.service

# 2. Check the SHA256 of the main path and versioned component replicas (if any)
sha256sum /usr/local/services/cubetoolbox/Cubelet/bin/cubelet \
  /usr/local/services/cubetoolbox/cube-shim/bin/containerd-shim-cube-rs \
  /usr/local/services/cubetoolbox/cube-shim/bin/cube-runtime
find /usr/local/services/cubetoolbox /data/cubelet/root/component_versions \
  -maxdepth 4 -type f \( -name 'containerd-shim-cube-rs' -o -name 'cube-runtime' \) \
  -exec sha256sum {} + 2>/dev/null || true

# 3. Check the actual startup path of running processes and the host kernel version
ps -ef | grep -E 'cubelet|containerd-shim-cube-rs|cube-runtime'
uname -r
```

- **Selection:** The BoostKit optimization branch selects patches and their subsequent correctness fixes by version mechanism and pins the source code commit. The branch functions are not treated as the default behavior of the official v0.7.1.

## CubeSandbox Uninstallation and Rollback

This chapter describes how to take CubeSandbox services offline, completely uninstall CubeSandbox, and roll back optimization parameters, user-space components, and the host kernel on Kunpeng nodes.

### Stopping and Uninstalling CubeSandbox

1. **Stop the service only (retain data):** If you need to temporarily take the service offline for maintenance while retaining the templates, snapshots, and database data in `/data/cubelet`, run `./down.sh` in the installation package directory, or directly stop the systemd target of the corresponding role (which simultaneously triggers `dns-host-route-down.sh` to recover the host machine DNS route).

    ```bash
    # Run the following command in the installation package directory (stops automatically according to the node role)
    ./down.sh

    # Or directly stop the systemd target of the corresponding role (use control for standalone/control node, and use compute for compute node)
    systemctl stop cube-sandbox-control.target
    # systemctl stop cube-sandbox-compute.target
    ```

    When you need to recover the runtime later, run `systemctl start cube-sandbox-control.target` (or `cube-sandbox-compute.target` for the compute node).

2. **Completely uninstall CubeSandbox:** If you need to completely remove the CubeSandbox service and installation files, first stop the service as described in the previous step, then remove the systemd units, clean up the dependency containers, and remove the installation directory in order.

    ```bash
    # 1. Remove all cube-sandbox-* systemd units and reload the daemon
    /usr/local/services/cubetoolbox/scripts/systemd/remove-units.sh

    # 2. Clean up the remaining CubeSandbox dependency containers
    docker ps -a --filter 'name=cube-' --format '{{.Names}}' | xargs -r docker rm -f

    # 3. Delete the /usr/local/bin symlinks, the installation directory, and the runtime temporary directory
    rm -f /usr/local/bin/containerd-shim-cube-rs \
      /usr/local/bin/cube-runtime \
      /usr/local/bin/cubecli \
      /usr/local/bin/cubemastercli \
      /usr/local/bin/cubevsmapdump \
      /usr/local/bin/cubeopscli
    rm -rf /usr/local/services/cubetoolbox /var/run/cube-sandbox-one-click /var/log/cube-sandbox-one-click
    ```

    > **NOTE:** The steps above retain the service data under `/data/cubelet` and `/data/log` by default. If you need to completely clear the templates, snapshots, service logs, and container data volumes (**this operation is irreversible; confirm that the data has been backed up or is no longer needed before the execution**), run the following on demand:

    ```bash
    rm -rf /data/cubelet/* /data/log/Cubelet /data/log/CubeVmm /data/log/CubeOps /data/snapshot_pack
    ```

3. **Confirm the uninstallation result:** Check that there are no residual units, containers, or listening ports.

    ```bash
    systemctl list-units 'cube-*' --all --no-pager
    docker ps -a --filter 'name=cube-'
    ss -lntp | grep ':3000 ' || echo 'port 3000 is free'
    ```

### Optimization Items and Component Rollback

When the CubeSandbox deployment is retained and only performance optimization or component upgrade changes are reverted, rollback can be applied to the following changes:

1. **Rolling back runtime switches and configuration (such as TLBI targeted invalidation):** Restore the original configuration or set the sysfs switch to off. If `kvm.direct_tlbi=1 arm64_tlbi_ipi.flags=31` has been persisted in the kernel boot parameters, remove them and update the GRUB configuration accordingly.

    ```bash
    echo 0 > /sys/module/kvm/parameters/direct_tlbi
    echo 0 > /sys/module/arm64_tlbi_ipi/parameters/flags
    echo 0 > /sys/module/arm64_tlbi_ipi/parameters/stats
    ```

    NOTE: Turning off the runtime switch only stops targeted invalidation. Kernel compile-time changes such as `mm_cpumask()` tracking are still retained. For a complete rollback, switch back to the original kernel as described in step 4.

2. **Rolling back the single-component binary and template:** From the pre-replacement backup directory `$BACKUP_DIR`, use `install -m 0755` to restore the original binary (if versioned component replicas were also modified, restore them as well), restart the corresponding systemd service, and check the SHA256 and the running process path. Do not only revert the configuration file.

    ```bash
    # Take recovering CubeShim and cube-runtime as an example (replace <backup directory> with the actual backup path)
    BACKUP_DIR="/usr/local/services/cubetoolbox/.backup/<backup directory>"
    install -m 0755 "${BACKUP_DIR}/containerd-shim-cube-rs" \
      /usr/local/services/cubetoolbox/cube-shim/bin/containerd-shim-cube-rs
    install -m 0755 "${BACKUP_DIR}/cube-runtime" \
      /usr/local/services/cubetoolbox/cube-shim/bin/cube-runtime

    # Restart the core services (v0.7.1 and later versions remove cube-sandbox-network-agent.service)
    systemctl restart cube-sandbox-cubemaster.service cube-sandbox-cube-api.service cube-sandbox-network-agent.service cube-sandbox-cubelet.service

    # Recheck the binary SHA256 and service health status
    sha256sum /usr/local/services/cubetoolbox/cube-shim/bin/containerd-shim-cube-rs \
      /usr/local/services/cubetoolbox/cube-shim/bin/cube-runtime
    /usr/local/services/cubetoolbox/scripts/one-click/quickcheck.sh
    ```

    When template-layer changes are involved (such as `hvc0` or `envd -isnotfc`), directly switch back to the old template ID retained before optimization to quickly restore the original runtime behavior.

3. **Rolling back the offline installation package version:** If a full-package upgrade was performed through a newly built `one-click` offline installation package, extract the installation package of the previously verified version (such as `v0.5.1`) and re-execute `MIRROR=cn ./install.sh` (on the compute node, execute `./install-compute.sh`) for overwriting and rollback. After completion, execute `quickcheck.sh` for verification.

4. **Rolling back the host kernel:** A bootable original kernel boot entry is always retained. When a rollback is needed, use `grubby` to switch back to the original kernel and restart the host, and then re-check the kernel version and basic snapshot functions.

    ```bash
    # View the currently installed kernel boot entries
    grubby --info=ALL | grep -E '^(index|kernel|title)='

    # Switch the default boot entry to the retained original kernel (replace the path with the actual vmlinuz path)
    grubby --set-default /boot/vmlinuz-<original kernel version>
    grubby --default-kernel
    reboot
    ```

    After the host restarts, run `uname -r` to confirm that the original kernel has been switched back, and confirm that basic functions have returned to normal by following [Verifying Template-based Startup](#verifying-template-based-startup) and [Verifying Snapshot-based Startup](#verifying-snapshot-based-startup).

## vNMI Compatibility Issue

This section describes a snapshot correctness constraint; it is not a performance optimization. This issue needs to be handled only when the target kernel has applied the [AArch64 KVM vNMI patchset](https://mailweb.openeuler.org/archives/list/kernel@openeuler.org/thread/ZRW2NMY5DXWIF25JSZRHM7W7XFC3RTQH/) and vNMI is enabled for guests on a host machine that supports FEAT_NMI. If the target kernel has not applied the vNMI series, the AArch64 vGIC-related register (`ICH_AP1Rn_EL2`) uses only the lower 32 bits and is not affected.

**Cause:** CubeSandbox v0.5.1 saves and restores `ICC_AP1Rn_EL1` as 32-bit data in AArch64 vGIC snapshots. The NMI priority state in the upper 32 bits of `ICH_AP1Rn_EL2` may not be completely saved and restored, causing snapshot restoration exceptions.

**Solution:**

- When CubeSandbox v0.5.1 is used, vNMI must not be enabled for guests.
- After confirming that the target kernel contains the vNMI series, you can apply the [BoostKit AArch64 vNMI compatibility patch](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/%5Bkvm%5Darm64-vgic-v3-Restrict-ICH_AP1Rn_EL2-accesses-to-64-bit-only-with-vNMI.patch). For the application method, see the [openEuler OLK-6.6 vNMI compatibility patch PR](https://gitcode.com/openeuler/kernel/pull/27059). Before application, the OS or kernel maintainer should review the patch adaptability.

## Troubleshooting

### Common Installation Issues

**Table 7** Common CubeSandbox installation issues

| Issue | Typical Symptom | Handling Method |
| --- | --- | --- |
| [Incorrect installation package architecture](#incorrect-installation-package-architecture) | Starting components reports `Exec format error`. | Confirm that `uname -m` is `aarch64`, and re-download the `arm64` installation package. |
| [KVM unavailable](#kvm-unavailable) | Precheck reports `/dev/kvm not found` or permission denied. | Confirm bare-metal virtualization, the KVM module, and `/dev/kvm` device permissions. |
| [XFS or reflink requirement not satisfied](#xfs-or-reflink-requirement-not-satisfied) | Precheck reports `not XFS` or `reflink=0`, and template creation fails. | Mount an independent XFS data drive with `reflink=1` to `/data/cubelet`. |
| [bpffs not mounted](#bpffs-not-mounted) | eBPF or CubeVS initialization fails. | Confirm that the kernel supports `bpf` and `/sys/fs/bpf` is mounted. |
| [cgroup CPU controller unavailable](#cgroup-cpu-controller-unavailable) | Cubelet CPU quota initialization fails. | Check the cgroup version and `cgroup.controllers`, and enable the CPU controller. |
| [Sandbox network segment conflict](#sandbox-network-segment-conflict) | Installation precheck fails, the template probe times out, or the sandbox network is unreachable. | Troubleshoot the host machine and Docker routes, and configure a non-conflicting `CUBE_SANDBOX_NETWORK_CIDR`. |
| [Image pulling failure](#image-pulling-failure) | Docker returns timeout, DNS, TLS, or full-drive errors. | Use `MIRROR=cn`, and troubleshoot the Docker network, proxy, certificates, and drive space. |
| [Port occupied](#port-occupied) | Service startup fails or the listening check fails. | Use `ss -lntp` to locate the process occupying the port, release the port, or modify the port in `.env`. |
| [CoreDNS or host DNS route startup failure](#coredns-or-host-dns-route-startup-failure) | `cube-sandbox-coredns.service` or `cube-sandbox-dns.service` fails to be started. | Add `nmcli general reload` in `dns-host-route-up.sh`, or switch to the `standalone` mode. |
| [Core service not started](#core-service-not-started) | `systemctl is-active` is not `active` or `quickcheck.sh` fails. | Locate and resolve the issue by combining `journalctl`, dependent container logs, and service logs. |

#### Incorrect Installation Package Architecture

**Typical symptom:** When `./install.sh` is executed or components are started, the error `Exec format error` or `cannot execute binary file: Exec format error` is reported, or the service exits abnormally immediately after startup. This commonly occurs when an `amd64`/`x86_64` installation package is mistakenly downloaded on an AArch64 (Kunpeng) server.

**Troubleshooting and handling:**

1. Confirm the host machine architecture and the file architecture of the installed binary.

    ```bash
    uname -m
    file /usr/local/services/cubetoolbox/Cubelet/bin/cubelet
    ```

    The expected `uname -m` output is `aarch64`, and the binary architecture includes `ARM aarch64` (if `x86-64` is displayed, an installation package of the wrong architecture was downloaded).

2. Follow [Obtaining and Installing the AArch64 Version](#obtaining-and-installing-the-aarch64-version) to download the package with `arm64` in its name. Verify the SHA256 checksum and check the archive structure before extracting and reinstalling the package.

#### KVM Unavailable

**Typical symptom:** The installation precheck reports `/dev/kvm not found` or `KVM is not available`, or starting a MicroVM reports `Permission denied` or `failed to open /dev/kvm`. This commonly occurs at deployments on a VM that does not support nested virtualization, when virtualization is not enabled in the BIOS, or when the KVM module is not loaded.

**Troubleshooting and handling:**

1. Confirm that the current environment is a physical machine or bare metal server that supports AArch64 KVM, and check `/dev/kvm`, the kernel module, and the startup log.

    ```bash
    systemd-detect-virt || true
    ls -l /dev/kvm
    lsmod | grep kvm
    dmesg | grep -iE 'kvm|hyp|el2' | tail -n 30
    ```

    The expected `systemd-detect-virt` output is `none`, and `/dev/kvm` is a character device (permission is usually `crw-rw----` or `crw-rw-rw-`).

2. If the kernel provides KVM as a module but it is not loaded yet, manually load the module and recheck `/dev/kvm`.

    ```bash
    modprobe kvm
    test -c /dev/kvm && echo '/dev/kvm is ready'
    ```

3. If `dmesg` shows that the host machine is not running at EL2 (virtualization is not enabled), enable the virtualization capability in the server BIOS and then restart the host. If the current environment is a common VM, replace it with a Kunpeng physical machine or a bare-metal server.

#### XFS or reflink Requirement Not Satisfied

**Typical symptom:** The installation precheck reports `/data/cubelet is not XFS` or `reflink is not enabled`, or errors such as `operation not supported` and `FICLONE failed` occur during template or snapshot creation.

**Troubleshooting and handling:**

1. Check the file system type currently mounted on `/data/cubelet` and the reflink attribute.

    ```bash
    findmnt -no TARGET,FSTYPE,SOURCE /data/cubelet
    xfs_info /data/cubelet | grep -E 'reflink=|crc='
    ```

    The expected file system type is `xfs` with `reflink=1` included.

2. If an independent data drive is not mounted yet or the original file system is not XFS that supports `reflink=1`, prepare an idle data drive (the following uses `/dev/nvme1n1` as an example; **note that `mkfs.xfs` clears all data on the target block device. Before execution, repeatedly confirm that the device name is correct and that there is no important data**).

    ```bash
    # 1. Confirm the device name and partition status of the idle data drive
    lsblk -f

    # 2. Format it as an XFS file system with reflink enabled (replace the following drive with the actual idle data drive)
    mkfs.xfs -m reflink=1 -f /dev/nvme1n1

    # 3. Mount it to /data/cubelet and write it to /etc/fstab for persistence
    mkdir -p /data/cubelet
    mount /dev/nvme1n1 /data/cubelet
    BLK_UUID=$(blkid -s UUID -o value /dev/nvme1n1)
    echo "UUID=${BLK_UUID} /data/cubelet xfs defaults 0 0" >> /etc/fstab

    # 4. Recheck the file system and reflink status
    findmnt -no FSTYPE /data/cubelet
    xfs_info /data/cubelet | grep 'reflink=1'
    ```

#### bpffs Not Mounted

**Typical symptom:** During installation or at startup of `cube-sandbox-network-agent.service` and `cube-sandbox-cubelet.service`, errors such as `failed to mount bpffs`, `bpf filesystem not mounted`, and `CubeVS init failed` occur, or eBPF objects cannot be pinned under `/sys/fs/bpf`.

**Troubleshooting and handling:**

1. Check whether the kernel supports the `bpf` file system and the current mount status of `/sys/fs/bpf`.

    ```bash
    grep -w bpf /proc/filesystems
    findmnt -no FSTYPE /sys/fs/bpf
    ```

    If the first command produces no output, the current kernel has not enabled BPF support. Replace it with a Linux 6.6 kernel that supports eBPF.

2. If `bpf` is supported but not yet mounted, mount it manually, write it to `/etc/fstab` for persistence, and then restart the network and Cubelet services.

    ```bash
    mount -t bpf bpf /sys/fs/bpf
    grep -q '/sys/fs/bpf' /etc/fstab || echo 'bpffs /sys/fs/bpf bpf defaults 0 0' >> /etc/fstab
    findmnt -no FSTYPE /sys/fs/bpf
    systemctl restart cube-sandbox-network-agent.service cube-sandbox-cubelet.service
    ```

    NOTE: CubeSandbox v0.7.1 and later versions do not have an independent `cube-sandbox-network-agent.service`. Restart `cube-sandbox-cubelet.service` only.

#### cgroup CPU Controller Unavailable

**Typical symptom:** `cube-sandbox-cubelet.service` fails to be started, and the log reports `cpu controller not enabled` or `failed to initialize cgroup`, or the CPU quota file cannot be written during sandbox creation.

**Troubleshooting and handling:**

1. Check the cgroup version and CPU controller status on the host machine.

    ```bash
    stat -fc %T /sys/fs/cgroup
    cat /sys/fs/cgroup/cgroup.controllers 2>/dev/null || ls /sys/fs/cgroup/cpu
    cat /proc/cmdline | tr ' ' '\n' | grep -i cgroup || true
    ```

    When cgroup v2 (output `cgroup2fs`) is used, `cgroup.controllers` is expected to include `cpu`; when cgroup v1 is used, the `/sys/fs/cgroup/cpu` mount directory is expected to exist.

2. If `cpu` already exists under the cgroup v2 root directory but is not enabled at the child level, enable `subtree_control` and then restart Cubelet.

    ```bash
    cat /sys/fs/cgroup/cgroup.subtree_control
    echo '+cpu' > /sys/fs/cgroup/cgroup.subtree_control
    systemctl restart cube-sandbox-cubelet.service
    systemctl is-active cube-sandbox-cubelet.service
    ```

3. If `cgroup_disable=cpu` exists in `/proc/cmdline` or the kernel was not compiled with the CPU controller, remove the corresponding disabling startup parameters or replace the kernel, and then restart the host machine.

#### Sandbox Network Segment Conflict

**Typical symptom:** The installation precheck reports `CUBE_SANDBOX_NETWORK_CIDR conflicts with ...`, or the installation completes but the template health probe keeps timing out, the host machine cannot access the sandbox IP address, or the container network is abnormal.

**Troubleshooting and handling:**

1. Check the host machine NIC addresses, the routing table, and the network segment used by the Docker bridge to confirm whether they overlap with the default `192.168.0.0/18`.

    ```bash
    ip -4 address show
    ip -4 route show
    docker network ls -q | xargs -r docker network inspect \
      -f '{{.Name}}: {{range .IPAM.Config}}{{.Subnet}} {{end}}'
    ```

2. Select a private network segment that does not overlap with the above addresses or the service network (the mask ranges from `/16` to `/24`; the following uses `10.100.0.0/18` as an example), reconfigure it in the installation package directory, and execute the installation.

    ```bash
    cd "cube-sandbox-one-click-${CUBE_VERSION}-arm64"
    export CUBE_SANDBOX_NETWORK_CIDR=10.100.0.0/18
    # If the .env file is used, update CUBE_SANDBOX_NETWORK_CIDR in it accordingly
    MIRROR=cn ./install.sh
    ```

    Do not bypass a known network segment conflict through `CUBE_SANDBOX_NETWORK_CIDR_SKIP_CONFLICT_CHECK=1`.

#### Image Pulling Failure

**Typical symptom:** When `./install.sh` is executed or dependency containers such as MySQL, Redis, CoreDNS, CubeProxy, and WebUI are started, Docker reports `context deadline exceeded`, `Client.Timeout exceeded`, `no such host`, `x509: certificate ...`, or `no space left on device`.

**Troubleshooting and handling:**

1. Check the Docker daemon status, drive space, DNS resolution, and image repository connectivity in order.

    ```bash
    systemctl is-active docker
    df -h /var/lib/docker /data
    docker info | grep -iE 'Registry|Proxy|Root Dir'
    curl -Iv --max-time 10 https://cube-sandbox-cn.tencentcloudcr.com/v2/ 2>&1 | head -n 20
    ```

2. Handle each case according to the located result:
    - If directly accessing an outside-China repository over the Chinese network times out, confirm that `MIRROR=cn` is passed during installation (or uncomment `MIRROR=cn` in `.env`).
    - If the enterprise intranet requires an HTTP/HTTPS proxy, configure `HTTP_PROXY`, `HTTPS_PROXY`, and `NO_PROXY` in `/etc/systemd/system/docker.service.d/http-proxy.conf` (which must include `127.0.0.1,localhost`, the local machine IP address, and the sandbox network segment), then reload and restart Docker.

      ```bash
      systemctl daemon-reload
      systemctl restart docker
      ```

    - If drive space is insufficient, clean up unused images and containers, and then retry.

      ```bash
      docker system df
      docker image prune -f
      ```

3. After the network and storage recover, re-execute `MIRROR=cn ./install.sh`, and use `docker ps -a` to confirm that all dependency containers are `Up` or `healthy`.

#### Port Occupied

**Typical symptom:** The installation script precheck reports that a port is already occupied, or `cube-sandbox-cube-api.service`, `cube-sandbox-cube-proxy.service`, `cube-sandbox-mysql.service`, or `cube-sandbox-webui.service` at startup reports `address already in use` or `bind: address already in use`.

**Troubleshooting and handling:**

1. Locate the processes and services that occupy the default CubeSandbox ports.

    ```bash
    ss -lntp | grep -E ':(80|443|3000|3010|3306|6379|8089|9000|9001|12088)\b'
    # According to the pid=<PID> output in the previous step, query the specific process and its owning systemd unit
    ps -fp <PID>
    systemctl status <PID> --no-pager || true
    ```

2. Choose one of the following two handling methods based on service needs:
    - **Release the conflicting port (recommended for test nodes):** Stop and disable the conflicting host service (for example, `nginx` or `httpd` occupying ports 80/443).

      ```bash
      systemctl stop <conflicting service name>
      systemctl disable <conflicting service name>
      ```

    - **Adjust the CubeSandbox listening port:** In the `.env` file in the installation package directory (for installed nodes, `/usr/local/services/cubetoolbox/.one-click.env`), modify the corresponding port variables (such as `CUBE_PROXY_HTTP_PORT`, `CUBE_PROXY_HTTPS_PORT`, `CUBE_API_BIND`, `WEB_UI_HOST_PORT`, etc.), save the changes, and then re-execute `MIRROR=cn ./install.sh` so that the configuration and the systemd check take effect synchronously.

#### CoreDNS or Host DNS Route Startup Failure

**Typical symptom:** When CubeSandbox is deployed on a host machine where `systemd-resolved` is not enabled and `NetworkManager` is used (such as some openEuler 24.03 nodes), CoreDNS or `cube-sandbox-dns.service` fails to be started, the `journalctl` log reports `dnsmasq did not bind 169.254.254.53:53 after NetworkManager restart`, or the host machine and containers cannot resolve the `*.cube.app` domain name.

**Troubleshooting and handling:**

1. View the status and failure logs of DNS-related services, and confirm whether the current node uses the NetworkManager branch.

    ```bash
    systemctl status cube-sandbox-coredns.service cube-sandbox-dns.service --no-pager
    journalctl -u cube-sandbox-coredns.service -u cube-sandbox-dns.service -n 100 --no-pager
    ss -lnu | grep -E '169\.254\.254\.53:53|127\.0\.0\.54:53' || true
    ```

2. **Method 1 (reload configuration in NetworkManager mode):** First back up `/usr/local/services/cubetoolbox/scripts/systemd/dns-host-route-up.sh`, edit the file, and add `nmcli general reload` on the line above `systemctl restart NetworkManager >/dev/null` in the `configure_with_networkmanager()` function.

    ```bash
    cp -a /usr/local/services/cubetoolbox/scripts/systemd/dns-host-route-up.sh \
      /usr/local/services/cubetoolbox/scripts/systemd/dns-host-route-up.sh.bak
    ```

    Example of the modified function snippet:

    ```bash
      nmcli general reload
      systemctl restart NetworkManager >/dev/null
    ```

    After saving, restart `cube-sandbox-dns.service` and verify the listening port and service status.

    ```bash
    systemctl restart cube-sandbox-dns.service
    systemctl is-active cube-sandbox-coredns.service cube-sandbox-dns.service
    ss -lnu | grep -E '169\.254\.254\.53:53|127\.0\.0\.54:53'
    ```

    It is expected that both services output `active`, and that both `169.254.254.53:53` and `127.0.0.54:53` are in the UDP listening state.

3. **Method 2 (alternative, switch to independent `dnsmasq` mode):** If the NIC is managed by an external method such as `ifcfg`, and the `dnsmasq` subprocess still does not start after NetworkManager reloading and restart, switch the managed mode to `standalone`.

    ```bash
    sed -i 's/^CUBE_PROXY_DNSMASQ_MODE=.*/CUBE_PROXY_DNSMASQ_MODE=standalone/' \
      /usr/local/services/cubetoolbox/.one-click.env
    grep -q '^CUBE_PROXY_DNSMASQ_MODE=' /usr/local/services/cubetoolbox/.one-click.env || \
      echo CUBE_PROXY_DNSMASQ_MODE=standalone >> /usr/local/services/cubetoolbox/.one-click.env
    systemctl restart cube-sandbox-dns.service
    systemctl is-active cube-sandbox-dns.service
    ```

#### Core Service Not Started

**Typical symptom:** After installation, executing `systemctl list-units 'cube-*'` shows `failed`, `inactive`, or `activating (auto-restart)`, or the check by `/usr/local/services/cubetoolbox/scripts/one-click/quickcheck.sh` does not pass.

**Troubleshooting and handling:**

1. Locate the abnormal systemd unit and its dependent container.

    ```bash
    systemctl list-units 'cube-*' --all --no-pager
    docker ps -a --format 'table {{.Names}}\t{{.Status}}\t{{.Image}}'
    ```

2. View the logs of the abnormal service and container, as well as the service log (the installation log is located in the installation package extraction directory).

    ```bash
    # View the log of the failed unit (replace <failed unit name> with the actual name, such as cube-sandbox-cubelet.service)
    journalctl -u <failed unit name> -n 100 --no-pager

    # View the log of the container that abnormally exits (if any)
    docker logs --tail 100 <abnormal container name>

    # View the Cubelet, CubeVmm, and installation logs
    tail -n 100 /data/log/Cubelet/* /data/log/CubeVmm/* 2>/dev/null || true
    tail -n 100 "cube-sandbox-one-click-${CUBE_VERSION}-arm64/cubesandbox-install.log" 2>/dev/null || true
    ```

3. After fixing the specific cause indicated in the log (such as port occupation, configuration file syntax error, MySQL/Redis not ready, or full drive capacity), restart the abnormal unit and rerun the one-click health check.

    ```bash
    systemctl restart <failed unit name>
    /usr/local/services/cubetoolbox/scripts/one-click/quickcheck.sh
    ```

### Common Issues with Templates and Snapshots

**Table 8** Common issues with CubeSandbox templates and snapshots

| Issue | Typical Symptom | Handling Method |
| --- | --- | --- |
| [Unavailable AArch64 template image or architecture mismatch](#unavailable-aarch64-template-image-or-architecture-mismatch) | Template creation stuck at `PULLING`, or architecture incompatibility or entry process exit reported after startup. | Check the image `linux/arm64` architecture and repository connectivity, and view the template task details. |
| [Template readiness probe failure](#template-readiness-probe-failure) | The template state is not `READY` for a long time, and probe check times out or connection is rejected. | Check the image entry, service listening port, and the `--expose-port`/`--probe` parameters. |
| [envd initialization timeout in a privatized environment](#envd-initialization-timeout-in-a-privatized-environment) | Sandbox creation with `env_vars` takes about 10s or `/init` times out and fails. | Check the `envd` startup parameters in the guest, enable `-isnotfc`, and then rebuild the image and template. |
| [Snapshot recovery vGIC state exception (vNMI compatibility)](#snapshot-recovery-vgic-state-exception-vnmi-compatibility) | During snapshot creation or recovery, the AArch64 vGIC register fails in the saving or recovery phase. | Confirm that vNMI is not enabled in the guest, and check whether the host kernel has applied the vNMI compatibility patch. |
| [Cubelet or VMM runtime exception](#cubelet-or-vmm-runtime-exception) | Creating a sandbox from a template or snapshot fails, and services are unresponsive or abnormally exit. | Troubleshoot the Cubelet status, `/dev/kvm`, XFS, quota, and Cubelet/CubeVmm logs. |

#### Unavailable AArch64 Template Image or Architecture Mismatch

**Typical symptom:** After `cubemastercli tpl create-from-image` is executed, `cubemastercli tpl watch` remains in `PULLING` for a long time, or the task fails and reports `no matching manifest for linux/arm64`, `unauthorized`, `exec format error`, or `container exited`.

**Troubleshooting and handling:**

1. View the template build task log and template replica status.

    ```bash
    cubemastercli tpl watch --job-id '<job-id>'
    cubemastercli tpl info --template-id '<template-id>'
    ```

2. On the build or compute node, verify whether the target OCI image includes the `linux/arm64` architecture manifest and whether the network is reachable.

    ```bash
    docker manifest inspect "$CUBE_TEMPLATE_IMAGE" | grep -E 'architecture|os'
    # Or try explicitly pulling the arm64 image to verify credentials and connectivity
    docker pull --platform linux/arm64 "$CUBE_TEMPLATE_IMAGE"
    ```

3. If the image provides only the `amd64` version, rebuild it or replace it with an image that supports `linux/arm64`; if authentication fails when accessing a private image repository, add the `--registry-username` and `--registry-password` parameters to `cubemastercli tpl create-from-image` and then re-create the template.

#### Template Readiness Probe Failure

**Typical symptom:** The image is pulled successfully but the template does not enter the `READY` state for a long time and eventually times out; `tpl watch` or Cubelet logs report `probe failed` or `connect: connection refused` (for example, no response when accessing `:49983` or `:49999`).

**Troubleshooting and handling:**

1. Check the image's `Entrypoint` and `Cmd` to confirm that the entry script that starts `envd` or the application service is not accidentally overwritten.

    ```bash
    docker inspect --format 'Entrypoint={{json .Config.Entrypoint}} Cmd={{json .Config.Cmd}}' "$CUBE_TEMPLATE_IMAGE"
    ```

2. Use Docker on the host machine to start the image locally, and verify whether the container remains alive after default startup and listens on the corresponding ports (the following uses `49983` and `49999` as an example):

    ```bash
    docker run --rm -d --name tpl-probe-check -p 14983:49983 -p 14999:49999 "$CUBE_TEMPLATE_IMAGE"
    sleep 3
    docker ps -a --filter name=tpl-probe-check
    curl -sv --max-time 3 http://127.0.0.1:14983/health || true
    curl -sv --max-time 3 http://127.0.0.1:14999/ || true
    docker logs --tail 50 tpl-probe-check
    docker rm -f tpl-probe-check
    ```

3. Correct the issue according to the local verification result.
    - If the container exits immediately after startup (for example, `CMD` is `bash` without a TTY), configure a keep-alive foreground process in the image or use `cube-entrypoint.sh`.
    - If the service listening port is inconsistent with the port specified during template creation, adjust the `--expose-port` and `--probe` parameters to match the actual listening port in the image, and then re-execute `cubemastercli tpl create-from-image`.

#### envd Initialization Timeout in a Privatized Environment

**Typical symptom:** On privatized or non-public-cloud bare metal nodes such as openEuler, sandbox creation without environment variables is normal, but calling `Sandbox.create(..., env_vars=...)` takes about 10s, or directly reports `create_time_env_vars init failed` or `/init` request timeout.

**Troubleshooting and handling:**

1. On the compute node where a running sandbox resides, enter the sandbox container, check whether the `envd` process command line includes `-isnotfc`, and test whether accessing `169.254.169.254` times out.

    ```bash
    cubecli cubebox ls
    cubecli exec <sandbox-id> -- sh -c "ps -ef | grep '[e]nvd'; tail -n 20 /var/log/envd.log 2>/dev/null || true"
    cubecli exec <sandbox-id> -- sh -c "curl -v -m 3 http://169.254.169.254/ || true"
    ```

2. If the `envd` startup command line lacks `-isnotfc` and accessing `169.254.169.254` times out, follow [Firecracker MMDS Probing Skipping (`-isnotfc` Option of `envd`)](#firecracker-mmds-probing-skipping-isnotfc-option-of-envd) to enable `-isnotfc` in the base image `ENVD_EXTRA_ARGS` or a custom entry script, and then rebuild the image and the template.

#### Snapshot Recovery vGIC State Exception (vNMI Compatibility)

**Typical symptom:** Failure occurs during [snapshot-based startup verification](#verifying-snapshot-based-startup) or service snapshot recovery, and AArch64 vGIC register saving/recovery errors appear in the `/data/log/CubeVmm/` log (involving `ICC_AP1Rn_EL1`, `ICH_AP1Rn_EL2`, or `KVM_SET_DEVICE_ATTR`/`KVM_GET_DEVICE_ATTR` returning error codes).

**Troubleshooting and handling:**

1. Check the host kernel version and the vGIC error details in the CubeVmm/Cubelet logs.

    ```bash
    uname -r
    grep -rn -iE 'vgic|icc_ap1r|ich_ap1r|vnmi|device_attr' /data/log/CubeVmm/ /data/log/Cubelet/ | tail -n 30
    ```

2. Confirm that vNMI is not enabled in the CubeSandbox guest configuration; if the host kernel has applied the AArch64 KVM vNMI patch series, check and apply the corresponding vNMI compatibility patches according to [vNMI Compatibility Issue](#vnmi-compatibility-issue), then rebuild and install the host kernel, and rerun steps in [Verifying Snapshot-based Startup](#verifying-snapshot-based-startup) to confirm it passes the verification.

#### Cubelet or VMM Runtime Exception

**Typical symptom:** The template status is `READY`, but sandbox creation from a template or snapshot returns a `5xx` error, timeout, or insufficient quota, or the `containerd-shim-cube-rs`/VMM process exits abnormally.

**Troubleshooting and handling:**

1. Check the Cubelet service status, the underlying KVM and storage prerequisites, drive space, and dynamic quota configuration in order.

    ```bash
    systemctl is-active cube-sandbox-cubelet.service
    ls -l /dev/kvm
    xfs_info /data/cubelet | grep 'reflink=1'
    df -h /data/cubelet /data/log
    cat /usr/local/services/cubetoolbox/Cubelet/dynamicconf/conf.yaml
    ```

2. Troubleshoot the Cubelet and CubeVmm service logs and the residual sandbox status on the local machine.

    ```bash
    journalctl -u cube-sandbox-cubelet.service -n 100 --no-pager
    tail -n 100 /data/log/Cubelet/* /data/log/CubeVmm/* 2>/dev/null || true
    cubecli cubebox ls
    ```

3. Handle common causes:
    - If the log shows insufficient quota or concurrency limit, increase `host.quota` as described in step 4 of [Test Preparation](#test-preparation) and restart `cube-sandbox-cubelet.service`.
    - If the available space of `/data/cubelet` is exhausted, clean up residual sandboxes and unused old templates and retry. If the exception occurs after the replacement of the patch binary, check the binary SHA256 and versioned replica as described in [Patch Delivery and Effect Verification](#patch-delivery-and-effect-verification), and if necessary, recover the original component from the backup directory and restart the service.

## References

- [CubeSandbox source code repository](https://github.com/TencentCloud/CubeSandbox)
- [CubeSandbox Quick Start](https://cubesandbox.com/guide/quickstart.html)
- [CubeSandbox AArch64 Bare-Metal Deployment](https://cubesandbox.com/guide/bare-metal-deploy)
- [CubeSandbox v0.5.0 release](https://github.com/TencentCloud/CubeSandbox/releases/tag/v0.5.0)
- [CubeSandbox v0.5.1 release](https://github.com/TencentCloud/CubeSandbox/releases/tag/v0.5.1)
- [CubeSandbox v0.5.1 Python SDK version information](https://github.com/TencentCloud/CubeSandbox/blob/v0.5.1/sdk/python/pyproject.toml)
- [CubeSandbox official CNB mirror repository](https://cnb.cool/CubeSandbox/CubeSandbox)
- [CubeSandbox Templates Overview](https://cubesandbox.com/guide/templates.html)
- [CubeSandbox Snapshot, Rollback & Clone](https://cubesandbox.com/guide/snapshot-rollback-clone.html)
- [CubeSandbox Service Management & Logs](https://cubesandbox.com/guide/service-management.html)
- [CubeSandbox Deployment Troubleshooting](https://github.com/TencentCloud/CubeSandbox/blob/master/docs/guide/troubleshooting/deployment.md)
- [CubeSandbox Sandbox Network Segment Conflict Troubleshooting](https://github.com/TencentCloud/CubeSandbox/blob/master/docs/guide/troubleshooting/local-network-cidr-conflict.md)
- [cube-bench Usage Description](https://github.com/TencentCloud/CubeSandbox/tree/v0.7.1/examples/cube-bench)
- [CubeSandbox Snapshot, Rollback, and Clone Examples and Benchmark Test Scripts](https://github.com/TencentCloud/CubeSandbox/tree/v0.7.1/examples/snapshot-rollback-clone)
- [CubeSandbox Performance Benchmark Test](https://cubesandbox.com/blog/posts/2026-06-01-cubesandbox-perf-benchmark)
- [CubeSandbox v0.5.1 AArch64 vGIC State Implementation](https://github.com/TencentCloud/CubeSandbox/blob/v0.5.1/hypervisor/hypervisor/src/kvm/aarch64/gic/icc_regs.rs)
- [CubeSandbox Self-Build Deployment](https://github.com/TencentCloud/CubeSandbox/blob/master/docs/guide/self-build-deploy.md)
- [CubeSandbox Custom Template Images](https://github.com/TencentCloud/CubeSandbox/blob/master/docs/guide/tutorials/bring-your-own-image.md)
- [Community Issue #1231: envd access to MMDS times out in a privatized environment](https://github.com/TencentCloud/CubeSandbox/issues/1231)
- [Community PR #1232: envd appends -isnotfc by default to skip MMDS probing](https://github.com/TencentCloud/CubeSandbox/pull/1232)
- [Community PR #1992: AArch64 uses virtio-console](https://github.com/TencentCloud/CubeSandbox/pull/1992)
- [BoostKit/CubeSandbox](https://gitcode.com/boostkit/CubeSandbox)
- [Linux v6.17 irqbypass XArray commit](https://git.kernel.org/pub/scm/linux/kernel/git/torvalds/linux.git/commit/?id=8394b32faecd9c63b3c436e78e62519e9548e530)
- [BoostKit Linux 6.6 irqbypass XArray patch](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/irqbypass/%5Birqbypass%5Dkvm-irqbypass-xarray-v2.patch)
- [openEuler irqbypass XArray application reference PR](https://gitcode.com/openeuler/kernel/pull/26321)
- [openEuler OLK-6.6 irqbypass XArray adaptation reference commit](https://gitcode.com/openeuler/kernel/commit/c51917e52d7f267f75adeeeb747ce967adf6989b)
- [BoostKit cloud-virtual !62: TLBI targeted invalidation patch](https://gitcode.com/boostkit/cloud-virtual/merge_requests/62)
- [BoostKit cloud-virtual !63: fork/exec FD traversal prefetch patch](https://gitcode.com/boostkit/cloud-virtual/merge_requests/63)
- [AArch64 KVM vNMI patchset](https://mailweb.openeuler.org/archives/list/kernel@openeuler.org/thread/ZRW2NMY5DXWIF25JSZRHM7W7XFC3RTQH/)
- [BoostKit AArch64 vNMI compatibility patch](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/%5Bkvm%5Darm64-vgic-v3-Restrict-ICH_AP1Rn_EL2-accesses-to-64-bit-only-with-vNMI.patch)
- [openEuler OLK-6.6 vNMI compatibility patch PR](https://gitcode.com/openeuler/kernel/pull/27059)

## Change History

| Version | Date   | Description         |
| -------- | ---------- | ---------------- |
| 01       | 2026-12-30 | This is the first official release. |
