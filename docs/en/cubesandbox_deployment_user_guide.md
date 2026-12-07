# User Guide for CubeSandbox Adaptation and Optimization on Kunpeng

<!-- md-trans-meta sourceCommit=158967a79acf90ce0412a89258cae27747c3045c translatedAt=2026-11-19T11:18:12.355Z pushedAt=2026-12-01T09:11:00.448Z nl=2 -->

This document describes the CubeSandbox adaptation and optimization on Kunpeng 950 processors, including environment requirement checks, CubeSandbox installation and core service checks, AArch64 template creation and snapshot verification, performance benchmark tests, host kernel and user-space performance optimization, and vNMI compatibility restrictions. It is intended for users who need to deploy and use CubeSandbox on Kunpeng 950 processors.

## Overview

CubeSandbox is a sandbox system based on RustVMM and KVM. When deployed on a Kunpeng processor, CubeSandbox uses the AArch64 virtualization capabilities provided by the processor to run MicroVMs.

CubeSandbox has provided full-stack AArch64 support since v0.5.0. This document uses CubeSandbox v0.5.1, which has been verified in an AArch64 environment, as an example. Its corresponding Python SDK package version is 0.5.0.

Unless otherwise specified, the subsequent installation and test commands in this document use this version combination. The host kernel patches and CubeSandbox user-space patches involved in the [Performance Optimization](#performance-optimization) section are annotated with their source and adaptation version; these patches are not equivalent to the functions included by default in the official release of the same name.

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

   The expected output is `xfs`. No output indicates that the path has not yet been mounted; output of another type indicates that the CubeSandbox storage requirement is not satisfied.

6. Check the XFS reflink capability.

   ```bash
   xfs_info /data/cubelet | grep 'reflink=1'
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

7. Check Docker Compose.

    ```bash
    docker compose version --short
    ```

    The expected output is `2.30.3`.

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

4. Check the CubeSandbox default ports.

    ```bash
    ss -lntp | grep -E ':(80|443|3000|3010|3306|6379|9000|9001|12088)\b' || true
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

2. Check the integrity of the package.

    ```bash
    tar -tzf "cube-sandbox-one-click-${CUBE_VERSION}-arm64.tar.gz" >/dev/null
    ```

3. Extract the installation package.

    ```bash
    tar -xzf "cube-sandbox-one-click-${CUBE_VERSION}-arm64.tar.gz"
    ```

4. Enter the installation directory and review the installation script.

    ```bash
    cd "cube-sandbox-one-click-${CUBE_VERSION}-arm64"
    less install.sh
    ```

5. Perform installation and save the log.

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

5. If a check fails, check the installation log and the corresponding service log.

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

3. Set the API address and key in the current shell. `CUBE_API_URL` is read by the `cubesandbox` Python SDK, and `E2B_API_URL` and `E2B_API_KEY` are used by `cube-bench` and the E2B-compatible APIs. If CubeAPI is not on the local machine, replace the loopback address with the actual address.

    ```bash
    export CUBE_API_URL=http://127.0.0.1:3000
    export E2B_API_URL=http://127.0.0.1:3000
    export E2B_API_KEY=e2b_000000
    ```

    In production environments, replace the example key with the actual key, and the key must not be submitted to the code repository. Environment variables are valid only in the current shell; they need to be set again if you open a new shell or restart the host machine.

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

3. Wait for the cold start, snapshot creation, and template publishing to complete.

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

### Test Description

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

4. Confirm that the Cubelet quota satisfies the highest concurrency level. The dynamic configuration actually loaded by Cubelet defaults to `/usr/local/services/cubetoolbox/Cubelet/dynamicconf/conf.yaml`, where the meaning of each field of `host.quota` is as follows: `mcpu_limit` is an integer in millicores (mCPU, for example `1000` indicates 1 core), and `0` indicates automatic calculation of the node quota based on the host CPUs; `mem_limit` is a Kubernetes Quantity format string (for example `"64Gi"`, `"65536Mi"`), and an empty string `""` indicates automatic calculation of the node quota based on host memory; `mvm_limit` is an integer indicating the upper limit of the MicroVM count, and `0` indicates that the default value is used; `creation_concurrent_num` is a non-negative integer, and `0` indicates that the default creation concurrency count is used.

    When creation fails at a high concurrency level due to insufficient quota, adjust the above configuration items together. Do not overwrite the entire configuration file.

    ```yaml
    host:
      quota:
        mcpu_limit: 0              # Unit: millicore (mCPU). 0 indicates automatic calculation based on the host CPUs.
        mem_limit: ""              # Supports units such as Mi/Gi (for example, "64Gi"). "" indicates automatic calculation based on host memory.
        mvm_limit: 0               # Upper limit of the MicroVM count. 0 indicates that the default value is used.
        creation_concurrent_num: 0 # Maximum creation concurrency count (>=0). 0 indicates that the default value is used.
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

The pause of CubeSandbox v0.5.1 adopts the full memory copy mode, writing all anonymous memory of the sandboxes to persistent storage. The time consumption is related to the sandbox memory size; when different templates are compared, the memory specification of the templates should be recorded simultaneously. For the differences and related optimizations of the new pause/resume mechanism, see [Pause/Resume Critical Path Optimization](#pauseresume-critical-path-optimization).

## Performance Optimization

This section introduces the optional CubeSandbox performance optimizations on the Kunpeng processor. None of the optimization items is a prerequisite for deploying CubeSandbox, and the actual benefit depends on the target version, concurrency scale, and actual bottleneck.

Optimizations are divided into the following two categories, with different delivery and rollback methods, and should be evaluated in groups:

- **Host kernel optimization:** Delivered with the host kernel build and installation, and cannot be obtained by only upgrading the CubeSandbox component.
- **CubeSandbox user-space optimization:** Delivered with the CubeSandbox component build and installation. Some optimizations take effect only after the template is rebuilt.

Evaluation in the following order is recommended:

1. Collect baseline data before optimization according to [Performance Benchmark Test](#performance-benchmark-test).
2. Select optimization items from [Host Kernel Optimization](#host-kernel-optimization) or [CubeSandbox User-Space Optimization](#cubesandbox-user-space-optimization) based on the bottleneck, with only one group of changes introduced at a time.
3. Deliver the patches according to [Patch Delivery and Effect Verification](#patch-delivery-and-effect-verification), and confirm that the actual running path has taken effect.
4. Retest with the same parameters, and determine the benefit or rollback according to [Acceptance and Rollback](#acceptance-and-rollback).

Each optimization item is described, in order, with its mechanism, configuration and verification, usage boundary, and source and adaptation version. The adaptation version is an attribute of the patch itself; marking a version as adapted does not mean that the version includes this function by default, nor does it mean that runtime acceptance has been completed.

### Host Kernel Optimization

The following patches all act on the host kernel and do not change the CubeSandbox APIs, template format, or daily operation method. Before the patches are applied, the OS or kernel maintainer should verify the target kernel baseline, hardware capability, and existing equivalent implementation.

**Table 3** Host kernel optimization patch index

| Patch | Linux Mainline Merge Status | Patch Acquisition | Targeted Bottleneck |
| --- | --- | --- | --- |
| [KVM irqbypass XArray Optimization](#kvm-irqbypass-xarray-optimization) | Merged, since Linux v6.17 | [BoostKit Linux 6.6 irqbypass XArray patch](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/irqbypass/%5Birqbypass%5Dkvm-irqbypass-xarray-v2.patch) | Linked-list traversal and lock holding during irqbypass registration and deregistration when a large number of sandboxes are created or restored concurrently |
| [TLBI Targeted Invalidation](#tlbi-targeted-invalidation) | Not merged | [BoostKit cloud-virtual !62: TLBI targeted invalidation patch](https://gitcode.com/boostkit/cloud-virtual/merge_requests/62) | TLB invalidation broadcast scope for host Stage-1 and KVM Stage-2 mappings |
| [fork/exec FD Traversal Prefetch](#forkexec-fd-traversal-prefetch) | Not merged | [BoostKit cloud-virtual !63: fork/exec FD traversal prefetch patch](https://gitcode.com/boostkit/cloud-virtual/merge_requests/63) | Cache access when fork/exec traverses a large number of FDs |

The two optimizations not merged into the Linux mainline have been extracted as independent patches from the [OLK-6.6 kernel optimization patch PR list](https://gitcode.com/juneuu/kernel_sandbox_base/pulls) and submitted to the `br-26.3.0-dev` branch of BoostKit cloud-virtual (all pending merge as of 2026-11-16). The two patches are based on the `OLK-6.6` commit `cbee1562dcea`, and it has been verified that they can be applied in order on that baseline, without depending on specific user-space interfaces of CubeSandbox v0.5.1 or v0.7.1; compilation, startup, runtime correctness, and Kunpeng 950 performance verification have not yet been completed. This guide does not provide benefit figures, nor does it indicate that any distribution includes the corresponding optimization by default.

#### KVM irqbypass XArray Optimization

The original KVM irqbypass implementation uses a global linked list to store producers and consumers. When an object is registered or deregistered, it is necessary to traverse the linked list under the protection of the same mutex and match objects based on the shared token; as the number of objects increases, the traversal and lock-holding overhead increases accordingly, which manifests as host lock waiting when a large number of sandboxes are created or restored concurrently. This patch uses XArray to store producers and consumers separately, and uses the shared token as the index, directly looking up the matching object during registration and directly deleting the corresponding item during deregistration. This reduces linear traversal and lock-holding time. The patch does not change the existing callback relationships or external interfaces.

> **Kunpeng processor test result:** In a test on a single Kunpeng processor node with a concurrency count of 50 and a cumulative total of 500 sandboxes started, after this optimization is used, the recorded sandbox startup latency decreased from about 1100 ms to about 200 ms, a reduction of about 82%. This result is only a reference for tests with the same parameters and does not mean that all environments can obtain a fixed benefit.

- **Configuration and verification:** No new configuration item is added, and the patch takes effect with the kernel after being applied. During verification, confirm that the running kernel contains this commit, and use the level with a concurrency count of 50 and a total request count of 500 in [Startup Latency and Concurrency Scaling](#startup-latency-and-concurrency-scaling) to compare the data before and after optimization; this level is consistent with the parameters of the above test result.
- **Usage boundaries:** The actual benefit depends on the concurrency scale and bottlenecks such as CPU, storage, network, and scheduling. In low-concurrency scenarios or when irqbypass is not the main hotspot, performance may not change significantly. Rollback requires starting the reserved original kernel.
- **Source and adaptation version:** The upstream commit is the [Linux v6.17 irqbypass XArray commit](https://git.kernel.org/pub/scm/linux/kernel/git/torvalds/linux.git/commit/?id=8394b32faecd9c63b3c436e78e62519e9548e530), first included in Linux v6.17. For Linux 6.6 kernels that do not yet contain this optimization, the [BoostKit Linux 6.6 irqbypass XArray patch](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/irqbypass/%5Birqbypass%5Dkvm-irqbypass-xarray-v2.patch) can be directly applied; for details about how to apply the patch, see the [openEuler irqbypass XArray application reference PR](https://gitcode.com/openeuler/kernel/pull/26321) and its [openEuler OLK-6.6 irqbypass XArray adaptation reference commit](https://gitcode.com/openeuler/kernel/commit/c51917e52d7f267f75adeeeb747ce967adf6989b).

#### TLBI Targeted Invalidation

When a large number of small-specification sandboxes run on a multi-core host machine, both the user ASID invalidation of host processes and the KVM Stage-2 invalidation are broadcast to all CPUs via TLBI, and CPUs that are running guests also bear this overhead. This optimization consists of two parts, which respectively narrow the scope of these two types of invalidation.

- **KVM Stage-2 targeted invalidation (patches 0001 to 0005):** Instead of remote TLB flushing, Stage-2 page-table break-before-make, unmapping, and deferred range flushing, a `KVM_REQ_TLB_FLUSH` request is sent to the vCPUs of the VM, and each vCPU performs local invalidation before re-entering the guest. In addition, vCPU migration is tracked per physical CPU to prevent stale table entries after migration.
- **Host Stage-1 targeted invalidation (patch 0006):** `mm_cpumask()` is always tracked. Once enabled, the user ASID range, page, and mm invalidation are changed to send IPIs to the CPUs that have used the mm, and local TLBI is performed on the target CPUs.

- **Configuration and verification:** Both parts require enabling the compile option and the runtime switch simultaneously, which are disabled by default; being compiled into the kernel does not mean they are enabled. Both are applicable only to VHE host kernels and cannot be used for guest kernels.

```text
CONFIG_KVM_ARM_DIRECT_TLBI=y
CONFIG_ARM64_TLBI_IPI=y
```

Confirm that the running host kernel has enabled the above compile options:

```bash
grep -E 'CONFIG_(KVM_ARM_DIRECT_TLBI|ARM64_TLBI_IPI)=' "/boot/config-$(uname -r)" 2>/dev/null || zgrep -E 'CONFIG_(KVM_ARM_DIRECT_TLBI|ARM64_TLBI_IPI)=' /proc/config.gz
```

The runtime parameters are as follows, and can also be set through kernel boot parameters.

**Table 4** TLBI targeted invalidation runtime parameters

| Parameter | Default Value | Meaning |
| --- | --- | --- |
| kvm.direct_tlbi | `N` | KVM Stage-2 targeted invalidation switch. It can be switched at runtime through `/sys/module/kvm/parameters/direct_tlbi`, and after switching, it applies to subsequent invalidations of existing VMs; enabling it on a non-VHE host will fail. |
| arm64_tlbi_ipi.flags | `0` | Host IPI targeted invalidation mode bitmask (the default `0` means disabled). Normal mode bits are `0x1` range, `0x2` page, `0x4` switch, `0x8` mm, `0x10` lazy; `0x1f` is the combination of these five items and is not the default configuration. The equivalent boot parameter `disable_tlbflush_is=range,page,switch,mm,lazy` can also be used to disable Inner-Shareable broadcast flushing for the corresponding types (equivalent to `flags=0x1f`). |
| arm64_tlbi_ipi.max_targets | `16` | Falls back to broadcast when the number of host target CPUs exceeds the upper limit; `0` means no upper limit. |
| arm64_tlbi_ipi.stats | `N` | Host path statistics switch; when it is enabled, the request count, target CPU count, and various fallback counts can be read from `arm64_tlbi_ipi.report`. |

Enable the runtime parameters through sysfs and verify the actual effective status and host IPI count (writing `direct_tlbi` on a non-VHE host will fail and output `direct_tlbi requires VHE` in `dmesg`).

```bash
echo Y > /sys/module/kvm/parameters/direct_tlbi
echo 0x1f > /sys/module/arm64_tlbi_ipi/parameters/flags
echo Y > /sys/module/arm64_tlbi_ipi/parameters/stats

cat /sys/module/kvm/parameters/direct_tlbi
cat /sys/module/arm64_tlbi_ipi/parameters/flags
cat /sys/module/arm64_tlbi_ipi/parameters/report
```

After the host path is enabled, `arm64_tlbi_ipi.stats` can be enabled simultaneously. Under a test workload, check whether counters such as `targets` and `fallback` in `/sys/module/arm64_tlbi_ipi/parameters/report` increase, to confirm that the IPI path is actually being used. The KVM path has no statistics counters. You can only confirm the parameter values and evaluate the effect through [Performance Benchmark Test](#performance-benchmark-test). It cannot be asserted that the targeted invalidation path is being used solely based on the processor model or the fact that the parameters are enabled.

- **Usage boundaries:**
    - The KVM path keeps broadcast in nVHE, Realm, and pKVM VMs, as well as in scenarios where the caller cannot wait. Once a VM has a passthrough (VFIO) device attached, broadcast is used for the rest of its lifecycle, to prevent device DMA from accessing freed pages when Stage-2 is shared with the SMMU. Callers holding spinlocks (TLBID, HiSilicon DVMBM) also keep broadcast.
    - The host path falls back to broadcast when the number of target CPUs exceeds the upper limit, when interrupts are disabled, or for invalidation of kernel address space. Once enabled, it does not guarantee that all invalidations take the IPI path. Systems supporting FEAT_TLBID directly use the original TLBIP path, and the host path does not take effect.
    - The `0x80` in `arm64_tlbi_ipi.flags` is a negative test bit that deliberately breaks the normal invalidation behavior, and **must not be used in deployment configurations**. Do not use unknown mode bits or an unlimited target count as general tuning settings either.
    - Enabling `CONFIG_KVM_ARM_DIRECT_TLBI` changes the internal KVM structure and does not belong to a stable kABI build; the kernel maintainer should confirm compatibility with the distribution and modules.
    - Restoring the runtime switch to disabled only stops targeted invalidation; compile-time changes such as `mm_cpumask()` tracking are still retained; when a complete rollback is needed, boot the retained original kernel.
- **Source and adaptation version:** The KVM Stage-2 part comes from [juneuu/kernel_sandbox_base !4](https://gitcode.com/juneuu/kernel_sandbox_base/merge_requests/4); the host part comes from [juneuu/kernel_sandbox_base !7](https://gitcode.com/juneuu/kernel_sandbox_base/pull/7), which is the implementation of the Fujitsu `disable_tlbflush_is` scheme (LKML, 2019) on `OLK-6.6`. Neither part has been merged into the Linux mainline. They are combined into six patches and placed in the `kernel/kernel-6.6.0/tlbi/` directory of the [BoostKit cloud-virtual !62: TLBI targeted invalidation patch](https://gitcode.com/boostkit/cloud-virtual/merge_requests/62), and must be applied in the numbered order. This guide no longer uses the TLBI IPI implementation from [juneuu/kernel_sandbox_base !1](https://gitcode.com/juneuu/kernel_sandbox_base/merge_requests/1).

#### fork/exec FD Traversal Prefetch

This patch, when `dup_fd()` and `do_close_on_exec()` traverse FDs, prefetches the cache line containing the `struct file` reference count four descriptors ahead, so that fetching overlaps with the current processing while retaining the original RCU pointer access method. It targets the fork/exec path of processes holding a large number of FDs.

- **Configuration and verification:** There is no new Cubelet configuration and no independent runtime switch; once applied, it is executed along with the corresponding kernel path. Verification should confirm that the target kernel contains this commit, and observe the actual behavior under a fork/exec workload consistent with production; the optimization cannot be inferred to have taken effect merely from the patch file, build log, or version number.
- **Usage boundaries:** This optimization targets the CPU cache access of kernel FD objects. It is **not the read-ahead or pre-write of template memory files**, nor does it pre-expand the Cubelet FD table; when no large-scale FD traversal occurs, a fixed benefit should not be expected. This patch has no runtime disabling switch, and rollback requires using the original kernel or reverting the patch and rebuilding.
- **Source and adaptation version:** It comes from [juneuu/kernel_sandbox_base !2](https://gitcode.com/juneuu/kernel_sandbox_base/merge_requests/2) and has not been merged into the Linux mainline. The patch is located at `kernel/kernel-6.6.0/[fs]fs-prefetch-file-reference-counts-during-fork-and-exec.patch` in [BoostKit cloud-virtual !63: fork/exec FD traversal prefetch patch](https://gitcode.com/boostkit/cloud-virtual/merge_requests/63). The PR description does not provide Kunpeng 950 performance acceptance data, and this guide does not draw a benefit conclusion based on it.

### CubeSandbox User-Space Optimization

The following optimizations are delivered with the CubeSandbox component and are carried by the `v0.7.1` branch of [BoostKit/CubeSandbox](https://gitcode.com/boostkit/CubeSandbox). This branch is based on the community v0.7.1 release (`31d911e`), on which optimization patches for Kunpeng are merged; the functions in the branch are not equivalent to the default behavior of the official community v0.7.1 release. The merge status in the table is as of November 16, 2026. `Merged` only means that the item has entered the corresponding branch, and does not mean that runtime acceptance has been completed.

**Table 5** User-space optimization item index

| Optimization Item | Targeted Bottleneck | BoostKit v0.7.1 Branch | Community Upstream |
| --- | --- | --- | --- |
| [Console Output Path (hvc0)](#console-output-path-hvc0) | Normal console output continuously triggers UART emulation overhead | Merged, [!21](https://gitcode.com/boostkit/CubeSandbox/merge_requests/21) | Merged into `master`, [community PR #1992: AArch64 uses virtio-console](https://github.com/TencentCloud/CubeSandbox/pull/1992) |
| [Queue Notification Loss Compensation (vsock Timeout)](#queue-notification-loss-compensation-vsock-timeout) | After a queue notification is lost, the only option is to wait for the next kick | Pending merge, [!14](https://gitcode.com/boostkit/CubeSandbox/merge_requests/14) | — |
| [Template Version Probe Order (envd)](#template-version-probe-order-envd) | Residual asynchronous connections at freeze time cause RPC waits after restoration | Pending merge, [BoostKit !46: v0.7.1 backport of envd version probe order fix](https://gitcode.com/boostkit/CubeSandbox/merge_requests/46) | Merged into `master`, [community PR #2188: collect envd version after snapshot capture](https://github.com/TencentCloud/CubeSandbox/pull/2188) |
| [Pause/Resume Critical Path Optimization](#pauseresume-critical-path-optimization) | Pause response critical-path latency, and the race between closing connections and guest freeze | Merged, [!28](https://gitcode.com/boostkit/CubeSandbox/merge_requests/28), [!29](https://gitcode.com/boostkit/CubeSandbox/merge_requests/29), [!32](https://gitcode.com/boostkit/CubeSandbox/merge_requests/32) | Asynchronous release and connection lifecycle merged into `master` ([community PR #1731: pause tail asynchronous release](https://github.com/TencentCloud/CubeSandbox/pull/1731), [community PR #1925: retain pause connection and fix restoration tail latency](https://github.com/TencentCloud/CubeSandbox/pull/1925)); dirty-log comes from BoostKit !32. |

The tested environment of this guide is v0.5.1. The envd probe fix and the pause/resume critical path optimization have no v0.5.1 adaptation; other features in the BoostKit v0.7.1 branch that are not yet merged or are still under development are outside the scope of this guide.

#### Console Output Path (hvc0)

CubeSandbox uses UART emulation to carry the guest console by default. Common console output continuously triggers UART emulation overhead, affecting the cold start and template creation paths. The hvc0 patch switches the console to virtio-console, and the kernel parameter uses `console=hvc0` by default to reduce the overhead.

- **Configuration and verification:** The guest image must support virtio-console. After Shim is updated, read back `/proc/cmdline` in a new guest to confirm that the console is `hvc0`; record the startup latency of the same template under the same concurrency before and after the change.
- **Usage boundaries:** It only affects new cold starts and rebuilt templates. Restoring existing templates will not automatically switch the console.
- **Source and adaptation version:** It has been merged into the BoostKit v0.7.1 branch through [!21](https://gitcode.com/boostkit/CubeSandbox/merge_requests/21); the community has merged it into `master` in [community PR #1992: AArch64 uses virtio-console](https://github.com/TencentCloud/CubeSandbox/pull/1992) (`ba4c0d50202fc2b7b5dbd58b1406fb2f9c376da6`) on November 09, 2026.

#### Queue Notification Loss Compensation (vsock Timeout)

The VMM TX/RX queues rely on the peer kick to make progress. Once a notification is lost, the only option is to wait for the next kick in the original implementation, which manifests as occasional long-tail latency. The timeout compensation actively reprocesses the TX/RX queues after a fixed timeout, turning an indefinite wait into a bounded delay.

- **Configuration and verification:** A fixed 20 ms epoll timeout is used, with no runtime switch. Verify the actually running VMM version and whether this timeout processing path takes effect; do not judge it by the version number alone.
- **Usage boundaries:** 20 ms is not a startup-latency commitment. Enabling it adds periodic wakeups, and this overhead must also be counted in idle scenarios. When concurrency is low and queue notifications are stable, the benefit is usually not notable.
- **Source and adaptation version:** [!14](https://gitcode.com/boostkit/CubeSandbox/merge_requests/14) for the BoostKit v0.7.1 branch is still pending merge as of November 16, 2026. When porting, include the subsequent correctness fixes for this patch; do not take only the early commits.

#### Template Version Probe Order (envd)

During the creation of an application template, `collectEnvdVersion()` executes `envd --version` through containerd exec, and the independent vsock connection used is closed asynchronously. If the guest is frozen immediately afterward, the connection that has not yet completed closing may be saved into the template, and the agent RPC waits on it after restoration, causing inconsistent startup latency for templates with the same image and configuration.

The fix moves version collection to **after snapshot capture is complete and the guest is successfully restored, but before the temporary sandbox is destroyed**, so that the connection created by the probe no longer enters the template. This fix does not add a fixed wait time, does not add a new configuration switch, and preserves the best-effort behavior of version probing.

- **Configuration and verification:** No new configuration is added. After updating the Cubelet that contains the fix, rebuild the affected application templates and observe whether the latency dispersion of multiple cold starts for the same template converges; updating the component alone will not fix existing templates.
- **Usage boundaries:** This fix only adjusts the position of the version probe. It does not change other wait logic before the snapshot, nor can it fix startup-latency fluctuations unrelated to the probe connection.
- **Source and adaptation version:** The backport for the BoostKit v0.7.1 branch, [BoostKit !46: v0.7.1 backport of envd version probe order fix](https://gitcode.com/boostkit/CubeSandbox/merge_requests/46), is still pending merge as of November 16, 2026; the community has merged it into `master` in [community PR #2188: collect envd version after snapshot capture](https://github.com/TencentCloud/CubeSandbox/pull/2188) (`4521d5a45e5ea8c3f560c0b01058dc24165e61e4`) on November 09, 2026. This fix currently has no ready-made v0.5.1 adaptation patch; using the patch for v0.5.1 requires separate adaptation and verification.

#### Pause/Resume Critical Path Optimization

The following three items are designed for the new pause/resume mechanism and depend on the corresponding VM teardown, connection restoration, and snapshot management processes to achieve the expected effect. They should be evaluated together with this mechanism as a whole.

**Table 6** Pause/Resume critical path optimization items

| Optimization | Mechanism | Source and Adaptation Version |
| --- | --- | --- |
| Pause tail asynchronous release | After VM stop and vCPU exit are complete, move guest RAM unmapping and final KVM handle release out of the pause response critical path | [community PR #1731: Pause tail asynchronous release](https://github.com/TencentCloud/CubeSandbox/pull/1731) (merged on 2026-10-08); BoostKit v0.7.1 [!28](https://gitcode.com/boostkit/CubeSandbox/merge_requests/28) |
| Pause connection and log lifecycle | Retain agent and monitoring connections across freeze, together with restoration-side connection reset and reconnection handling to avoid the race between closing connections and freezing | [community PR #1925: retain pause connection and fix restoration tail latency](https://github.com/TencentCloud/CubeSandbox/pull/1925) (merged on 2026-10-19); BoostKit v0.7.1 [!29](https://gitcode.com/boostkit/CubeSandbox/merge_requests/29) |
| (Optional) dirty-log snapshot path | In versions that support the corresponding snapshot mechanism, use KVM dirty page records to reduce memory scanning for eligible cases | BoostKit v0.7.1 branch [!32](https://gitcode.com/boostkit/CubeSandbox/merge_requests/32); the policy `host.memory.dirty_log` is disabled by default. |

- **Backport limitations:** Backporting this set of optimizations in isolation to v0.5.1 is not recommended. v0.5.1 uses a different lifecycle path. Applying these changes alone cannot obtain the full benefit of the new mechanism, and may also cause pause performance regression. Even if individual backport patches pass build or static verification, this does not prove the pause benefit and cannot rule out the risk of performance regression.
- **When these optimizations are needed:** Upgrade to a version that contains the new pause/resume mechanism and complete fixes, rather than patching an old version. For connection optimization, use the implementation in [community PR #1925: retain pause connection and fix restoration tail latency](https://github.com/TencentCloud/CubeSandbox/pull/1925), which contains the restoration tail-latency fix.
- **dirty-log boundaries:** A normal pause in v0.5.1 still requests a full snapshot. Backporting dirty-log or enabling the switch will not turn it into a new incremental pause. Dirty page saving in the new version also needs to satisfy prerequisites such as the snapshot type and compatibility with the base memory image, and a full request for restoring a VM still needs to write out the complete memory.
- **dirty-log configuration method:** This switch is located in the `host.memory.dirty_log` field of `/usr/local/services/cubetoolbox/Cubelet/dynamicconf/conf.yaml`, and its type is boolean (`true` or `false`; default value: `false`). Cubelet hot-reloads this configuration file every 10 seconds and delivers it to CubeShim with the request during subsequent snapshot restoration; to make it take effect immediately and stay consistent with the state of running components, execute `systemctl restart cube-sandbox-cubelet.service` after modification.

    ```yaml
    host:
      memory:
        dirty_log: true
    ```

- **Version verification:** The community mainline, the BoostKit branch, and downstream adaptation patches are maintained separately. "Merged into mainline" does not mean that any older release already includes it; for a specific release, the commits it contains must be verified item by item.

### Patch Delivery and Effect Verification

Kernel patches are delivered with the host kernel build and installation; user-space patches are delivered through the original CubeSandbox build and installation process, without modifying the community installer behavior. The default installation root directory is `/usr/local/services/cubetoolbox`. The main user-space components and versioned replica paths are as follows:

- Cubelet: `/usr/local/services/cubetoolbox/Cubelet/bin/cubelet`.
- CubeMaster, CubeAPI, and network-agent: located respectively at `/usr/local/services/cubetoolbox/CubeMaster/bin/cubemaster`, `/usr/local/services/cubetoolbox/CubeAPI/bin/cube-api`, and `/usr/local/services/cubetoolbox/network-agent/bin/network-agent`.
- CubeShim and CubeRuntime: `/usr/local/services/cubetoolbox/cube-shim/bin/containerd-shim-cube-rs` and `/usr/local/services/cubetoolbox/cube-shim/bin/cube-runtime`, with same-name symbolic links created under `/usr/local/bin/`.
- Versioned component replicas used for template restoration: located at `/usr/local/services/cubetoolbox/<component_name>/<version_number>/`, determined by the `VersionedBaseDir` configuration, with the default root directory being `/usr/local/services/cubetoolbox`.

- **Recording:** Before replacing the kernel or components, back up the original kernel boot entries, binaries, configuration, and template dependencies, and record the source code commit, patch set, and artifact SHA256; for multi-patch combinations, record each item separately, and do not treat the combination result as proof of a single item.
- **Verification:** After replacing the binaries, restart the corresponding systemd services by node role (for compute nodes, you only need to restart `cube-sandbox-network-agent.service` and `cube-sandbox-cubelet.service`), and verify the installed files, versioned component replicas, running process paths, and kernel version. It cannot be determined to have taken effect based only on the installation directory or version text.

```bash
# 1. Restart the core service to make the new binary take effect
systemctl restart cube-sandbox-cubemaster.service cube-sandbox-cube-api.service cube-sandbox-network-agent.service cube-sandbox-cubelet.service

# 2. Verify the SHA256 of critical binaries and versioned component replicas (if any)
sha256sum /usr/local/services/cubetoolbox/Cubelet/bin/cubelet \
  /usr/local/services/cubetoolbox/cube-shim/bin/containerd-shim-cube-rs \
  /usr/local/services/cubetoolbox/cube-shim/bin/cube-runtime

# 3. Verify the running process path and the host kernel version
ps -ef | grep -E 'cubelet|containerd-shim-cube-rs|cube-runtime'
uname -r
```

- **Selection:** The BoostKit optimization branch selects patches and their subsequent correctness fixes by version mechanism and pins the source code commit. The branch functions are not treated as the default behavior of the official v0.7.1.

### Acceptance and Rollback

- **Comparison method:** The hvc0 and envd probe fixes change the template generation process. First keep the old template, and create a new template ID with the same image and resource specification; distinguish between the comparison where only the runtime is changed on the same template and the combined comparison where each group rebuilds its templates.
- **Function criteria:** After the new pause optimization is used, restoration must preserve the guest state, and log forwarding must not be duplicated or permanently interrupted; for asynchronous resource release, confirm that there are no accumulated memory, FD, TAP, or background cleanup errors.
- **Performance criteria:** According to the scenarios related to the optimization items in [Performance Benchmark Test](#performance-benchmark-test), retest under the same template and the same test parameters: for the startup latency scenario, compare the success rate, average latency, `p95`, `p99`, and throughput; for the snapshot startup and pause/resume scenarios, compare wall time and amortized time. If any metric regresses significantly, first check the effective path rather than continuing to stack patches.
- **Rollback method:** For optimizations with a switch, restore the original configuration; for those configured through process environment variables, also restart the corresponding components. For patches without a switch, revert to the original components. Then, re-verify the SHA256 of the actually running replica and logs; do not just edit the YAML back.
- **Kernel changes:** Keep the bootable old kernel and rollback boot entries, and verify them on the test node first; evaluate kernel replacement and user-space patches in separate groups. Do not break the currently verified deployment in order to reproduce old cases.

## vNMI Compatibility Issue

This section describes a snapshot correctness constraint; it is not a performance optimization. This issue only needs to be handled when the target kernel has applied the [AArch64 KVM vNMI patchset](https://mailweb.openeuler.org/archives/list/kernel@openeuler.org/thread/ZRW2NMY5DXWIF25JSZRHM7W7XFC3RTQH/) and vNMI is enabled for guests on a host machine that supports FEAT_NMI. If the target kernel has not applied the vNMI series, only the lower 32 bits are used and there is no impact.

**Cause:** CubeSandbox v0.5.1 saves and restores `ICC_AP1Rn_EL1` as 32-bit data in AArch64 vGIC snapshots. The NMI priority state in the upper 32 bits of `ICH_AP1Rn_EL2` may not be completely saved and restored, causing snapshot restoration exceptions.

**Solution:**

- When CubeSandbox v0.5.1 is used, vNMI must not be enabled for guests.
- After confirming that the target kernel contains the vNMI series, you can consider applying the [BoostKit AArch64 vNMI compatibility patch](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/%5Bkvm%5Darm64-vgic-v3-Restrict-ICH_AP1Rn_EL2-accesses-to-64-bit-only-with-vNMI.patch). For the application method, see the [openEuler OLK-6.6 vNMI compatibility patch PR](https://gitcode.com/openeuler/kernel/pull/27059). Before application, the OS or kernel maintainer should review the patch adaptability.

## Troubleshooting

### Common Installation Issues

**Table 7** Common CubeSandbox installation issues

| Issue | Typical Symptom | Handling Method |
| --- | --- | --- |
| Incorrect installation package architecture | Starting components reports `Exec format error`. | Confirm that `uname -m` reports `aarch64`, and download an installation package whose file name contains `arm64`. |
| KVM unavailable | Precheck reports `/dev/kvm not found`. | Use a physical machine or bare metal server with virtualization enabled, and check the KVM module and device permissions. |
| XFS or reflink requirement not satisfied | Precheck reports `not XFS`, and template creation fails. | Mount an independent XFS data drive to `/data/cubelet`, and confirm that `xfs_info` shows `reflink=1`. |
| bpffs not mounted | eBPF or CubeVS initialization fails. | Confirm that the kernel supports the bpf file system and mount `/sys/fs/bpf`. |
| cgroup CPU controller unavailable | Cubelet CPU quota initialization fails. | Check the cgroup version and `cgroup.controllers`, and enable the CPU controller as required by the distribution. |
| Sandbox network segment conflict | Installation precheck fails, template probe times out, or the sandbox network is unreachable. | Set a non-conflicting `CUBE_SANDBOX_NETWORK_CIDR` and perform installation again. |
| Image pull failure | Docker returns timeout, DNS, or TLS errors. | Use `MIRROR=cn`, and check Docker DNS, proxy, repository connectivity, and drive space. |
| Port occupied | Service startup fails or the listening check fails. | Use `ss -lntp` to identify the process occupying the port, and then release the port or modify the port according to the installation configuration. |
| Core service not started | `systemctl is-active` does not return `active`. | Check the installation log, `journalctl`, `/data/log/Cubelet`, and `/data/log/CubeVmm`. |

### Template-based or Snapshot-based Startup Failures

**Symptom:** The template is not `READY` for a long time, or creating a sandbox from a template or snapshot fails.

**Cause analysis:** Common causes include an unavailable AArch64 image, XFS reflink not enabled on `/data/cubelet`, KVM unavailable, template probe failure, and Cubelet or VMM exceptions.

Snapshot restoration failure may also occur because the host machine enables vNMI by default, but CubeSandbox still saves and restores `ICC_AP1Rn_EL1` as 32-bit data.

**Solution:** Check `/dev/kvm`, `xfs_info /data/cubelet`, the template task status, and the service logs under `/data/log/Cubelet/` and `/data/log/CubeVmm/` in order.

After the environment or image issue is fixed, the template should enter the `READY` state.

If the target kernel contains the vNMI series, to resolve the vGIC state error, also confirm that the kernel contains the fix corresponding to the openEuler OLK-6.6 vNMI compatibility patch PR, and that vNMI is not enabled in the CubeSandbox guest.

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
- [Community PR #1731: pause tail asynchronous release](https://github.com/TencentCloud/CubeSandbox/pull/1731)
- [Community PR #1925: retain pause connection and fix restoration tail latency](https://github.com/TencentCloud/CubeSandbox/pull/1925)
- [Community PR #1992: AArch64 uses virtio-console](https://github.com/TencentCloud/CubeSandbox/pull/1992)
- [Community PR #2188: collect envd version after snapshot capture](https://github.com/TencentCloud/CubeSandbox/pull/2188)
- [BoostKit !46: v0.7.1 backport of the envd version probe order fix](https://gitcode.com/boostkit/CubeSandbox/merge_requests/46)
- [Linux v6.17 irqbypass XArray commit](https://git.kernel.org/pub/scm/linux/kernel/git/torvalds/linux.git/commit/?id=8394b32faecd9c63b3c436e78e62519e9548e530)
- [BoostKit Linux 6.6 irqbypass XArray patch](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/irqbypass/%5Birqbypass%5Dkvm-irqbypass-xarray-v2.patch)
- [openEuler irqbypass XArray application reference PR](https://gitcode.com/openeuler/kernel/pull/26321)
- [openEuler OLK-6.6 irqbypass XArray adaptation reference commit](https://gitcode.com/openeuler/kernel/commit/c51917e52d7f267f75adeeeb747ce967adf6989b)
- [OLK-6.6 kernel optimization patch PR list](https://gitcode.com/juneuu/kernel_sandbox_base/pulls)
- [BoostKit cloud-virtual !62: TLBI targeted invalidation patch](https://gitcode.com/boostkit/cloud-virtual/merge_requests/62)
- [BoostKit cloud-virtual !63: fork/exec FD traversal prefetch patch](https://gitcode.com/boostkit/cloud-virtual/merge_requests/63)
- [ARM64 KVM vNMI patchset](https://mailweb.openeuler.org/archives/list/kernel@openeuler.org/thread/ZRW2NMY5DXWIF25JSZRHM7W7XFC3RTQH/)
- [BoostKit AArch64 vNMI compatibility patch](https://gitcode.com/boostkit/cloud-virtual/blob/br_bk26_630/kernel/kernel-6.6.0/%5Bkvm%5Darm64-vgic-v3-Restrict-ICH_AP1Rn_EL2-accesses-to-64-bit-only-with-vNMI.patch)
- [openEuler OLK-6.6 vNMI compatibility patch PR](https://gitcode.com/openeuler/kernel/pull/27059)

## Change History

| Version | Date   | Description         |
| -------- | ---------- | ---------------- |
| 01       | 2026-12-30 | This is the first official release. |
